// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package table

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"text/template"

	"github.com/nfx/go-tui/internal/ansi"
)

func (t *table) headers() error {
	if t.autoTemplate {
		return t.autoHeaders()
	}
	headers, err := t.extractFromNode(t.tmpl.Root)
	if err != nil {
		return fmt.Errorf("extract: %w", err)
	}
	lookup := make(map[string]*fieldMetadata, len(t.metadata))
	for _, f := range t.metadata {
		lookup[f.name] = f
	}
	t.columns = make([]tableColumn, len(headers))
	columns := make([]tableColumnInfo, len(headers))
	bold := make([]ansi.Text, len(headers))
	for i := range headers {
		meta, ok := lookup[headers[i]]
		if !ok {
			meta = &fieldMetadata{
				header:     strings.ToUpper(headers[i]),
				name:       headers[i],
				kind:       reflect.String,
				autoHeader: true,
			}
		}
		t.columns[i].meta = meta
		columns[i] = tableColumnInfo{
			Header: meta.header,
			Kind:   meta.kind.String(),
		}
		if !t.headerRow() {
			continue
		}
		bold[i], err = t.heading(meta)
		if err != nil {
			return err
		}
	}
	if !t.headerRow() {
		return nil
	}
	if t.eventSink != nil {
		t.emit(tableBegin{Columns: columns})
	} else {
		t.addRow(bold)
	}

	return nil
}

// autoHeaders emits headers directly from reflected metadata in auto-template mode.
func (t *table) autoHeaders() error {
	t.columns = make([]tableColumn, len(t.metadata))
	columns := make([]tableColumnInfo, len(t.metadata))
	if len(t.metadata) == 0 {
		if t.headerRow() && t.eventSink != nil {
			t.emit(tableBegin{Columns: columns})
		}
		return nil
	}
	headers := make([]ansi.Text, len(t.metadata))
	for i, meta := range t.metadata {
		t.columns[i].meta = meta
		columns[i] = tableColumnInfo{
			Header: meta.header,
			Kind:   meta.kind.String(),
		}
		if !t.headerRow() {
			continue
		}
		var err error
		headers[i], err = t.heading(meta)
		if err != nil {
			return err
		}
	}
	if !t.headerRow() {
		return nil
	}
	if t.eventSink != nil {
		t.emit(tableBegin{Columns: columns})
		return nil
	}
	t.addRow(headers)
	return nil
}

// autoRowTemplate applies include/skip filters and format rules to reflected fields.
func (t *table) autoRowTemplate() string {
	fields := t.filteredFields()
	t.metadata = fields
	parts := make([]string, len(fields))
	for i, field := range fields {
		parts[i] = t.columnRenderTemplate(field)
	}
	return strings.Join(parts, "\t")
}

// filteredFields applies include/skip selectors while preserving struct field order.
func (t *table) filteredFields() structFields {
	if len(t.includeColumns) == 0 && len(t.skipColumns) == 0 {
		return t.metadata
	}
	out := make(structFields, 0, len(t.metadata))
	for _, field := range t.metadata {
		if len(t.includeColumns) > 0 {
			included, ok := t.includeColumns[field.name]
			if !ok || !included {
				continue
			}
		}
		skip, ok := t.skipColumns[field.name]
		if ok && skip {
			continue
		}
		out = append(out, field)
	}
	return out
}

// columnRenderTemplate resolves per-column template, name formatter, type formatter, then default.
func (t *table) columnRenderTemplate(meta *fieldMetadata) string {
	tmpl, ok := t.columnTemplates[meta.name]
	if ok {
		return tmpl
	}
	if t.isMap {
		fnName, hasFormat := t.columnNameFormats[meta.name]
		if hasFormat {
			return fmt.Sprintf("{{__tableMapFormat %s . %s}}", strconv.Quote(fnName), strconv.Quote(meta.name))
		}
		return fmt.Sprintf("{{__tableMapCell . %s}}", strconv.Quote(meta.name))
	}
	fnName, ok := t.columnNameFormats[meta.name]
	if ok {
		return t.formatterTemplate(fnName, meta)
	}
	fnName, ok = t.columnTypeFormats[meta.typ]
	if ok {
		return t.formatterTemplate(fnName, meta)
	}
	return meta.Template()
}

