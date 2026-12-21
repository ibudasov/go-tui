// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package table

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nfx/go-tui/internal/ansi"
	"github.com/nfx/go-tui/internal/color"
	"github.com/nfx/go-tui/internal/errs"
	"github.com/nfx/go-tui/internal/option"
	"github.com/nfx/go-tui/internal/term"
	"github.com/nfx/go-tui/theme"

	"github.com/nfx/go-tui/internal/assert"
	"github.com/nfx/go-tui/terst"
)

type mapStringerValue struct {
	label string
}

func (v mapStringerValue) String() string {
	return "val:" + v.label
}

type mapKey string

type namedMapRow map[string]any

func issue267Rows() []map[string]any {
	return []map[string]any{
		{"foo": "bar"},
		{"bar": 1},
		{"foo": "baz", "zap": 3},
		{"bar": "baz", "zap": 4},
	}
}

func TestTableMapIssue267Shape(t *testing.T) {
	data := issue267Rows()

	for _, run := range []struct {
		name string
		fn   func(*bytes.Buffer, ...option.Opt) error
	}{
		{"auto", func(b *bytes.Buffer, o ...option.Opt) error { return TableAuto(b, data, o...) }},
		{"empty_tmpl", func(b *bytes.Buffer, o ...option.Opt) error { return Table(b, "", data, o...) }},
	} {
		t.Run(run.name, func(t *testing.T) {
			terst.WithEnv(t)
			var buf bytes.Buffer
			assert.NoError(t, run.fn(&buf))
			out := buf.String()
			assert.NotContains(t, out, "<no value>")
			assert.NotContains(t, out, "<nil>")

			gotLines := lines(out)
			assert.Equal(t, 5, len(gotLines))
			// Columns are sorted alphabetically: BAR, FOO, ZAP.
			// ZAP is uniform int (right-aligned), BAR and FOO are left-aligned.
			barIdx := strings.Index(gotLines[0], "BAR")
			fooIdx := strings.Index(gotLines[0], "FOO")
			zapIdx := strings.Index(gotLines[0], "ZAP")
			assert.True(t, barIdx >= 0 && fooIdx > barIdx && zapIdx > fooIdx)
			assert.Equal(t, fooIdx, strings.Index(gotLines[1], "bar"))
			assert.Equal(t, barIdx, strings.Index(gotLines[2], "1"))
			assert.Equal(t, fooIdx, strings.Index(gotLines[3], "baz"))
			assert.True(t, strings.Index(gotLines[3], "3") > zapIdx)
			assert.Equal(t, barIdx, strings.Index(gotLines[4], "baz"))
			assert.True(t, strings.Index(gotLines[4], "4") > zapIdx)

			// Verify structured events and no empty SGR wrappers under FORCE_COLOR=3.
			themedTable(t, theme.New(), "FORCE_COLOR=3")
			var colored bytes.Buffer
			assert.NoError(t, run.fn(&colored))
			assert.NotContains(t, colored.String(), "m\x1b[0m")

			var events []tableEvent
			assert.NoError(t, run.fn(&bytes.Buffer{}, option.OpT(func(tbl *table) error {
				tbl.eventSink = func(ev tableEvent) { events = append(events, ev) }
				return nil
			})))
			begin, ok := events[0].(tableBegin)
			assert.True(t, ok)
			assert.Equal(t, []tableColumnInfo{
				{Header: "BAR", Kind: "interface"},
				{Header: "FOO", Kind: "string"},
				{Header: "ZAP", Kind: "int"},
			}, begin.Columns)
		})
	}
}

