// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package table

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"reflect"
	"slices"
	"strings"
	"text/template"

	"github.com/nfx/go-tui/internal/ansi"
	"github.com/nfx/go-tui/internal/option"
	"github.com/nfx/go-tui/internal/render"
	"github.com/nfx/go-tui/internal/term"
)

// table is an alternative to text/tabwriter that supports ANSI colors and
// truncation of wide cells. It uses text/template to render each row.
// The first row is used to extract the headers from the template.
type table struct {
	w                io.Writer
	tmpl             *template.Template
	columns          []tableColumn
	metadata         structFields
	rows             [][]ansi.Text
	pending          [][]cell
	scratch          ansi.Text
	cellEnds         []int
	cellPad          int
	batchSize        int
	maxWidth         int
	maxWidthExplicit bool
	colMinWidth      int
	locked           bool
	consumed         int
	eventSink        func(tableEvent)
	ended            bool
	autoTemplate     bool
	suppressHeaders  bool
	multilineCells   bool
	sortCompare      func(any, any) int
	sortRows         []any

	isMap          bool
	mapType        reflect.Type
	mapRows        []any
	metadataReady  bool
	hasSort        bool
	rowTmpl        string
	deferredOpts   []func(*table) error
	pendingInclude map[string]bool
	pendingSkip    map[string]bool

	// theme is captured at construction, and bound to w before options run.
	theme        *render.Compiled
	look         render.Binding
	header, cell render.BoundSlot

	customTemplateFuncs template.FuncMap
	templateFuncSeq     int

	columnTypeFormats map[reflect.Type]string
	columnNameFormats map[string]string
	columnTemplates   map[string]string
	includeColumns    map[string]bool
	skipColumns       map[string]bool
	columnScales      map[string]*columnScale
}

// cell is a structured table cell: its text never contains tabs or newlines,
// so field data cannot be confused with layout.
type cell struct {
	text  ansi.Text
	width int // visible width of text, tailer included
}

type tableColumn struct {
	width      int
	maxVisible int // including the truncation tailer
	meta       *fieldMetadata
}

func newTable[T any](w io.Writer, rowTmpl string, o ...option.Opt) (*table, error) {
	return newTableFor(reflect.TypeFor[T](), w, rowTmpl, o...)
}

func newTableFor(rt reflect.Type, w io.Writer, rowTmpl string, o ...option.Opt) (*table, error) {
	resolved, isMap, err := inspectElementType(rt)
	if err != nil {
		return nil, fmt.Errorf("metadata: %w", err)
	}
	t := &table{
		w:            w,
		maxWidth:     80,
		batchSize:    10,
		cellPad:      1,
		colMinWidth:  1,
		autoTemplate: rowTmpl == "",
		isMap:        isMap,
		mapType:      resolved,
		rowTmpl:      rowTmpl,
	}
	if !isMap {
		t.metadata, err = reflectStructFields(resolved, map[reflect.Type]struct{}{})
		if err != nil {
			return nil, fmt.Errorf("metadata: %w", err)
		}
		t.metadataReady = true
	}
	err = t.bind()
	if err != nil {
		return nil, err
	}
	err = option.Opts(o).Apply(t)
	if err != nil {
		return nil, err
	}
	if isMap && (t.autoTemplate || t.hasSort) {
		if !t.autoTemplate {
			_, err = t.newTemplate("row template").Parse(rowTmpl)
			if err != nil {
				return nil, fmt.Errorf("template: %w", err)
			}
		}
		return t, nil
	}
	err = t.prepareTemplate(rowTmpl)
	if err != nil {
		return nil, err
	}

	return t, nil
}

