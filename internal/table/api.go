// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package table

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
	"math/big"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/nfx/go-tui/internal/errs"
	"github.com/nfx/go-tui/internal/option"
)

// TableIter renders rows as the iterator yields them, writing every ten.
func TableIter[T any](w io.Writer, rowTmpl string, iterator iter.Seq2[T, error], o ...option.Opt) error {
	t, err := newTable[T](w, rowTmpl, o...)
	if err != nil {
		return fmt.Errorf("table: %w", err)
	}
	if t.isMap && (t.autoTemplate || t.hasSort) {
		var rows []any
		for v, err := range iterator {
			if err != nil {
				return fmt.Errorf("row %d: fetch: %w", len(rows), err)
			}
			rows = append(rows, cloneMapRow(v))
		}
		err = t.finalizeMapSchema(rows)
		if err != nil {
			return fmt.Errorf("table: %w", err)
		}
		for _, v := range rows {
			err = t.add(v)
			if err != nil {
				return fmt.Errorf("row %d: append: %w", t.consumed, err)
			}
		}
		return t.finish()
	}
	for v, err := range iterator {
		if err != nil {
			return fmt.Errorf("row %d: fetch: %w", t.consumed+len(t.sortRows), err)
		}
		err = t.add(v)
		if err != nil {
			return fmt.Errorf("row %d: append: %w", t.consumed, err)
		}
	}

	return t.finish()
}

func Table[T any](w io.Writer, rowTmpl string, iterator []T, o ...option.Opt) error {
	return renderSliceTable(w, rowTmpl, iterator, o...)
}

func TableAuto[T any](w io.Writer, iterator []T, o ...option.Opt) error {
	return renderSliceTable(w, "", iterator, o...)
}

func renderSliceTable[T any](w io.Writer, rowTmpl string, items []T, o ...option.Opt) error {
	rt := reflect.TypeFor[T]()
	_, isMap, err := inspectElementType(rt)
	if err != nil {
		return fmt.Errorf("table: metadata: %w", err)
	}
	var t *table
	if isMap {
		rows := make([]any, len(items))
		for i, v := range items {
			rows[i] = v
		}
		t, err = newTableForRows(rt, rows, w, rowTmpl, o...)
	} else {
		t, err = newTableFor(rt, w, rowTmpl, o...)
	}
	if err != nil {
		return fmt.Errorf("table: %w", err)
	}
	for _, v := range items {
		err = t.add(v)
		if err != nil {
			return fmt.Errorf("row %d: append: %w", t.consumed, err)
		}
	}

	return t.finish()
}

type sortColumn struct {
	meta       *fieldMetadata
	descending bool
}

// WithSortBy sorts table rows stably by the named columns.
func WithSortBy(names ...string) option.Opt {
	return option.OpT(func(t *table) error {
		if t.suppressHeaders {
			return fmt.Errorf("%w: sorting is not supported by facts", errs.ErrInvalidOption)
		}
		if len(names) == 0 {
			return fmt.Errorf("%w: at least one sort column is required", errs.ErrInvalidOption)
		}
		for _, spec := range names {
			name, _ := parseSortSpec(spec)
			if name == "" {
				return fmt.Errorf("%w: column name cannot be empty", errs.ErrInvalidOption)
			}
		}
		t.hasSort = true
		if !t.metadataReady {
			t.deferredOpts = append(t.deferredOpts, func(tbl *table) error {
				return tbl.applySortBy(names)
			})
			return nil
		}
		return t.applySortBy(names)
	})
}

func (t *table) applySortBy(names []string) error {
	columns := make([]sortColumn, 0, len(names))
	for _, name := range names {
		column, err := t.sortColumn(name)
		if err != nil {
			return err
		}
		columns = append(columns, column)
	}
	t.sortCompare = func(a, b any) int {
		for _, column := range columns {
			result := t.compareColumn(column.meta.name, column.meta, a, b)
			if result != 0 {
				if column.descending {
					return -result
				}
				return result
			}
		}
		return 0
	}
	return nil
}