func TestTableMapHomogeneousAndNamedTypes(t *testing.T) {
	t.Run("string_map", func(t *testing.T) {
		data := []map[string]string{{"b": "two", "a": "one"}}
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, data))
		assert.Equal(t, []string{"A    B    ", "one  two  "}, lines(buf.String()))
	})

	t.Run("int_map", func(t *testing.T) {
		data := []map[string]int{{"n": 42}, {"m": 7, "n": 1}}
		events := collectEvents(t, "", data)
		assert.Equal(t, 4, len(events))
		// Missing key in map[string]int renders empty cell, not 0.
		r1 := mustTableRow(t, events[1]).Cells
		r2 := mustTableRow(t, events[2]).Cells
		assert.Equal(t, "", strings.TrimSpace(r1[0]))
		assert.Equal(t, "42", strings.TrimSpace(r1[1]))
		assert.Equal(t, "7", strings.TrimSpace(r2[0]))
		assert.Equal(t, "1", strings.TrimSpace(r2[1]))
	})

	t.Run("float64_map", func(t *testing.T) {
		data := []map[string]float64{{"rate": 1.234}}
		events := collectEvents(t, "", data)
		assert.Equal(t, "1.23", strings.TrimSpace(mustTableRow(t, events[1]).Cells[0]))
	})

	t.Run("bool_map", func(t *testing.T) {
		data := []map[string]bool{{"ok": true}, {"ok": false}}
		events := collectEvents(t, "", data)
		assert.Equal(t, "yes", strings.TrimSpace(mustTableRow(t, events[1]).Cells[0]))
		assert.Equal(t, "no", strings.TrimSpace(mustTableRow(t, events[2]).Cells[0]))
	})

	t.Run("time_map", func(t *testing.T) {
		when := time.Date(2026, 2, 3, 4, 5, 0, 0, time.UTC)
		data := []map[string]time.Time{{"at": when}}
		events := collectEvents(t, "", data)
		assert.Contains(t, mustTableRow(t, events[1]).Cells[0], "2026-02-03")
	})

	t.Run("named_map_type", func(t *testing.T) {
		data := []namedMapRow{{"k": "v"}, {"k": "w", "n": 5}}
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, data))
		assert.Contains(t, buf.String(), "K")
		assert.Contains(t, buf.String(), "N")
		assert.Contains(t, buf.String(), "w")
	})

	t.Run("pointer_to_map", func(t *testing.T) {
		r1 := map[string]any{"a": "one"}
		r2 := map[string]any{"b": 2}
		data := []*map[string]any{&r1, nil, &r2}
		events := collectEvents(t, "", data)
		assert.Equal(t, 5, len(events))
		assert.Equal(t, "one", strings.TrimSpace(mustTableRow(t, events[1]).Cells[0]))
		assert.Equal(t, "", strings.TrimSpace(mustTableRow(t, events[2]).Cells[0]))
		assert.Equal(t, "", strings.TrimSpace(mustTableRow(t, events[2]).Cells[1]))
		assert.Equal(t, "2", strings.TrimSpace(mustTableRow(t, events[3]).Cells[1]))
	})

	t.Run("defined_string_key_type", func(t *testing.T) {
		data := []map[mapKey]any{
			{mapKey("alpha"): "x", mapKey("beta"): 10},
			{mapKey("alpha"): "y"},
		}
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, data, WithSortBy("alpha desc")))
		got := lines(buf.String())
		assert.Equal(t, 3, len(got))
		assert.Contains(t, got[0], "ALPHA")
		assert.Contains(t, got[0], "BETA")
		assert.Contains(t, got[1], "y")
		assert.Contains(t, got[2], "x")
		assert.Contains(t, got[2], "10")
	})
}