func newTableForRows(rt reflect.Type, rows []any, w io.Writer, rowTmpl string, o ...option.Opt) (*table, error) {
	resolved, isMap, err := inspectElementType(rt)
	if err != nil {
		return nil, fmt.Errorf("metadata: %w", err)
	}
	if !isMap {
		return newTableFor(rt, w, rowTmpl, o...)
	}
	t := &table{
		w:             w,
		metadata:      discoverMapFields(resolved, rows),
		metadataReady: true,
		maxWidth:      80,
		batchSize:     10,
		cellPad:       1,
		colMinWidth:   1,
		autoTemplate:  rowTmpl == "",
		isMap:         true,
		mapType:       resolved,
		mapRows:       rows,
		rowTmpl:       rowTmpl,
	}
	err = t.bind()
	if err != nil {
		return nil, err
	}
	err = option.Opts(o).Apply(t)
	t.mapRows = nil
	if err != nil {
		return nil, err
	}
	err = t.prepareTemplate(rowTmpl)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (t *table) finalizeMapSchema(rows []any) error {
	t.metadata = discoverMapFields(t.mapType, rows)
	t.metadataReady = true
	t.mapRows = rows
	defer func() { t.mapRows = nil }()
	for _, fn := range t.deferredOpts {
		err := fn(t)
		if err != nil {
			return err
		}
	}
	return t.prepareTemplate(t.rowTmpl)
}

func (t *table) newTemplate(name string) *template.Template {
	tmpl := template.New(name)
	if t.isMap && t.mapType != nil {
		k := t.mapType.Elem().Kind()
		if k != reflect.Interface && k != reflect.Pointer {
			tmpl = tmpl.Option("missingkey=zero")
		}
	}
	return tmpl.Funcs(t.templateFuncs())
}

func (t *table) prepareTemplate(rowTmpl string) error {
	if t.autoTemplate {
		rowTmpl = t.autoRowTemplate()
		if slog.Default().Enabled(context.Background(), slog.LevelDebug) {
			slog.Debug("table: generated template", "template", rowTmpl)
		}
	}
	for name, columnTmpl := range t.columnTemplates {
		_, err := t.newTemplate(fmt.Sprintf("column %q template", name)).Parse(columnTmpl)
		if err != nil {
			return fmt.Errorf("template: %w", err)
		}
	}
	var err error
	t.tmpl, err = t.newTemplate("row template").Parse(rowTmpl)
	if err != nil {
		return fmt.Errorf("template: %w", err)
	}
	err = t.headers()
	if err != nil {
		return fmt.Errorf("headers: %w", err)
	}
	err = t.markCellSeparators()
	if err != nil {
		return fmt.Errorf("template: %w", err)
	}
	t.normalizeMapTemplates()
	return nil
}

func (t *table) add(v any) error {
	if t.sortCompare != nil {
		t.sortRows = append(t.sortRows, v)
		return nil
	}
	return t.Append(v)
}

func (t *table) finish() error {
	if t.sortCompare != nil {
		slices.SortStableFunc(t.sortRows, t.sortCompare)
		for _, v := range t.sortRows {
			err := t.Append(v)
			if err != nil {
				return fmt.Errorf("row %d: append: %w", t.consumed, err)
			}
		}
	}
	return t.flush(true)
}

// bind captures the installed theme and binds it to the writer without
// probing, so that formatters, scales and slots encode for the destination.
// The layout comes from [Theme.Table]; options such as [WithMaxWidth] still
// apply on top of it.
func (t *table) bind() error {
	t.theme = term.Default.CurrentTheme()
	t.look = term.Default.BindTheme(context.Background(), t.theme, t.w, nil)
	style := t.theme.Source.Table
	// a value keeps one trailing column when it is truncated or padded
	t.cellPad, t.colMinWidth = style.ColumnGap-1, style.MinColumnWidth
	slots := t.theme.Templates.Table
	var errs [2]error
	t.header, errs[0] = slots.Header.Bind(t.look.Funcs)
	t.cell, errs[1] = slots.Cell.Bind(t.look.Funcs)
	return errors.Join(errs[:]...)
}

// column is the view of the column of meta.
func (*table) column(meta *fieldMetadata) columnView {
	return columnView{Header: ansi.Text(meta.header).OneLine(), Name: meta.name, Kind: meta.kind.String()}
}

// heading renders the header of a column through the Header slot.
func (t *table) heading(meta *fieldMetadata) (ansi.Text, error) {
	return t.header.Render(t.column(meta))
}

// headerRow reports whether the table shows a header row.
func (t *table) headerRow() bool {
	return !t.suppressHeaders && t.header.Tmpl != nil
}

func (t *table) Append(v any) error {
	if t.autoTemplate && len(t.columns) == 0 {
		return nil
	}
	cells, err := t.renderCells(v)
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}
	err = t.addRecord(cells, t.scaleColors(v))
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}
	t.consumed++
	if t.consumed%t.batchSize == 0 {
		err = t.flush(false)
		if err != nil {
			return fmt.Errorf("flush: %w", err)
		}
	}

	return nil
}

