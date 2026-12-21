// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package table

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"text/template"
	"text/template/parse"

	"github.com/nfx/go-tui/internal/ansi"
)

// columnView is the data of the Table.Header slot.
type columnView struct {
	Header string
	Name   string // the field path, such as Owner.Name
	Kind   string // the reflect kind, such as string or int
}

// cellView is the data of the Table.Cell slot: one physical line of a
// formatted value, which may carry SGR and hyperlinks, in its column.
type cellView struct {
	columnView
	Value string
}

func (t *table) cellSeparator() string {
	t.cellEnds = append(t.cellEnds, len(t.scratch))
	return ""
}

// markCellSeparators replaces every tab in template text with a __cellSep call,
// so only tabs authored in the template separate cells.
func (t *table) markCellSeparators() error {
	sepTmpl, err := template.New("sep").Funcs(t.templateFuncs()).Parse("{{__cellSep}}")
	if err != nil {
		return err
	}
	sep := sepTmpl.Root.Nodes[0]
	seen := map[*parse.Tree]bool{}
	for _, tmpl := range t.tmpl.Templates() {
		if tmpl.Tree == nil || seen[tmpl.Tree] {
			continue
		}
		seen[tmpl.Tree] = true
		t.splitTabs(tmpl.Root, sep)
	}
	return nil
}

func (t *table) splitTabs(list *parse.ListNode, sep parse.Node) {
	if list == nil {
		return
	}
	nodes := make([]parse.Node, 0, len(list.Nodes))
	for _, n := range list.Nodes {
		switch x := n.(type) {
		case *parse.TextNode:
			nodes = append(nodes, t.splitTextNode(x, sep)...)
			continue
		case *parse.IfNode:
			t.splitTabs(x.List, sep)
			t.splitTabs(x.ElseList, sep)
		case *parse.RangeNode:
			t.splitTabs(x.List, sep)
			t.splitTabs(x.ElseList, sep)
		case *parse.WithNode:
			t.splitTabs(x.List, sep)
			t.splitTabs(x.ElseList, sep)
		}
		nodes = append(nodes, n)
	}
	list.Nodes = nodes
}

func (*table) splitTextNode(n *parse.TextNode, sep parse.Node) []parse.Node {
	parts := bytes.Split(n.Text, []byte{'\t'})
	if len(parts) == 1 {
		return []parse.Node{n}
	}
	out := make([]parse.Node, 0, len(parts)*2)
	for i, part := range parts {
		if i > 0 {
			out = append(out, sep)
		}
		if len(part) > 0 {
			out = append(out, &parse.TextNode{NodeType: parse.NodeText, Pos: n.Pos, Text: part})
		}
	}
	return out
}

// renderCells executes the row template and returns one string per template-defined cell.
func (t *table) renderCells(v any) ([]string, error) {
	t.scratch = t.scratch[:0]
	t.cellEnds = t.cellEnds[:0]
	err := t.tmpl.Execute(&t.scratch, v)
	if err != nil {
		return nil, err
	}
	out := t.scratch
	cells := make([]string, 0, len(t.cellEnds)+1)
	start := 0
	for _, end := range t.cellEnds {
		cells = append(cells, string(out[start:end]))
		start = end
	}
	return append(cells, string(out[start:])), nil
}

// carryStyles reopens on each line of a cell the SGR in effect at the end of
// the line before, so a style spanning a line break continues; truncation
// closes every line, so it cannot bleed into the next column.
func (*table) carryStyles(lines []string) {
	var open ansi.Text
	var active ansi.SGRChannel
	for k, line := range lines {
		if k > 0 && len(open) > 0 && line != "" {
			lines[k] = string(open) + line
		}
		for seg := range ansi.Text(line).Segments() {
			if _, sgr := seg.SGRParams(); !sgr {
				continue
			}
			set, cleared := seg.SGREffect()
			active = (active | set) &^ cleared
			if active == 0 {
				open = open[:0]
				continue
			}
			open = append(open, seg.Text...)
		}
	}
}