func TestTableMapEdgeCases(t *testing.T) {
	t.Run("nil_rows_and_nil_values", func(t *testing.T) {
		data := []map[string]any{
			nil,
			{"foo": nil, "bar": "ok"},
			{"foo": "here"},
		}
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, data))
		out := buf.String()
		assert.NotContains(t, out, "<no value>")
		assert.NotContains(t, out, "<nil>")
		assert.Contains(t, out, "ok")
		assert.Contains(t, out, "here")
	})

	t.Run("empty_slice_and_empty_maps", func(t *testing.T) {
		for _, data := range [][]map[string]any{
			{},
			{{}, {}},
		} {
			var buf bytes.Buffer
			assert.NoError(t, TableAuto(&buf, data))
			assert.Equal(t, "", buf.String())

			events := collectEvents(t, "", data)
			assert.Equal(t, 2, len(events))
			begin, ok := events[0].(tableBegin)
			assert.True(t, ok)
			assert.Equal(t, 0, len(begin.Columns))
			end, ok := events[1].(tableEnd)
			assert.True(t, ok)
			assert.Equal(t, 0, end.Rows)
		}

		// Explicit template on empty slice still renders column headers.
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, "{{.foo}}\t{{.bar}}", []map[string]any{}))
		assert.Equal(t, "FOO  BAR  \n", buf.String())
	})

	t.Run("special_keys_and_index_header_extraction", func(t *testing.T) {
		data := []map[string]any{
			{"user-id": 101, "a.b": "dot", "1 col": "num"},
			{"user-id": 202},
		}
		var auto bytes.Buffer
		assert.NoError(t, TableAuto(&auto, data))
		assert.Contains(t, auto.String(), "1 COL")
		assert.Contains(t, auto.String(), "A.B")
		assert.Contains(t, auto.String(), "USER-ID")
		assert.Contains(t, auto.String(), "101")
		assert.Contains(t, auto.String(), "dot")

		var explicit bytes.Buffer
		assert.NoError(t, Table(&explicit, `{{index . "user-id"}}`+"\t"+`{{index . "a.b"}}`, data))
		got := lines(explicit.String())
		assert.Equal(t, 3, len(got))
		assert.Contains(t, got[0], "USER-ID")
		assert.Contains(t, got[0], "A.B")
		assert.Contains(t, got[1], "101")
		assert.Contains(t, got[1], "dot")
		assert.Contains(t, got[2], "202")
		assert.NotContains(t, explicit.String(), "<no value>")
	})

	t.Run("nested_paths_and_missing_owner", func(t *testing.T) {
		type owner struct{ Name string }
		data := []map[string]any{
			{"Name": "zeta", "Owner": owner{Name: "Zoe"}},
			{"Name": "no-owner"},
			{"Name": "alpha", "Owner": &owner{Name: "Ada"}},
			{"Name": "nil-owner", "Owner": (*owner)(nil)},
		}
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, "{{.Name}}\t{{.Owner.Name}}", data, WithSortBy("Owner.Name")))
		out := buf.String()
		assert.NotContains(t, out, "<no value>")
		assert.NotContains(t, out, "<nil>")
		got := lines(out)
		assert.Equal(t, 5, len(got))
		// Rows with missing or nil Owner sort before Ada and Zoe.
		assert.True(t, strings.Index(out, "Ada") < strings.Index(out, "Zoe"))
		assert.True(t, strings.Index(out, "no-owner") < strings.Index(out, "Ada"))
		assert.True(t, strings.Index(out, "nil-owner") < strings.Index(out, "Ada"))
	})

	t.Run("if_conditional_missing_key_takes_else", func(t *testing.T) {
		data := []map[string]any{
			{"name": "a", "flag": "yes"},
			{"name": "b"},
			{"name": "c", "flag": nil},
		}
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, `{{.name}}`+"\t"+`{{if .flag}}{{.flag}}{{else}}none{{end}}`, data))
		assert.Contains(t, buf.String(), "yes")
		assert.Contains(t, buf.String(), "none")
		assert.NotContains(t, buf.String(), "<no value>")
		assert.NotContains(t, buf.String(), "<nil>")
	})

	t.Run("stringer_and_typed_nil_pointers", func(t *testing.T) {
		n := 7
		data := []map[string]any{
			{
				"val": mapStringerValue{label: "v"},
				"ptr": &pointerStringerStruct{Value: "p"},
				"num": &n,
			},
			{
				"ptr": (*pointerStringerStruct)(nil),
				"num": (*int)(nil),
			},
		}
		events := collectEvents(t, "", data)
		r1 := mustTableRow(t, events[1]).Cells
		r2 := mustTableRow(t, events[2]).Cells
		assert.Equal(t, "7", strings.TrimSpace(r1[0]))
		assert.Equal(t, "stringer:p", strings.TrimSpace(r1[1]))
		assert.Equal(t, "val:v", strings.TrimSpace(r1[2]))
		assert.Equal(t, "", strings.TrimSpace(r2[0]))
		assert.Equal(t, "<nil>", strings.TrimSpace(r2[1]))

		// Typed-nil pointer with WithColumnFormat returns "" instead of panicking or "<nil>".
		events = collectEvents(t, "", data,
			WithColumnFormat("ptr", func(s *pointerStringerStruct) string { return s.Value }),
			WithColumnFormat("num", func(v int) string { return strconv.Itoa(v * 2) }),
		)
		assert.Equal(t, "14", strings.TrimSpace(mustTableRow(t, events[1]).Cells[0]))
		assert.Equal(t, "p", strings.TrimSpace(mustTableRow(t, events[1]).Cells[1]))
		assert.Equal(t, "", strings.TrimSpace(mustTableRow(t, events[2]).Cells[0]))
		assert.Equal(t, "", strings.TrimSpace(mustTableRow(t, events[2]).Cells[1]))
	})

	t.Run("typed_int_map_preserves_type_in_explicit_template", func(t *testing.T) {
		data := []map[string]int{{"count": 4}, {"other": 1}}
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, `{{printf "%03d" .count}}`, data))
		got := lines(buf.String())
		assert.Equal(t, 3, len(got))
		assert.Equal(t, "004", strings.TrimSpace(got[1]))
		assert.Equal(t, "000", strings.TrimSpace(got[2]))
	})

	t.Run("multiline_maxwidth_and_theme_slots", func(t *testing.T) {
		th := theme.New()
		th.Table.Header = `[{{ .Name }}:{{ .Kind }}]`
		th.Table.Cell = `<{{ .Value }}>`
		themedTable(t, th)
		data := []map[string]any{
			{"a": "one\ntwo", "b": 1},
			{"a": "three"},
		}
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, data, WithMultilineCells(), WithMaxWidth(24)))
		out := buf.String()
		assert.Contains(t, out, "[a:string]")
		assert.Contains(t, out, "[b:int]")
		assert.Contains(t, out, "<one>")
		assert.Contains(t, out, "<two>")
		assert.Contains(t, out, "<1>")
		// Missing key "b" in second row must not be wrapped by Cell slot.
		assert.NotContains(t, out, "<>")

		// Long cell values respect WithMaxWidth across rows.
		terst.WithEnv(t)
		themedTable(t, theme.New())
		buf.Reset()
		longData := []map[string]any{{"a": strings.Repeat("x", 30), "b": "short"}}
		assert.NoError(t, TableAuto(&buf, longData, WithMaxWidth(15)))
		assert.Contains(t, buf.String(), "…")
		for line := range strings.SplitSeq(strings.TrimRight(buf.String(), "\n"), "\n") {
			assert.True(t, ansi.Text(line).Width() <= 15)
		}
	})
}