// addRecord keeps each cell line and its color on the same physical row. It
// carries styles across the lines of a cell, and decorates each line.
func (t *table) addRecord(cells, colors []string) error {
	lines := make([][]string, len(cells))
	count := 1
	for i, text := range cells {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		if i == len(cells)-1 {
			// a template ending with a line break terminates the row
			text = strings.TrimSuffix(text, "\n")
		}
		text = strings.ReplaceAll(text, "\r", " ")
		text = strings.ReplaceAll(text, "\t", " ")
		if !t.multilineCells {
			text = strings.ReplaceAll(text, "\n", " ")
		}
		lines[i] = strings.Split(text, "\n")
		t.carryStyles(lines[i])
		count = max(count, len(lines[i]))
	}
	for k := range count {
		row := make([]ansi.Text, len(lines))
		var rowColors []string
		if colors != nil {
			rowColors = make([]string, len(lines))
		}
		for i := range lines {
			if k >= len(lines[i]) {
				continue
			}
			row[i] = ansi.Text(lines[i][k])
			if rowColors != nil && i < len(colors) {
				rowColors[i] = colors[i]
			}
		}
		err := t.decorate(row, rowColors)
		if err != nil {
			return err
		}
		t.addRow(row)
	}
	return nil
}

// cellSegment reports whether seg may appear in a cell line: text, SGR or a
// hyperlink. Invalid bytes become U+FFFD when the line is truncated.
func (*table) cellSegment(seg ansi.Segment) bool {
	_, sgr := seg.SGRParams()
	_, link := seg.OSC8()
	return seg.IsText() || seg.IsInvalid || seg.IsEscape && (sgr || link)
}

// cellText drops the controls and escape sequences a cell line cannot keep.
func (t *table) cellText(line ansi.Text) ansi.Text {
	var out ansi.Text
	for seg := range line.Segments() {
		if t.cellSegment(seg) {
			out = append(out, seg.Text...)
		}
	}
	return out
}

// cellOutput reports output of slot that a cell line cannot keep.
func (t *table) cellOutput(slot render.BoundSlot, out ansi.Text) error {
	for seg := range out.Segments() {
		if !t.cellSegment(seg) {
			return fmt.Errorf("theme.%s: %q: want text, SGR and hyperlinks only", slot.Tmpl.Name(), seg.Text)
		}
	}
	return nil
}

// addRow queues one physical row, keeping exactly one cell per column.
func (t *table) addRow(texts []ansi.Text) {
	row := make([]cell, len(t.columns))
	for i := range row {
		if i >= len(texts) || len(texts[i]) == 0 {
			continue
		}
		row[i] = cell{
			text:  texts[i],
			width: texts[i].TruncateVisible(math.MaxInt32, ' ').Width(),
		}
	}
	t.pending = append(t.pending, row)
}

func (t *table) emit(ev tableEvent) {
	if t.eventSink == nil {
		return
	}
	t.eventSink(ev)
}

func (t *table) flush(final bool) error {
	t.fitPending()
	if t.eventSink != nil {
		t.flushEvents(final)

		return nil
	}
	return t.flushRows()
}

func (t *table) flushEvents(final bool) {
	for _, row := range t.rows {
		cells := make([]string, len(row))
		for i, c := range row {
			cells[i] = c.String()
		}
		t.emit(tableRow{Cells: cells})
	}
	if final && !t.ended {
		t.ended = true
		t.emit(tableEnd{Rows: t.consumed})
	}
	t.rows = t.rows[:0]
}

func (t *table) flushRows() error {
	if len(t.rows) == 0 {
		return nil
	}
	buf := &bytes.Buffer{}
	for i, row := range t.rows {
		for j, cell := range row {
			err := t.padded(buf, cell, j)
			if err != nil {
				return fmt.Errorf("padded[%d,%d]: %w", i, j, err)
			}
		}
		err := buf.WriteByte('\n')
		if err != nil {
			return fmt.Errorf("newline[%d]: %w", i, err)
		}
	}
	_, err := buf.WriteTo(t.w)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}
	t.rows = t.rows[:0]

	return nil
}