// decorate wraps each line of an automatic row template in its scale color
// and then in the Cell slot. Explicit row templates are left as rendered.
func (t *table) decorate(row []ansi.Text, colors []string) error {
	if !t.autoTemplate {
		return nil
	}
	for i, line := range row {
		if i >= len(t.columns) {
			break // addRow drops cells beyond the columns
		}
		line = t.cellText(line)
		if len(line) == 0 {
			row[i] = nil
			continue
		}
		if i < len(colors) {
			line = t.look.Style(ansi.Text(colors[i]), line)
		}
		meta := t.columns[i].meta
		out, err := t.cell.Execute(cellView{columnView: t.column(meta), Value: line.String()})
		if err == nil {
			err = t.cellOutput(t.cell, out)
		}
		if err != nil {
			return fmt.Errorf("column %q: %w", meta.name, err)
		}
		row[i] = out
	}
	return nil
}

// padded writes cell aligned within column col.
func (t *table) padded(buf *bytes.Buffer, cell ansi.Text, col int) error {
	padding := t.columns[col].width - cell.Width()
	if t.columns[col].meta.alignRight { // right align
		err := t.pad(buf, padding)
		if err != nil {
			return err
		}
	}
	_, err := buf.Write(cell)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if !t.columns[col].meta.alignRight { // left align
		err = t.pad(buf, padding)
		if err != nil {
			return err
		}
	}
	return nil
}

func (*table) pad(buf *bytes.Buffer, padding int) error {
	for range padding {
		err := buf.WriteByte(' ')
		if err != nil {
			return fmt.Errorf("pad: %w", err)
		}
	}
	return nil
}

// fitPending truncates queued rows to their column widths and moves them to rows.
func (t *table) fitPending() {
	if !t.locked {
		t.locked = true
		t.allocateWidths()
	}
	for _, line := range t.pending {
		row := make([]ansi.Text, len(line))
		for i, c := range line {
			if len(c.text) == 0 {
				// value is not available, but we need to insert something
				// to keep the table structure intact.
				row[i] = ansi.Text(" ")
				continue
			}
			row[i] = c.text.TruncateVisible(t.columns[i].maxVisible, ' ')
		}
		t.rows = append(t.rows, row)
	}
	t.pending = t.pending[:0]
}