func TestTableMapErrorsAndPreIterationValidation(t *testing.T) {
	t.Run("interface_elements_still_rejected", func(t *testing.T) {
		var buf bytes.Buffer
		assert.Error(t, Table[any](&buf, "{{.}}", []any{map[string]any{"a": 1}}))
		assert.Error(t, TableAuto[any](&buf, []any{map[string]any{"a": 1}}))
		assert.Error(t, TableIter[any](&buf, "{{.}}", iterate([]any{map[string]any{"a": 1}})))
	})

	t.Run("non_string_map_keys_rejected", func(t *testing.T) {
		data := []map[int]string{{1: "a"}}
		assert.Error(t, TableAuto(&bytes.Buffer{}, data))
		assert.Error(t, Table(&bytes.Buffer{}, "{{.}}", data))
		assert.Error(t, TableIter(&bytes.Buffer{}, "", iterate(data)))
		assert.Error(t, Facts(&bytes.Buffer{}, map[int]string{1: "a"}))
	})

	t.Run("table_iter_validates_static_options_before_consuming_iterator", func(t *testing.T) {
		cases := []struct {
			name    string
			opt     option.Opt
			wantErr error
		}{
			{"wrong_widget", option.WithHideAnswer(), errs.ErrBug},
			{"max_width_zero", WithMaxWidth(0), errs.ErrInvalidOption},
			{"empty_sort", WithSortBy(), errs.ErrInvalidOption},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				consumed := false
				it := func(yield func(map[string]any, error) bool) {
					consumed = true
					yield(map[string]any{"a": 1}, nil)
				}
				err := TableIter(&bytes.Buffer{}, "", it, tc.opt)
				assert.ErrorIs(t, err, tc.wantErr)
				assert.True(t, !consumed)
			})
		}
	})

	t.Run("unknown_and_incompatible_column_options", func(t *testing.T) {
		data := issue267Rows()
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithIncludeColumns("missing")))
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithSkipColumns("missing")))
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithIncludeColumns("foo"), WithSkipColumns("foo")))
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithColumnTemplate("missing", "{{.}}")))
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithColumnGreenRedScale("missing")))

		// Incompatible concrete WithColumnFormat on uniform int column "zap".
		err := TableAuto(&bytes.Buffer{}, data, WithColumnFormat("zap", func(v string) string { return v }))
		assert.Error(t, err)

		// Incompatible concrete WithColumnFormat on heterogeneous column "bar".
		err = TableAuto(&bytes.Buffer{}, data, WithColumnFormat("bar", func(v int) string { return strconv.Itoa(v) }))
		assert.Error(t, err)

		// Unsortable value in column.
		unsortable := []map[string]any{{"tags": []string{"a"}}, {"tags": []string{"b"}}}
		err = TableAuto(&bytes.Buffer{}, unsortable, WithSortBy("tags"))
		assert.Error(t, err)

		// Non-numeric column rejected for green-red scale.
		err = TableAuto(&bytes.Buffer{}, data, WithColumnGreenRedScale("foo"))
		assert.Error(t, err)
		err = TableAuto(&bytes.Buffer{}, data, WithColumnGreenRedScale("bar"))
		assert.Error(t, err)
	})
}

