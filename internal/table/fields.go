// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package table

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

var (
	anyType          = reflect.TypeFor[any]()
	stringType       = reflect.TypeFor[string]()
	timeType         = reflect.TypeFor[time.Time]()
	timeDurationType = reflect.TypeFor[time.Duration]()
	fmtStringerType  = reflect.TypeFor[fmt.Stringer]()
)

func (t *table) fieldValueByPath(v any, path string) (any, bool) {
	return t.resolvePath(v, path, false)
}

func (t *table) resolvePath(v any, path string, allowMethods bool) (any, bool) {
	if v == nil {
		return nil, false
	}
	raw := reflect.ValueOf(v)
	rest := path
	for rest != "" {
		var ok bool
		raw, ok = t.unwrapReflectValue(raw)
		if !ok {
			return nil, false
		}
		switch raw.Kind() {
		case reflect.Map:
			if val := t.mapLookup(raw, rest); val.IsValid() {
				return t.unwrapInterfaceResult(val)
			}
			head, tail, hasDot := strings.Cut(rest, ".")
			if !hasDot {
				return nil, false
			}
			next := t.mapLookup(raw, head)
			if !next.IsValid() {
				return nil, false
			}
			raw = next
			rest = tail
		default:
			head, tail, _ := strings.Cut(rest, ".")
			next, ok := t.stepField(raw, head, allowMethods)
			if !ok {
				return nil, false
			}
			raw = next
			rest = tail
		}
	}
	return t.unwrapInterfaceResult(raw)
}

func (*table) stepField(raw reflect.Value, name string, allowMethods bool) (reflect.Value, bool) {
	if raw.Kind() == reflect.Struct {
		if field := raw.FieldByName(name); field.IsValid() {
			return field, true
		}
	}
	if !allowMethods {
		return reflect.Value{}, false
	}
	method := raw.MethodByName(name)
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

func (*table) unwrapReflectValue(v reflect.Value) (reflect.Value, bool) {
	for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	return v, v.IsValid()
}

func (t *table) unwrapInterfaceResult(v reflect.Value) (any, bool) {
	unwrapped, ok := t.unwrapReflectValue(v)
	if !ok || !unwrapped.CanInterface() {
		return nil, false
	}
	return unwrapped.Interface(), true
}

func (*table) unwrapMapValue(row any) (reflect.Value, bool) {
	if row == nil {
		return reflect.Value{}, false
	}
	rv := reflect.ValueOf(row)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return reflect.Value{}, false
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Map || rv.IsNil() {
		return reflect.Value{}, false
	}
	return rv, true
}

func (*table) mapLookup(rv reflect.Value, key string) reflect.Value {
	if !rv.IsValid() || rv.Kind() != reflect.Map || rv.IsNil() {
		return reflect.Value{}
	}
	keyType := rv.Type().Key()
	if keyType.Kind() != reflect.String {
		return reflect.Value{}
	}
	kv := reflect.ValueOf(key)
	if keyType != kv.Type() {
		kv = kv.Convert(keyType)
	}
	return rv.MapIndex(kv)
}

func cloneMapRow(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return v
		}
		elem := rv.Elem()
		ptr := reflect.New(elem.Type())
		if !elem.IsNil() {
			ptr.Elem().Set(shallowCloneMap(elem))
		}
		return ptr.Interface()
	}
	if rv.IsNil() {
		return v
	}
	return shallowCloneMap(rv).Interface()
}

func shallowCloneMap(rv reflect.Value) reflect.Value {
	cloned := reflect.MakeMapWithSize(rv.Type(), rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		cloned.SetMapIndex(iter.Key(), iter.Value())
	}
	return cloned
}

// theoretically we could make this public with additional options.
type fieldMetadata struct {
	header          string
	name            string
	autoHeader      bool
	alignRight      bool
	stringer        bool
	kind            reflect.Kind
	typ             reflect.Type
	pointer         bool
	isMapColumn     bool
	numericOnly     bool
	hasFloat        bool
	sortableDynamic bool
}