func parseSortSpec(spec string) (name string, descending bool) {
	name = strings.TrimSpace(spec)
	if i := strings.LastIndexFunc(name, unicode.IsSpace); i >= 0 {
		switch strings.ToLower(name[i+1:]) {
		case "asc":
			name = strings.TrimSpace(name[:i])
		case "desc":
			name = strings.TrimSpace(name[:i])
			descending = true
		}
	}
	return name, descending
}

func (t *table) sortColumn(spec string) (sortColumn, error) {
	name, descending := parseSortSpec(spec)
	meta, err := t.sortColumnMetadata(name)
	if err != nil {
		return sortColumn{}, err
	}
	if !t.sortableColumn(meta) {
		return sortColumn{}, fmt.Errorf(
			"%w: column %q has unsupported sort type %s",
			errs.ErrInvalidOption,
			name,
			meta.typ,
		)
	}
	return sortColumn{meta: meta, descending: descending}, nil
}

func (t *table) sortColumnMetadata(name string) (*fieldMetadata, error) {
	if name == "" {
		return nil, fmt.Errorf("%w: column name cannot be empty", errs.ErrInvalidOption)
	}
	for _, meta := range t.metadata {
		if meta.name == name {
			return meta, nil
		}
	}
	var match *fieldMetadata
	for _, meta := range t.metadata {
		if meta.header != name {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("%w: ambiguous column header %q", errs.ErrInvalidOption, name)
		}
		match = meta
	}
	if match == nil {
		if t.isMap && strings.Contains(name, ".") {
			return t.resolveMapSortPath(name)
		}
		return nil, fmt.Errorf("%w: unknown column %q", errs.ErrInvalidOption, name)
	}
	return match, nil
}

func (t *table) resolveMapSortPath(name string) (*fieldMetadata, error) {
	head, tail, _ := strings.Cut(name, ".")
	var headMeta *fieldMetadata
	for _, meta := range t.metadata {
		if meta.name == head {
			headMeta = meta
			break
		}
	}
	if headMeta == nil {
		return nil, fmt.Errorf("%w: unknown column %q", errs.ErrInvalidOption, name)
	}
	acc := &mapColumnAcc{
		allPointers:     true,
		allNumeric:      true,
		sortableDynamic: true,
	}
	for _, row := range t.mapRows {
		val, ok := t.fieldValueByPath(row, name)
		if ok && val != nil {
			acc.observe(reflect.ValueOf(val))
		}
	}
	if acc.hasValue {
		return acc.metadata(name, anyType), nil
	}
	if headMeta.typ != nil && headMeta.typ.Kind() == reflect.Struct {
		if ft, ok := structFieldTypeByPath(headMeta.typ, tail); ok {
			return &fieldMetadata{
				name:            name,
				header:          strings.ToUpper(name),
				typ:             ft,
				kind:            ft.Kind(),
				isMapColumn:     true,
				sortableDynamic: isMapSortableType(ft),
			}, nil
		}
	}
	return nil, fmt.Errorf("%w: unknown column %q", errs.ErrInvalidOption, name)
}