func TestTableMapIterModes(t *testing.T) {
	t.Run("auto_template_discovers_late_keys_past_row_10", func(t *testing.T) {
		rows := make([]map[string]any, 13)
		for i := range rows {
			rows[i] = map[string]any{"id": i}
		}
		rows[11]["late"] = "appeared"
		rows[12]["late"] = "ok"

		var buf bytes.Buffer
		assert.NoError(t, TableIter(&buf, "", iterate(rows)))
		out := buf.String()
		assert.Contains(t, out, "ID")
		assert.Contains(t, out, "LATE")
		// Batch 1 locks LATE width to header length (4), truncating "appeared".
		assert.Contains(t, out, "app…")
		assert.Contains(t, out, "ok")
	})

	t.Run("explicit_template_streams_every_10_rows", func(t *testing.T) {
		var buf bytes.Buffer
		flushedBeforeEnd := false
		it := func(yield func(map[string]any, error) bool) {
			for i := range 12 {
				if i == 10 && buf.Len() > 0 {
					flushedBeforeEnd = true
				}
				if !yield(map[string]any{"name": fmt.Sprintf("r%02d", i)}, nil) {
					return
				}
			}
		}
		assert.NoError(t, TableIter(&buf, "{{.name}}", it))
		assert.True(t, flushedBeforeEnd)
		assert.Contains(t, buf.String(), "r11")
	})

	t.Run("explicit_template_with_sort_by_non_template_key", func(t *testing.T) {
		rows := []map[string]any{
			{"name": "third", "rank": 30},
			{"name": "first", "rank": 10},
			{"name": "second", "rank": 20},
		}
		var buf bytes.Buffer
		assert.NoError(t, TableIter(&buf, "{{.name}}", iterate(rows), WithSortBy("rank")))
		got := lines(buf.String())
		assert.Equal(t, []string{"NAME", "first", "second", "third"}, trimLines(got))
	})

	t.Run("fetch_error_reports_row_without_partial_output", func(t *testing.T) {
		fetchErr := errors.New("boom")
		it := func(yield func(map[string]any, error) bool) {
			if yield(map[string]any{"a": 1}, nil) {
				yield(nil, fetchErr)
			}
		}
		var buf bytes.Buffer
		err := TableIter(&buf, "", it)
		assert.ErrorIs(t, err, fetchErr)
		assert.Contains(t, err.Error(), "row 1: fetch")
		assert.Equal(t, "", buf.String())
	})
}