func (f *fieldMetadata) Template() string {
	if f.stringer {
		return "{{tableString ." + f.name + "}}"
	}
	switch f.kind {
	case reflect.Bool:
		return "{{if ." + f.name + "}}yes{{else}}no{{end}}"
	case reflect.Float32, reflect.Float64:
		return "{{printf \"%.2f\" ." + f.name + "}}"
	default:
		return "{{." + f.name + "}}"
	}
}

type structFields []*fieldMetadata

func (s structFields) Template() string {
	parts := make([]string, len(s))
	for i, col := range s {
		parts[i] = col.Template()
	}

	return strings.Join(parts, "\t")
}

func isMapOrPtrToMap(rt reflect.Type) bool {
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return rt.Kind() == reflect.Map
}

// inspectElementType validates rt and reports whether it is a string-keyed map.
func inspectElementType(rt reflect.Type) (reflect.Type, bool, error) {
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() == reflect.Interface {
		return nil, false, fmt.Errorf("interface type %s is not supported, use a concrete struct or map type", rt)
	}
	if rt.Kind() == reflect.Map {
		if rt.Key().Kind() != reflect.String {
			return nil, false, fmt.Errorf("expected map with string keys, got %s", rt)
		}
		return rt, true, nil
	}
	if rt.Kind() != reflect.Struct {
		return nil, false, fmt.Errorf("expected struct or map with string keys, got %s", rt.Kind())
	}
	return rt, false, nil
}

// structFieldsForType reflects columns from static type information only, so
// interface element types are rejected: there is no value to infer a schema from.
func structFieldsForType(rt reflect.Type) (structFields, error) {
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() == reflect.Interface {
		return nil, fmt.Errorf("interface type %s is not supported, use a concrete struct type", rt)
	}
	if rt.Kind() != reflect.Struct {
		return nil, fmt.Errorf("expected struct or pointer to struct, got %s", rt.Kind())
	}
	return reflectStructFields(rt, map[reflect.Type]struct{}{})
}

type mapColumnAcc struct {
	hasValue        bool
	uniformType     reflect.Type
	heterogeneous   bool
	allPointers     bool
	allNumeric      bool
	hasFloat        bool
	sortableDynamic bool
}

func (*table) newMapColumnAcc() *mapColumnAcc {
	return &mapColumnAcc{
		allPointers:     true,
		allNumeric:      true,
		sortableDynamic: true,
	}
}

func (a *mapColumnAcc) observe(val reflect.Value) {
	for val.Kind() == reflect.Interface {
		if val.IsNil() {
			return
		}
		val = val.Elem()
	}
	isPtr := val.Kind() == reflect.Pointer
	vt := val.Type()
	if isPtr {
		vt = vt.Elem()
	}
	if !a.hasValue {
		a.hasValue = true
		a.uniformType = vt
	} else if a.uniformType != vt {
		a.heterogeneous = true
	}
	if !isPtr {
		a.allPointers = false
	}
	if !a.isNumericKind(vt.Kind()) {
		a.allNumeric = false
	}
	if vt.Kind() == reflect.Float32 || vt.Kind() == reflect.Float64 {
		a.hasFloat = true
	}
	if !isSortableType(vt, vt.Kind()) {
		a.sortableDynamic = false
	}
}

func (*mapColumnAcc) isNumericKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func (a *mapColumnAcc) metadata(name string, elemType reflect.Type) *fieldMetadata {
	meta := &fieldMetadata{
		name:            name,
		header:          strings.ToUpper(name),
		autoHeader:      true,
		isMapColumn:     true,
		hasFloat:        a.hasFloat,
		sortableDynamic: a.sortableDynamic,
	}
	if a.hasValue && !a.heterogeneous {
		meta.typ = a.uniformType
		meta.kind = a.uniformType.Kind()
		meta.stringer = typeImplementsStringer(a.uniformType)
		meta.pointer = a.allPointers
		meta.alignRight = a.allNumeric
		meta.numericOnly = a.allNumeric
		return meta
	}
	meta.typ = elemType
	if !a.hasValue && elemType.Kind() == reflect.Pointer {
		meta.typ = elemType.Elem()
		meta.pointer = true
	}
	meta.kind = meta.typ.Kind()
	meta.stringer = typeImplementsStringer(meta.typ)
	meta.alignRight = a.hasValue && a.allNumeric
	meta.numericOnly = a.hasValue && a.allNumeric
	return meta
}

