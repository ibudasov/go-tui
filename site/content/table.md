---
title: "Tables"
weight: 90
---

## Table

Renders rows with an explicit row template.
Use this when you want complete control over rendered columns.

{{< recorded name="table/basic" title="A table rendered with an explicit row template" >}}

Wide characters, emoji and escape sequences are measured in columns, and multiline cells stay aligned:

{{< recorded name="table/table-multiline" title="A table with multiline cells" >}}

## TableIter

Consumes an iterator (`iter.Seq2`) and renders rows incrementally.
Iterator fetch errors are reported with row numbers.
`WithSortBy` collects the entire iterator before rendering, so use it with a finite iterator.

{{< recorded name="table/table-iter" title="Rows streaming into a table from an iterator" >}}

## TableX

Auto-generates a row template from struct metadata.
Use this for quick tabular output with minimal setup.
`TableAuto` takes options to skip, include, format and color columns.

Sort services by region, then by latency from highest to lowest within each
region:

```go
err := tui.TableAuto(os.Stdout, services,
    tui.WithSortBy("Region asc", "Latency desc"),
)
```

Use `WithSortBy` with `Table`, `TableAuto`, or `TableIter` to sort by multiple
columns in priority order. Each column can
be a struct field, nested field path, or header (including a `header` tag).
The optional direction is case insensitive and defaults to ascending. Strings,
booleans, numbers and `time.Time` are supported; nil pointers sort first in
ascending order. Equal rows retain their input order, and the input slice is
not changed. Field names take precedence over headers; duplicate headers are
rejected as ambiguous.

{{< recorded name="table/table-auto" title="Automatic tables with column options" >}}

String-keyed maps (`[]map[string]any`, typed `map[string]V`, or `*map[string]V`)
work across `TableAuto`, `Table`, `TableIter`, and `Facts` (Go uses
`map[string]any` for heterogeneous values because `comparable` is a type
constraint, not a value type). Keys are discovered across rows in sorted order
and each column infers its type and alignment from observed values; automatic
cells render missing or `nil` values empty, whereas explicit templates on
concrete-valued maps use the value type's zero value. Automatic `TableIter`
tables also buffer map rows to discover columns, so use a finite iterator
(explicit templates without `WithSortBy` remain streaming).

{{< recorded name="table/table-maps" title="Automatic table rendered from map rows" >}}

## Facts

`Facts` prints a single struct as a vertical list of fields and values.

{{< example name="table/facts" >}}

## Header inference and tags

- Header names are inferred from `json` / `xml` tags first, then field names.
- `header:"CUSTOM"` overrides inferred headers.
- Header options: `align-right` and `align-left`.
- Nested structs are flattened unless the nested type exposes `String()`.

## Template helpers

Table templates use predefined helper functions documented in
[Template functions](themes.md#template-functions).