func TestTableMapOptions(t *testing.T) {
	t.Run("sort_by_multi_asc_desc_and_input_unmutated", func(t *testing.T) {
		data := []map[string]any{
			{"id": "a", "group": "z", "rank": 2},
			{"id": "b", "group": "a", "rank": 1},
			{"id": "c", "group": "a", "rank": 3},
			{"id": "d", "group": "a", "rank": 3},
		}
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, "{{.id}}", data, WithSortBy("GROUP asc", "rank desc")))
		got := trimLines(lines(buf.String()))
		assert.Equal(t, []string{"ID", "c", "d", "b", "a"}, got)
		// Input slice remains untouched.
		assert.Equal(t, "a", data[0]["id"])
	})

	t.Run("sort_by_missing_keys_first_and_transitive_mixed_types", func(t *testing.T) {
		// Include [10, "2", 3] in multiple permutations plus bool, time, and missing/nil.
		t1 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		data := []map[string]any{
			{"id": "str2", "v": "2"},
			{"id": "n10", "v": 10},
			{"id": "missing"},
			{"id": "t2", "v": t2},
			{"id": "nil", "v": nil},
			{"id": "btrue", "v": true},
			{"id": "n3", "v": 3},
			{"id": "t1", "v": t1},
			{"id": "bfalse", "v": false},
		}
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, "{{.id}}", data, WithSortBy("v")))
		got := trimLines(lines(buf.String()))
		// Expected total order: missing & nil (stable), bool (false < true), numbers (3 < 10), time (t1 < t2), string
		// ("2").
		assert.Equal(t, []string{"ID", "missing", "nil", "bfalse", "btrue", "n3", "n10", "t1", "t2", "str2"}, got)
	})

	t.Run("sort_by_large_int64_uint64_and_float64_precision", func(t *testing.T) {
		// Values > 2^53 where float64 loses precision if int64/uint64 are cast to float64.
		const bigA int64 = (1 << 53) + 1
		const bigB int64 = (1 << 53) + 2
		const bigU uint64 = (1 << 53) + 3
		data := []map[string]any{
			{"id": "u3", "v": bigU},
			{"id": "neg", "v": int64(-5)},
			{"id": "i2", "v": bigB},
			{"id": "nan", "v": math.NaN()},
			{"id": "f_huge", "v": float64(1 << 60)},
			{"id": "i1", "v": bigA},
			{"id": "f_exact", "v": float64(1 << 53)},
		}
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, "{{.id}}", data, WithSortBy("v")))
		got := trimLines(lines(buf.String()))
		assert.Equal(t, []string{"ID", "nan", "neg", "f_exact", "i1", "i2", "u3", "f_huge"}, got)
	})

	t.Run("include_and_skip_columns", func(t *testing.T) {
		data := issue267Rows()
		events := collectEvents(t, "", data, WithIncludeColumns("zap", "foo"))
		begin, ok := events[0].(tableBegin)
		assert.True(t, ok)
		assert.Equal(t, 2, len(begin.Columns))
		assert.Equal(t, "FOO", begin.Columns[0].Header)
		assert.Equal(t, "ZAP", begin.Columns[1].Header)

		events = collectEvents(t, "", data, WithSkipColumns("bar"))
		begin, ok = events[0].(tableBegin)
		assert.True(t, ok)
		assert.Equal(t, 2, len(begin.Columns))
		assert.Equal(t, "FOO", begin.Columns[0].Header)
		assert.Equal(t, "ZAP", begin.Columns[1].Header)
	})

	t.Run("formatters_percent_and_template", func(t *testing.T) {
		themedTable(t, theme.New(), "FORCE_COLOR=3")
		roles := term.Default.BindTheme(t.Context(), term.Default.CurrentTheme(), &bytes.Buffer{}, nil).Roles
		ratePtr := 0.25
		data := []map[string]any{
			{"name": "a", "rate": 0.0525, "mixed": 10, "ptr": &ratePtr, "tmpl": "hi"},
			{"name": "b", "rate": -0.05, "mixed": "txt", "ptr": (*float64)(nil)},
			{"name": "c", "rate": 0.125, "mixed": "x"},
		}

		// Column format with any on mixed column, dereferenced pointer, type format, custom template.
		events := collectEvents(t, "", data,
			WithColumnFormat("mixed", func(v any) string { return fmt.Sprintf("any:%v", v) }),
			WithColumnFormat("ptr", func(v float64) string { return fmt.Sprintf("p=%.2f", v) }),
			WithColumnTypeFormat(func(v string) string { return "str:" + v }),
			WithColumnTemplate("tmpl", "T:{{.tmpl}}"),
		)
		r1 := mustTableRow(t, events[1]).Cells
		r2 := mustTableRow(t, events[2]).Cells
		assert.Equal(t, "any:10", strings.TrimSpace(terst.StripSGR(r1[0])))
		assert.Equal(t, "str:a", strings.TrimSpace(terst.StripSGR(r1[1])))
		assert.Equal(t, "p=0.25", strings.TrimSpace(terst.StripSGR(r1[2])))
		assert.Equal(t, "T:hi", strings.TrimSpace(terst.StripSGR(r1[4])))
		assert.Equal(t, "any:txt", strings.TrimSpace(terst.StripSGR(r2[0])))
		assert.Equal(t, "", strings.TrimSpace(terst.StripSGR(r2[2])))
		assert.Equal(t, "T:", strings.TrimSpace(terst.StripSGR(r2[4])))

		// Percent formatting and positive/negative coloring.
		events = collectEvents(t, "", data, WithIncludeColumns("rate"), WithFloat64AsPercentPositiveColored())
		assert.Contains(t, mustTableRow(t, events[1]).Cells[0], string(roles.Success)+"5.25%"+color.FgDefault)
		assert.Contains(t, mustTableRow(t, events[2]).Cells[0], string(roles.Failure)+"-5%"+color.FgDefault)
		assert.Contains(t, mustTableRow(t, events[3]).Cells[0], string(roles.Success)+"12%"+color.FgDefault)

		events = collectEvents(t, "", data, WithIncludeColumns("rate"), WithFloat64AsPercent())
		assert.Equal(t, "5.25%", strings.TrimSpace(terst.StripSGR(mustTableRow(t, events[1]).Cells[0])))
		assert.Equal(t, "-5%", strings.TrimSpace(terst.StripSGR(mustTableRow(t, events[2]).Cells[0])))
		assert.Equal(t, "12%", strings.TrimSpace(terst.StripSGR(mustTableRow(t, events[3]).Cells[0])))
	})

	t.Run("green_red_and_red_green_scales_with_mixed_numeric_and_missing", func(t *testing.T) {
		lv := scaleSGR(t)
		data := []map[string]any{
			{"n": 0},
			{"n": 100.0},
			{},
			{"n": 50},
		}
		events := collectEvents(t, "", data, WithColumnGreenRedScale("n"))
		assertNoGreenRedScaleColor(t, lv, mustTableRow(t, events[1]).Cells[0])
		assertScaledCellContains(t, mustTableRow(t, events[2]).Cells[0], lv[4], "100.00")
		assertNoGreenRedScaleColor(t, lv, mustTableRow(t, events[3]).Cells[0])
		assert.Equal(t, "", strings.TrimSpace(terst.StripSGR(mustTableRow(t, events[3]).Cells[0])))
		assertScaledCellContains(t, mustTableRow(t, events[4]).Cells[0], lv[2], "50")

		events = collectEvents(t, "", data, WithColumnRedGreenScale("n"))
		assertScaledCellContains(t, mustTableRow(t, events[2]).Cells[0], lv[0], "100.00")
		assertScaledCellContains(t, mustTableRow(t, events[4]).Cells[0], lv[2], "50")
	})
}