func structFieldTypeByPath(rt reflect.Type, path string) (reflect.Type, bool) {
	for _, part := range strings.Split(path, ".") {
		for rt.Kind() == reflect.Pointer {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct {
			return nil, false
		}
		f, ok := rt.FieldByName(part)
		if !ok || !f.IsExported() {
			return nil, false
		}
		rt = f.Type
	}
	for rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return rt, true
}

func (*table) sortableColumn(meta *fieldMetadata) bool {
	if meta.typ == timeType {
		return true
	}
	if meta.isMapColumn && meta.kind == reflect.Interface {
		return meta.sortableDynamic
	}
	switch meta.kind {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Uintptr, reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func (t *table) compareColumn(name string, meta *fieldMetadata, a, b any) int {
	av, aok := t.fieldValueByPath(a, name)
	bv, bok := t.fieldValueByPath(b, name)
	if !aok || !bok {
		if aok {
			return 1
		}
		if bok {
			return -1
		}
		return 0
	}
	if meta.typ == timeType {
		at, atok := av.(time.Time)
		bt, btok := bv.(time.Time)
		if atok && btok {
			return at.Compare(bt)
		}
		if t.isMap {
			return compareDynamic(av, bv)
		}
		return 0
	}
	ar, br := reflect.ValueOf(av), reflect.ValueOf(bv)
	if meta.kind == reflect.Interface || (t.isMap && (ar.Type() != br.Type() || ar.Kind() != meta.kind)) {
		return compareDynamic(av, bv)
	}
	switch meta.kind {
	case reflect.Bool:
		if ar.Bool() == br.Bool() {
			return 0
		}
		if ar.Bool() {
			return 1
		}
		return -1
	case reflect.String:
		return cmp.Compare(ar.String(), br.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return cmp.Compare(ar.Int(), br.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32,
		reflect.Uint64, reflect.Uintptr:
		return cmp.Compare(ar.Uint(), br.Uint())
	default:
		return cmp.Compare(ar.Float(), br.Float())
	}
}

type sortCategory int

const (
	sortCatBool sortCategory = iota
	sortCatNumber
	sortCatTime
	sortCatString
	sortCatOther
)

func classifySortValue(v any) (sortCategory, reflect.Value) {
	if ts, ok := v.(time.Time); ok {
		return sortCatTime, reflect.ValueOf(ts)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Bool:
		return sortCatBool, rv
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Uintptr, reflect.Float32, reflect.Float64:
		return sortCatNumber, rv
	case reflect.String:
		return sortCatString, rv
	default:
		return sortCatOther, rv
	}
}

func compareDynamic(av, bv any) int {
	ca, ra := classifySortValue(av)
	cb, rb := classifySortValue(bv)
	if ca != cb {
		return cmp.Compare(ca, cb)
	}
	switch ca {
	case sortCatBool:
		if ra.Bool() == rb.Bool() {
			return 0
		}
		if ra.Bool() {
			return 1
		}
		return -1
	case sortCatTime:
		at, aok := av.(time.Time)
		bt, bok := bv.(time.Time)
		if !aok || !bok {
			return 0
		}
		return at.Compare(bt)
	case sortCatString:
		return cmp.Compare(ra.String(), rb.String())
	case sortCatNumber:
		return compareNumbers(ra, rb)
	default:
		return 0
	}
}

type numFamily int

const (
	numSigned numFamily = iota
	numUnsigned
	numFloat
)

func numericFamily(kind reflect.Kind) numFamily {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return numSigned
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return numUnsigned
	default:
		return numFloat
	}
}

func compareNumbers(a, b reflect.Value) int {
	fa, fb := numericFamily(a.Kind()), numericFamily(b.Kind())
	switch {
	case fa == numSigned && fb == numSigned:
		return cmp.Compare(a.Int(), b.Int())
	case fa == numUnsigned && fb == numUnsigned:
		return cmp.Compare(a.Uint(), b.Uint())
	case fa == numFloat && fb == numFloat:
		return cmp.Compare(a.Float(), b.Float())
	case fa == numSigned && fb == numUnsigned:
		return compareSignedUnsigned(a.Int(), b.Uint())
	case fa == numUnsigned && fb == numSigned:
		return -compareSignedUnsigned(b.Int(), a.Uint())
	case fa == numFloat && fb == numSigned:
		return compareFloatInt(a.Float(), b.Int())
	case fa == numSigned && fb == numFloat:
		return -compareFloatInt(b.Float(), a.Int())
	case fa == numFloat && fb == numUnsigned:
		return compareFloatUint(a.Float(), b.Uint())
	default:
		return -compareFloatUint(b.Float(), a.Uint())
	}
}

func compareSignedUnsigned(s int64, u uint64) int {
	if s < 0 {
		return -1
	}
	return cmp.Compare(uint64(s), u)
}

func compareFloatInt(f float64, i int64) int {
	if math.IsNaN(f) || math.IsInf(f, -1) {
		return -1
	}
	if math.IsInf(f, 1) {
		return 1
	}
	const prec = 128
	bf := new(big.Float).SetPrec(prec).SetFloat64(f)
	bi := new(big.Float).SetPrec(prec).SetInt64(i)
	return bf.Cmp(bi)
}

func compareFloatUint(f float64, u uint64) int {
	if math.IsNaN(f) || math.IsInf(f, -1) {
		return -1
	}
	if math.IsInf(f, 1) {
		return 1
	}
	const prec = 128
	bf := new(big.Float).SetPrec(prec).SetFloat64(f)
	bu := new(big.Float).SetPrec(prec).SetUint64(u)
	return bf.Cmp(bu)
}

func Facts[T any](w io.Writer, data T, o ...option.Opt) error {
	options := make([]option.Opt, 0, len(o)+1)
	options = append(options, option.OpT(func(t *table) error {
		t.suppressHeaders = true
		return nil
	}))
	options = append(options, o...)

	rt := reflect.TypeFor[T]()
	if rt.Kind() == reflect.Interface {
		// interface-typed input has no static schema; use the supplied value
		if any(data) == nil {
			return errors.New("facts: nil value")
		}
		rt = reflect.TypeOf(data)
	}
	_, isMap, err := inspectElementType(rt)
	if err != nil {
		return fmt.Errorf("facts: metadata: %w", err)
	}
	var t *table
	if isMap {
		t, err = newTableForRows(rt, []any{data}, w, "", options...)
	} else {
		t, err = newTableFor(rt, w, "", options...)
	}
	if err != nil {
		return fmt.Errorf("facts: %w", err)
	}
	f := &facts{table: t}
	maxWidth := f.factsMaxWidth(w)
	err = f.renderFacts(data, maxWidth)
	if err != nil {
		return fmt.Errorf("facts: %w", err)
	}
	return nil
}

func WithColumnTypeFormat[T any](fn func(v T) string) option.Opt {
	return option.OpT(func(t *table) error {
		if !t.autoTemplate {
			return nil
		}
		if fn == nil {
			return errors.New("column type formatter cannot be nil")
		}
		valueType := reflect.TypeFor[T]()
		funcName := t.registerTemplateFunc("tableColumnTypeFormat", fn)
		t.ensureAutoTemplateMaps()
		t.columnTypeFormats[valueType] = funcName
		return nil
	})
}

func WithColumnFormat[T any](name string, fn func(v T) string) option.Opt {
	return option.OpT(func(t *table) error {
		if !t.autoTemplate {
			return nil
		}
		if fn == nil {
			return errors.New("column formatter cannot be nil")
		}
		if strings.TrimSpace(name) == "" {
			return errors.New("column name cannot be empty")
		}
		valueType := reflect.TypeFor[T]()
		if !t.metadataReady {
			t.deferredOpts = append(t.deferredOpts, func(tbl *table) error {
				return tbl.applyColumnFormat(name, valueType, fn)
			})
			return nil
		}
		return t.applyColumnFormat(name, valueType, fn)
	})
}

func (t *table) applyColumnFormat(name string, valueType reflect.Type, fn any) error {
	meta, err := t.columnMetadata(name)
	if err != nil {
		return err
	}
	compatible := meta.typ == valueType ||
		(t.isMap && (valueType == anyType || (meta.pointer && valueType == reflect.PointerTo(meta.typ))))
	if !compatible {
		return fmt.Errorf("column %q has type %s, formatter expects %s", name, meta.typ, valueType)
	}
	funcName := t.registerTemplateFunc("tableColumnNameFormat", fn)
	t.ensureAutoTemplateMaps()
	t.columnNameFormats[name] = funcName
	return nil
}

func WithColumnTemplate(name, columnTmpl string) option.Opt {
	return option.OpT(func(t *table) error {
		if !t.autoTemplate {
			return nil
		}
		if strings.TrimSpace(name) == "" {
			return errors.New("column name cannot be empty")
		}
		if strings.TrimSpace(columnTmpl) == "" {
			return fmt.Errorf("column %q template cannot be empty", name)
		}
		if !t.metadataReady {
			t.deferredOpts = append(t.deferredOpts, func(tbl *table) error {
				return tbl.applyColumnTemplate(name, columnTmpl)
			})
			return nil
		}
		return t.applyColumnTemplate(name, columnTmpl)
	})
}

func (t *table) applyColumnTemplate(name, columnTmpl string) error {
	_, err := t.columnMetadata(name)
	if err != nil {
		return err
	}
	if strings.TrimSpace(columnTmpl) == "" {
		return fmt.Errorf("column %q template cannot be empty", name)
	}
	t.ensureAutoTemplateMaps()
	t.columnTemplates[name] = columnTmpl
	return nil
}

func WithIncludeColumns(names ...string) option.Opt {
	return option.OpT(func(t *table) error {
		if !t.autoTemplate {
			return nil
		}
		if !t.metadataReady {
			set := make(map[string]bool, len(names))
			for _, name := range names {
				if strings.TrimSpace(name) == "" {
					return errors.New("column name cannot be empty")
				}
				if t.pendingSkip[name] {
					return fmt.Errorf("column %q cannot be included and skipped", name)
				}
				set[name] = true
			}
			t.pendingInclude = set
			t.deferredOpts = append(t.deferredOpts, func(tbl *table) error {
				return tbl.applyIncludeColumns(names)
			})
			return nil
		}
		return t.applyIncludeColumns(names)
	})
}

func (t *table) applyIncludeColumns(names []string) error {
	set, err := t.columnSet(names)
	if err != nil {
		return err
	}
	for name := range set {
		skipped, exists := t.skipColumns[name]
		if exists && skipped {
			return fmt.Errorf("column %q cannot be included and skipped", name)
		}
	}
	t.ensureAutoTemplateMaps()
	t.includeColumns = set
	return nil
}

func WithSkipColumns(names ...string) option.Opt {
	return option.OpT(func(t *table) error {
		if !t.autoTemplate {
			return nil
		}
		if !t.metadataReady {
			set := make(map[string]bool, len(names))
			for _, name := range names {
				if strings.TrimSpace(name) == "" {
					return errors.New("column name cannot be empty")
				}
				if t.pendingInclude[name] {
					return fmt.Errorf("column %q cannot be included and skipped", name)
				}
				set[name] = true
			}
			t.pendingSkip = set
			t.deferredOpts = append(t.deferredOpts, func(tbl *table) error {
				return tbl.applySkipColumns(names)
			})
			return nil
		}
		return t.applySkipColumns(names)
	})
}

func (t *table) applySkipColumns(names []string) error {
	set, err := t.columnSet(names)
	if err != nil {
		return err
	}
	for name := range set {
		included, exists := t.includeColumns[name]
		if exists && included {
			return fmt.Errorf("column %q cannot be included and skipped", name)
		}
	}
	t.ensureAutoTemplateMaps()
	t.skipColumns = set
	return nil
}

// WithMaxWidth caps the total rendered row width and cell padding included.
func WithMaxWidth(chars int) option.Opt {
	return option.OpT(func(t *table) error {
		if chars <= 0 {
			return fmt.Errorf("%w: max width must be greater than 0", errs.ErrInvalidOption)
		}
		t.maxWidth = chars
		t.maxWidthExplicit = true
		return nil
	})
}

// WithMultilineCells renders line breaks inside cells as aligned physical rows.
func WithMultilineCells() option.Opt {
	return option.OpT(func(t *table) error {
		t.multilineCells = true
		return nil
	})
}

func WithFloat64AsPercent() option.Opt {
	return WithColumnTypeFormat(func(v float64) string {
		return percentString(v)
	})
}

func WithFloat64AsPercentPositiveColored() option.Opt {
	return option.OpT(func(t *table) error {
		return WithColumnTypeFormat(t.signedPercent)(t)
	})
}

// WithColumnGreenRedScale colors an auto-template column using a 5-step scale from green (lowest ranked values) to red
// (highest ranked values), based on unique seen-so-far values.
func WithColumnGreenRedScale(name string) option.Opt {
	return option.OpT(func(t *table) error {
		return t.setColumnScale(name, false)
	})
}

// WithColumnRedGreenScale colors an auto-template column using a 5-step scale from red (lowest ranked values) to green
// (highest ranked values), based on unique seen-so-far values.
func WithColumnRedGreenScale(name string) option.Opt {
	return option.OpT(func(t *table) error {
		return t.setColumnScale(name, true)
	})
}