// allocateWidths shrinks the widest first-batch columns evenly until the padded
// row fits maxWidth, never below colMinWidth visible characters per column.
func (t *table) allocateWidths() {
	n := len(t.columns)
	if n == 0 || len(t.pending) == 0 {
		return
	}
	need := make([]int, n)
	for _, line := range t.pending {
		for i, c := range line {
			need[i] = max(need[i], c.width)
		}
	}
	floor := t.colMinWidth + 1 // minimum visible text plus truncation tailer
	budget := t.maxWidth - n*t.cellPad
	limits := make([]int, n)
	for i := range limits {
		// reserve the minimum even for columns empty in the first batch
		limits[i] = floor
		budget -= limits[i]
	}
	for budget > 0 {
		grew := false
		for i := range limits {
			if budget > 0 && limits[i] < need[i] {
				limits[i]++
				budget--
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	// shrink widths to what the fitted cells actually use
	used := make([]int, n)
	for _, line := range t.pending {
		for i, c := range line {
			if len(c.text) == 0 {
				continue
			}
			used[i] = max(used[i], c.text.TruncateVisible(limits[i], ' ').Width())
		}
	}
	for i := range t.columns {
		// widths lock after the first batch, so later values need the minimum
		used[i] = max(used[i], floor)
		t.columns[i].maxVisible = used[i]
		t.columns[i].width = used[i] + t.cellPad
	}
}

//nolint:cyclop // TODO: maybe refactor later
func (t *table) extractFromNode(x parse.Node) ([]string, error) {
	switch n := x.(type) {
	case *parse.ListNode:
		return t.extractFromList(n)
	case *parse.FieldNode:
		return []string{strings.Join(n.Ident, ".")}, nil
	case *parse.ActionNode:
		return t.extractFromNode(n.Pipe)
	case *parse.TextNode:
		return []string{}, nil
	case *parse.IfNode:
		return t.extractFromNode(n.Pipe)
	case *parse.RangeNode:
		return nil, errors.New("range is not supported")
	case *parse.WithNode:
		return nil, errors.New("with is not supported")
	case *parse.TemplateNode:
		return nil, errors.New("template is not supported in header")
	case *parse.VariableNode:
		return []string{n.String()}, nil
	case *parse.CommandNode:
		return t.extractFromCommand(n)
	case *parse.PipeNode:
		return t.extractFromPipe(n)
	case *parse.ChainNode:
		return nil, errors.New("chain is not supported")
	case *parse.DotNode:
		return []string{n.String()}, nil
	case *parse.IdentifierNode:
		return []string{}, nil
	case *parse.NumberNode:
		return []string{}, nil
	case *parse.StringNode:
		return []string{}, nil
	default:
		return nil, fmt.Errorf("unknown node type: %T", x)
	}
}

func (t *table) extractFromPipe(n *parse.PipeNode) ([]string, error) {
	var headers []string
	for _, cmd := range n.Cmds {
		out, err := t.extractFromNode(cmd)
		if err != nil {
			return nil, err
		}
		headers = append(headers, out...)
	}
	return headers, nil
}

func (t *table) extractFromCommand(n *parse.CommandNode) ([]string, error) {
	if out, ok := t.extractFromIndexCommand(n); ok {
		return out, nil
	}
	var headers []string
	for _, arg := range n.Args {
		out, err := t.extractFromNode(arg)
		if err != nil {
			return nil, err
		}
		headers = append(headers, out...)
	}
	if len(headers) > 1 {
		return nil, errors.New("command has multiple arguments: " + strings.Join(headers, ", "))
	}
	// we only support single argument commands like: {{.Field | printf "%d"}}
	// so we just return the argument headers
	return headers, nil
}

func (t *table) extractFromIndexCommand(n *parse.CommandNode) ([]string, bool) {
	if len(n.Args) < 3 || t.cmdIdent(n) != "index" {
		return nil, false
	}
	var parts []string
	switch target := n.Args[1].(type) {
	case *parse.DotNode:
	case *parse.FieldNode:
		parts = append(parts, strings.Join(target.Ident, "."))
	default:
		return nil, false
	}
	for _, arg := range n.Args[2:] {
		str, isStr := arg.(*parse.StringNode)
		if !isStr {
			return nil, false
		}
		parts = append(parts, str.Text)
	}
	return []string{strings.Join(parts, ".")}, true
}

func (t *table) normalizeMapTemplate(root *template.Template) {
	if !t.isMap || root == nil {
		return
	}
	seen := map[*parse.Tree]bool{}
	for _, tmpl := range root.Templates() {
		if tmpl.Tree == nil || seen[tmpl.Tree] {
			continue
		}
		seen[tmpl.Tree] = true
		t.normalizeMapList(tmpl.Root)
	}
}

func (t *table) normalizeMapList(list *parse.ListNode) {
	if list == nil {
		return
	}
	for _, node := range list.Nodes {
		switch x := node.(type) {
		case *parse.ActionNode:
			if x.Pipe != nil && len(x.Pipe.Decl) == 0 && len(x.Pipe.Cmds) > 0 {
				t.normalizeMapActionPipe(x.Pipe)
			}
		case *parse.IfNode:
			t.normalizeMapConditionPipe(x.Pipe)
			t.normalizeMapList(x.List)
			t.normalizeMapList(x.ElseList)
		case *parse.WithNode:
			t.normalizeMapConditionPipe(x.Pipe)
			t.normalizeMapList(x.List)
			t.normalizeMapList(x.ElseList)
		case *parse.RangeNode:
			t.normalizeMapConditionPipe(x.Pipe)
			t.normalizeMapList(x.List)
			t.normalizeMapList(x.ElseList)
		}
	}
}

func (t *table) normalizeMapConditionPipe(pipe *parse.PipeNode) {
	if pipe == nil {
		return
	}
	for _, cmd := range pipe.Cmds {
		t.rewriteLookupCmd(cmd)
		t.normalizeMapValueArgs(cmd)
	}
}

func (t *table) normalizeMapValueArgs(cmd *parse.CommandNode) {
	if t.cmdIdent(cmd) == "__tableMapPath" || t.cmdIdent(cmd) == "__tableMapIndex" {
		return
	}
	for i := 1; i < len(cmd.Args); i++ {
		switch arg := cmd.Args[i].(type) {
		case *parse.FieldNode:
			if t.needsFieldRewrite(arg) {
				cmd.Args[i] = &parse.PipeNode{
					NodeType: parse.NodePipe,
					Pos:      arg.Pos,
					Cmds: []*parse.CommandNode{
						{NodeType: parse.NodeCommand, Pos: arg.Pos, Args: t.newMapPathArgs(arg)},
					},
				}
			}
		case *parse.PipeNode:
			t.normalizeMapConditionPipe(arg)
		}
	}
}

func (t *table) normalizeMapActionPipe(pipe *parse.PipeNode) {
	if len(pipe.Cmds) == 1 && t.isGeneratedMapHelperCmd(pipe.Cmds[0]) {
		return
	}
	newCmds := make([]*parse.CommandNode, 0, len(pipe.Cmds)*2)
	for i, cmd := range pipe.Cmds {
		t.rewriteLookupCmd(cmd)
		if t.isBooleanCommand(cmd) {
			t.normalizeMapValueArgs(cmd)
		} else {
			t.normalizeMapFormatArgs(cmd)
		}
		newCmds = append(newCmds, cmd)
		if i < len(pipe.Cmds)-1 && t.isWrapCandidateCmd(cmd) && !t.isBooleanCommand(pipe.Cmds[i+1]) {
			newCmds = append(newCmds, t.newEmptyIfNilCmd(cmd.Position()))
		}
	}
	last := newCmds[len(newCmds)-1]
	if !t.isGeneratedMapHelperCmd(last) && !t.isBooleanCommand(last) {
		newCmds = append(newCmds, t.newEmptyIfNilCmd(pipe.Position()))
	}
	pipe.Cmds = newCmds
}

func (t *table) rewriteLookupCmd(cmd *parse.CommandNode) {
	if len(cmd.Args) == 1 {
		if fn, ok := cmd.Args[0].(*parse.FieldNode); ok && t.needsFieldRewrite(fn) {
			cmd.Args = t.newMapPathArgs(fn)
		}
		return
	}
	if len(cmd.Args) < 3 || t.cmdIdent(cmd) != "index" {
		return
	}
	for _, arg := range cmd.Args[2:] {
		if _, isStr := arg.(*parse.StringNode); !isStr {
			return
		}
	}
	switch target := cmd.Args[1].(type) {
	case *parse.FieldNode:
		if t.needsFieldRewrite(target) {
			cmd.Args[1] = &parse.PipeNode{
				NodeType: parse.NodePipe,
				Pos:      target.Pos,
				Cmds: []*parse.CommandNode{
					{NodeType: parse.NodeCommand, Pos: target.Pos, Args: t.newMapPathArgs(target)},
				},
			}
		}
	case *parse.PipeNode:
		t.normalizeMapConditionPipe(target)
	}
	ident := parse.NewIdentifier("__tableMapIndex")
	ident.Pos = cmd.Args[0].Position()
	cmd.Args[0] = ident
}

func (t *table) needsFieldRewrite(fn *parse.FieldNode) bool {
	return len(fn.Ident) > 1 || t.hasCustomKeyType()
}

func (*table) newMapPathArgs(fn *parse.FieldNode) []parse.Node {
	ident := parse.NewIdentifier("__tableMapPath")
	ident.Pos = fn.Pos
	path := strings.Join(fn.Ident, ".")
	return []parse.Node{
		ident,
		&parse.DotNode{NodeType: parse.NodeDot, Pos: fn.Pos},
		&parse.StringNode{NodeType: parse.NodeString, Pos: fn.Pos, Quoted: fmt.Sprintf("%q", path), Text: path},
	}
}

func (t *table) normalizeMapFormatArgs(cmd *parse.CommandNode) {
	switch t.cmdIdent(cmd) {
	case "index", "__tableMapIndex", "__tableMapPath":
		return
	}
	if t.isGeneratedMapHelperCmd(cmd) {
		return
	}
	for i := 1; i < len(cmd.Args); i++ {
		switch arg := cmd.Args[i].(type) {
		case *parse.FieldNode:
			inner := &parse.CommandNode{NodeType: parse.NodeCommand, Pos: arg.Pos, Args: []parse.Node{arg}}
			if t.needsFieldRewrite(arg) {
				inner.Args = t.newMapPathArgs(arg)
			}
			cmd.Args[i] = &parse.PipeNode{
				NodeType: parse.NodePipe,
				Pos:      arg.Pos,
				Cmds:     []*parse.CommandNode{inner, t.newEmptyIfNilCmd(arg.Pos)},
			}
		case *parse.ChainNode:
			cmd.Args[i] = &parse.PipeNode{
				NodeType: parse.NodePipe,
				Pos:      arg.Position(),
				Cmds: []*parse.CommandNode{
					{NodeType: parse.NodeCommand, Pos: arg.Position(), Args: []parse.Node{arg}},
					t.newEmptyIfNilCmd(arg.Position()),
				},
			}
		case *parse.PipeNode:
			if len(arg.Decl) == 0 && len(arg.Cmds) > 0 {
				t.normalizeMapActionPipe(arg)
			}
		}
	}
}

func (t *table) isWrapCandidateCmd(cmd *parse.CommandNode) bool {
	switch t.cmdIdent(cmd) {
	case "index", "__tableMapIndex", "__tableMapPath":
		return true
	}
	if len(cmd.Args) != 1 {
		return false
	}
	switch cmd.Args[0].(type) {
	case *parse.FieldNode, *parse.ChainNode, *parse.PipeNode:
		return true
	default:
		return false
	}
}

func (*table) cmdIdent(cmd *parse.CommandNode) string {
	if len(cmd.Args) == 0 {
		return ""
	}
	ident, ok := cmd.Args[0].(*parse.IdentifierNode)
	if !ok {
		return ""
	}
	return ident.Ident
}

func (t *table) isBooleanCommand(cmd *parse.CommandNode) bool {
	switch t.cmdIdent(cmd) {
	case "not", "eq", "ne", "lt", "le", "gt", "ge":
		return true
	default:
		return false
	}
}

func (t *table) isGeneratedMapHelperCmd(cmd *parse.CommandNode) bool {
	switch t.cmdIdent(cmd) {
	case "__cellSep", "__tableMapCell", "__tableEmptyIfNil":
		return true
	default:
		return false
	}
}

func (*table) newEmptyIfNilCmd(pos parse.Pos) *parse.CommandNode {
	ident := parse.NewIdentifier("__tableEmptyIfNil")
	ident.Pos = pos
	return &parse.CommandNode{
		NodeType: parse.NodeCommand,
		Pos:      pos,
		Args:     []parse.Node{ident},
	}
}

func (t *table) extractFromList(n *parse.ListNode) ([]string, error) {
	var headers []string
	for _, node := range n.Nodes {
		out, err := t.extractFromNode(node)
		if err != nil {
			return nil, err
		}
		headers = append(headers, out...)
	}

	return headers, nil
}

// tableString stringifies values and supports pointer-receiver String methods.
func tableString(v any) string {
	if v == nil {
		return fmt.Sprint(v)
	}
	value := reflect.ValueOf(v)
	if value.Kind() == reflect.Pointer && value.IsNil() {
		// typed-nil receivers may dereference in String; fmt recovers to "<nil>"
		return fmt.Sprint(v)
	}
	x, ok := v.(fmt.Stringer)
	if ok {
		return x.String()
	}
	for value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface {
		if value.IsNil() {
			return fmt.Sprint(v)
		}
		value = value.Elem()
	}
	ptr := reflect.New(value.Type())
	ptr.Elem().Set(value)
	x, ok = ptr.Interface().(fmt.Stringer)
	if ok {
		return x.String()
	}
	return fmt.Sprint(v)
}