func TestFactsMap(t *testing.T) {
	ttyWidth(t, 120)

	t.Run("typed_map_and_pointer_and_any", func(t *testing.T) {
		m := map[string]any{"Name": "Alice", "Count": 7, "Rate": 0.25, "NilVal": nil}
		for _, tc := range []struct {
			name string
			run  func(*bytes.Buffer) error
		}{
			{"map", func(b *bytes.Buffer) error { return Facts(b, m) }},
			{"ptr", func(b *bytes.Buffer) error { return Facts(b, &m) }},
			{"any", func(b *bytes.Buffer) error { return Facts[any](b, m) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var buf bytes.Buffer
				assert.NoError(t, tc.run(&buf))
				out := buf.String()
				assert.NotContains(t, out, "<no value>")
				assert.NotContains(t, out, "<nil>")
				got := factLines(out)
				assert.Equal(t, 2, len(got))
				assert.Contains(t, got[0], "COUNT")
				assert.Contains(t, got[0], "NAME")
				assert.Contains(t, got[0], "NILVAL")
				assert.Contains(t, got[0], "RATE")
				assert.Contains(t, got[1], "Alice")
				assert.Contains(t, got[1], "0.25")
			})
		}
	})

	t.Run("empty_map_writes_nothing", func(t *testing.T) {
		var buf bytes.Buffer
		assert.NoError(t, Facts(&buf, map[string]any{}))
		assert.Equal(t, "", buf.String())
	})

	t.Run("options_column_template_and_sort_rejected", func(t *testing.T) {
		m := map[string]any{"a": "hi", "b": nil, "c": 0.5}
		var buf bytes.Buffer
		err := Facts(&buf, m,
			WithIncludeColumns("a", "b", "c"),
			WithColumnTemplate("a", `A:{{.a}}`),
			WithColumnTemplate("b", `{{.b}}`),
			WithFloat64AsPercent(),
		)
		assert.NoError(t, err)
		out := buf.String()
		assert.Contains(t, out, "A:hi")
		assert.Contains(t, out, "50%")
		assert.NotContains(t, out, "<no value>")
		assert.NotContains(t, out, "<nil>")

		err = Facts(&bytes.Buffer{}, m, WithSortBy("a"))
		assert.ErrorIs(t, err, errs.ErrInvalidOption)
	})
}

func trimLines(in []string) []string {
	out := make([]string, len(in))
	for i, line := range in {
		out[i] = strings.TrimSpace(line)
	}
	return out
}