// formatterTemplate calls the formatter, rendering nil pointer fields as empty
// because text/template cannot dereference nil before the formatter runs.
func (t *table) formatterTemplate(fnName string, meta *fieldMetadata) string {
	call := "{{" + fnName + " ." + meta.name + "}}"
	if meta.pointer {
		return "{{if ." + meta.name + "}}" + call + "{{end}}"
	}
	return call
}

// templateFuncs merges shared color functions with per-table formatter
// functions, bound to the writer of the table.
func (t *table) templateFuncs() template.FuncMap {
	shared := t.look.Funcs
	funcs := make(template.FuncMap, len(shared)+len(t.customTemplateFuncs)+5)
	maps.Copy(funcs, shared)
	funcs["tableString"] = tableString
	funcs["__cellSep"] = t.cellSeparator
	funcs["__tableMapCell"] = t.mapCell
	funcs["__tableMapFormat"] = t.mapFormat
	funcs["__tableMapPath"] = t.mapPath
	funcs["__tableEmptyIfNil"] = emptyIfNil
	for name, fn := range t.customTemplateFuncs {
		funcs[name] = fn
	}
	return funcs
}

func emptyIfNil(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func (t *table) mapPath(row any, path string) any {
	if val, ok := t.fieldValueByPath(row, path); ok {
		return val
	}
	return evalMapPathMethod(row, path)
}

func evalMapPathMethod(v any, path string) any {
	if v == nil {
		return nil
	}
	raw := reflect.ValueOf(v)
	rest := path
	for rest != "" {
		var ok bool
		raw, ok = unwrapReflectValue(raw)
		if !ok {
			return nil
		}
		if raw.Kind() == reflect.Map {
			if val := mapLookup(raw, rest); val.IsValid() {
				res, _ := unwrapInterfaceResult(val)
				return res
			}
			head, tail, hasDot := strings.Cut(rest, ".")
			if !hasDot {
				return nil
			}
			next := mapLookup(raw, head)
			if !next.IsValid() {
				return nil
			}
			raw = next
			rest = tail
			continue
		}
		head, tail, _ := strings.Cut(rest, ".")
		next, ok := stepStructOrMethod(raw, head)
		if !ok {
			return nil
		}
		raw = next
		rest = tail
	}
	res, _ := unwrapInterfaceResult(raw)
	return res
}

func stepStructOrMethod(raw reflect.Value, name string) (reflect.Value, bool) {
	if raw.Kind() == reflect.Struct {
		if field := raw.FieldByName(name); field.IsValid() {
			return field, true
		}
	}
	method := raw.MethodByName(name)
	if !method.IsValid() && raw.CanAddr() {
		method = raw.Addr().MethodByName(name)
	}
	if !method.IsValid() && raw.Kind() != reflect.Pointer {
		ptr := reflect.New(raw.Type())
		ptr.Elem().Set(raw)
		method = ptr.MethodByName(name)
	}
	if method.IsValid() && method.Type().NumIn() == 0 && method.Type().NumOut() == 1 {
		return method.Call(nil)[0], true
	}
	return reflect.Value{}, false
}

func lookupMapEntry(row any, key string) (reflect.Value, bool) {
	rv, ok := unwrapMapValue(row)
	if !ok {
		return reflect.Value{}, false
	}
	val := mapLookup(rv, key)
	if !val.IsValid() {
		return reflect.Value{}, false
	}
	for val.Kind() == reflect.Interface {
		if val.IsNil() {
			return reflect.Value{}, false
		}
		val = val.Elem()
	}
	return val, true
}

func (t *table) mapFormat(fnName string, row any, key string) string {
	val, ok := lookupMapEntry(row, key)
	if !ok {
		return ""
	}
	fn, exists := t.customTemplateFuncs[fnName]
	if !exists {
		return ""
	}
	if val.Kind() == reflect.Pointer && val.IsNil() {
		return ""
	}
	fnVal := reflect.ValueOf(fn)
	paramType := fnVal.Type().In(0)
	if val.Type().AssignableTo(paramType) {
		return fnVal.Call([]reflect.Value{val})[0].String()
	}
	if val.Kind() == reflect.Pointer && val.Type().Elem().AssignableTo(paramType) {
		return fnVal.Call([]reflect.Value{val.Elem()})[0].String()
	}
	return fmt.Sprint(val.Interface())
}

func (t *table) mapCell(row any, key string) string {
	val, ok := lookupMapEntry(row, key)
	if !ok {
		return ""
	}
	valType := val.Type()
	if val.Kind() == reflect.Pointer && val.IsNil() {
		if _, exists := t.columnTypeFormats[valType]; exists {
			return ""
		}
		if _, exists := t.columnTypeFormats[valType.Elem()]; exists {
			return ""
		}
		if typeImplementsStringer(valType) {
			return tableString(val.Interface())
		}
		return ""
	}
	if fnName, exists := t.columnTypeFormats[valType]; exists {
		return t.invokeMapFormatter(fnName, val)
	}
	if val.Kind() == reflect.Pointer {
		if fnName, exists := t.columnTypeFormats[valType.Elem()]; exists {
			return t.invokeMapFormatter(fnName, val.Elem())
		}
	}
	if fnName, exists := t.columnTypeFormats[anyType]; exists {
		return t.invokeMapFormatter(fnName, val)
	}
	return formatMapDefault(val)
}

func (t *table) invokeMapFormatter(fnName string, val reflect.Value) string {
	fn, exists := t.customTemplateFuncs[fnName]
	if !exists {
		return fmt.Sprint(val.Interface())
	}
	return reflect.ValueOf(fn).Call([]reflect.Value{val})[0].String()
}

func formatMapDefault(val reflect.Value) string {
	if typeImplementsStringer(val.Type()) {
		return tableString(val.Interface())
	}
	for val.Kind() == reflect.Pointer {
		if val.IsNil() {
			return ""
		}
		val = val.Elem()
	}
	if typeImplementsStringer(val.Type()) {
		return tableString(val.Interface())
	}
	switch val.Kind() {
	case reflect.Bool:
		if val.Bool() {
			return "yes"
		}
		return "no"
	case reflect.Float32, reflect.Float64:
		return fmt.Sprintf("%.2f", val.Float())
	default:
		return fmt.Sprint(val.Interface())
	}
}

// registerTemplateFunc stores a formatter under a unique name.
func (t *table) registerTemplateFunc(prefix string, fn any) string {
	t.ensureAutoTemplateMaps()
	name := fmt.Sprintf("%s%d", prefix, t.templateFuncSeq)
	t.templateFuncSeq++
	t.customTemplateFuncs[name] = fn
	return name
}

// ensureAutoTemplateMaps initializes lazy maps used by auto-template options.
func (t *table) ensureAutoTemplateMaps() {
	if t.customTemplateFuncs == nil {
		t.customTemplateFuncs = template.FuncMap{}
	}
	if t.columnTypeFormats == nil {
		t.columnTypeFormats = map[reflect.Type]string{}
	}
	if t.columnNameFormats == nil {
		t.columnNameFormats = map[string]string{}
	}
	if t.columnTemplates == nil {
		t.columnTemplates = map[string]string{}
	}
	if t.includeColumns == nil {
		t.includeColumns = map[string]bool{}
	}
	if t.skipColumns == nil {
		t.skipColumns = map[string]bool{}
	}
	if t.columnScales == nil {
		t.columnScales = map[string]*columnScale{}
	}
}

// columnMetadata resolves and validates a struct field path used by column options.
func (t *table) columnMetadata(name string) (*fieldMetadata, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("column name cannot be empty")
	}
	for _, meta := range t.metadata {
		if meta.name == name {
			return meta, nil
		}
	}
	return nil, fmt.Errorf("unknown column %q", name)
}

// columnSet validates column names and returns a set.
func (t *table) columnSet(names []string) (map[string]bool, error) {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		_, err := t.columnMetadata(name)
		if err != nil {
			return nil, err
		}
		set[name] = true
	}
	return set, nil
}