func (t *table) discoverMapFields(rows []any) structFields {
	elemType := t.mapType.Elem()
	acc := map[string]*mapColumnAcc{}
	for _, row := range rows {
		rv, ok := t.unwrapMapValue(row)
		if !ok {
			continue
		}
		for _, k := range rv.MapKeys() {
			key := k.String()
			a, exists := acc[key]
			if !exists {
				a = t.newMapColumnAcc()
				acc[key] = a
			}
			a.observe(rv.MapIndex(k))
		}
	}
	keys := make([]string, 0, len(acc))
	for k := range acc {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make(structFields, 0, len(keys))
	for _, k := range keys {
		out = append(out, acc[k].metadata(k, elemType))
	}
	return out
}

func isSortableType(typ reflect.Type, kind reflect.Kind) bool {
	if typ == timeType {
		return true
	}
	switch kind {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Uintptr, reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

//nolint:cyclop // TODO: fix
func reflectStructFields(rt reflect.Type, stack map[reflect.Type]struct{}) (structFields, error) {
	_, ok := stack[rt]
	if ok {
		return nil, nil
	}
	stack[rt] = struct{}{}
	defer delete(stack, rt)
	var out structFields
	for f := range rt.Fields() {
		if !f.IsExported() {
			continue
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = f.Type.Elem()
		}
		isStringer := typeImplementsStringer(ft)
		if ft.Kind() == reflect.Struct && !isStringer {
			nested, err := reflectStructFields(ft, stack)
			if err != nil {
				return nil, fmt.Errorf("nested %s: %w", f.Name, err)
			}
			for _, n := range nested {
				if n.autoHeader {
					n.header = strings.ToUpper(f.Name + "." + n.header)
				}
				n.name = f.Name + "." + n.name
				out = append(out, n)
			}
			continue
		}
		meta, err := reflectFieldMetadata(ft, f.Tag, f.Name)
		if errors.Is(err, errCannotUse) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		meta.pointer = f.Type.Kind() == reflect.Pointer
		out = append(out, meta)
	}

	return out, nil
}

var errCannotUse = errors.New("cannot use")

func reflectFieldMetadata(ft reflect.Type, tag reflect.StructTag, name string) (*fieldMetadata, error) {
	meta := fieldMetadata{
		autoHeader: tag.Get("header") == "",
		kind:       ft.Kind(),
		name:       name,
		stringer:   typeImplementsStringer(ft),
		typ:        ft,
	}
	switch ft.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		meta.alignRight = true
	case reflect.Bool, reflect.String:
		meta.kind = ft.Kind()
	default:
		if meta.autoHeader && !meta.stringer {
			return nil, fmt.Errorf("%w %s without explicit header tag", errCannotUse, ft.Kind())
		}
	}
	if tag.Get("header") == "" {
		meta.header = strings.ToUpper(name)
	} else {
		queue := strings.Split(tag.Get("header"), ",")
		meta.header = queue[0]
		queue = queue[1:]
		for len(queue) > 0 {
			option := strings.TrimSpace(queue[0])
			queue = queue[1:]
			switch option {
			case "align-right":
				meta.alignRight = true
			case "align-left":
				meta.alignRight = false
			default:
				return nil, fmt.Errorf("unknown header option: %q", option)
			}
		}
	}

	return &meta, nil
}

func typeImplementsStringer(typ reflect.Type) bool {
	if typ == nil {
		return false
	}
	if typ.Implements(fmtStringerType) {
		return true
	}
	return typ.Kind() != reflect.Pointer && reflect.PointerTo(typ).Implements(fmtStringerType)
}
