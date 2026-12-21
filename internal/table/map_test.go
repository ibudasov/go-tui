// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package table

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nfx/go-tui/internal/ansi"
	"github.com/nfx/go-tui/internal/assert"
	"github.com/nfx/go-tui/internal/color"
	"github.com/nfx/go-tui/internal/errs"
	"github.com/nfx/go-tui/internal/option"
	"github.com/nfx/go-tui/internal/term"
	"github.com/nfx/go-tui/terst"
	"github.com/nfx/go-tui/theme"
)

type mapStringerValue struct{ label string }

func (v mapStringerValue) String() string { return "val:" + v.label }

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

func collectMapCells[T any](t *testing.T, rowTmpl string, data []T, o ...option.Opt) [][]string {
	t.Helper()
	o = append(o, option.OpT(func(tbl *table) error {
		tbl.batchSize = len(data) + 1
		return nil
	}))
	rows := make([]any, len(data))
	for i, v := range data {
		rows[i] = v
	}
	tbl, err := newTableWithRows(reflect.TypeFor[T](), rows, true, io.Discard, rowTmpl, o...)
	assert.NoError(t, err)
	for _, v := range data {
		assert.NoError(t, tbl.add(v))
	}
	return tableCells(tbl)
}

func trimLines(in []string) []string {
	out := make([]string, len(in))
	for i, line := range in {
		out[i] = strings.TrimSpace(line)
	}
	return out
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

			got := lines(out)
			assert.Equal(t, 5, len(got))
			barIdx := strings.Index(got[0], "BAR")
			fooIdx := strings.Index(got[0], "FOO")
			zapIdx := strings.Index(got[0], "ZAP")
			assert.True(t, barIdx >= 0 && fooIdx > barIdx && zapIdx > fooIdx)
			assert.Equal(t, fooIdx, strings.Index(got[1], "bar"))
			assert.Equal(t, barIdx, strings.Index(got[2], "1"))
			assert.Equal(t, fooIdx, strings.Index(got[3], "baz"))
			assert.True(t, strings.Index(got[3], "3") > zapIdx)
			assert.Equal(t, barIdx, strings.Index(got[4], "baz"))
			assert.True(t, strings.Index(got[4], "4") > zapIdx)

			themedTable(t, theme.New(), "FORCE_COLOR=3")
			var colored bytes.Buffer
			assert.NoError(t, run.fn(&colored))
			assert.NotContains(t, colored.String(), "m\x1b[0m")
		})
	}
}

func TestTableMapTypesAndExplicitTemplates(t *testing.T) {
	t.Run("typed_maps", func(t *testing.T) {
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, []map[string]string{{"b": "two", "a": "one"}}))
		assert.Equal(t, []string{"A    B    ", "one  two  "}, lines(buf.String()))

		intCells := collectMapCells(t, "", []map[string]int{{"n": 42}, {"m": 7, "n": 1}})
		assert.Equal(t, []string{"M", "N"}, headerTexts(intCells[0]))
		assert.Equal(t, "", strings.TrimSpace(intCells[1][0]))
		assert.Equal(t, "42", strings.TrimSpace(intCells[1][1]))
		assert.Equal(t, "7", strings.TrimSpace(intCells[2][0]))

		floatCells := collectMapCells(t, "", []map[string]float64{{"rate": 1.234}})
		assert.Equal(t, "1.23", strings.TrimSpace(floatCells[1][0]))

		boolCells := collectMapCells(t, "", []map[string]bool{{"ok": true}, {"ok": false}})
		assert.Equal(t, "yes", strings.TrimSpace(boolCells[1][0]))
		assert.Equal(t, "no", strings.TrimSpace(boolCells[2][0]))

		when := time.Date(2026, 2, 3, 4, 5, 0, 0, time.UTC)
		timeCells := collectMapCells(t, "", []map[string]time.Time{{"at": when}})
		assert.Contains(t, timeCells[1][0], "2026-02-03")

		buf.Reset()
		assert.NoError(t, TableAuto(&buf, []namedMapRow{{"k": "v"}, {"k": "w", "n": 5}}))
		assert.Contains(t, buf.String(), "w")

		r1, r2 := map[string]any{"a": "one"}, map[string]any{"b": 2}
		ptrCells := collectMapCells(t, "", []*map[string]any{&r1, nil, &r2})
		assert.Equal(t, "one", strings.TrimSpace(ptrCells[1][0]))
		assert.Equal(t, "", strings.TrimSpace(ptrCells[2][0]))
		assert.Equal(t, "2", strings.TrimSpace(ptrCells[3][1]))

		// Typed int map preserves integer zero value in explicit template formatting.
		buf.Reset()
		assert.NoError(t, Table(&buf, `{{printf "%03d" .count}}`, []map[string]int{{"count": 4}, {"other": 1}}))
		assert.Equal(t, []string{"COUNT", "004", "000"}, trimLines(lines(buf.String())))
	})

	t.Run("defined_string_key_type", func(t *testing.T) {
		data := []map[mapKey]any{
			{mapKey("alpha"): "x", mapKey("beta"): 10},
			{mapKey("alpha"): "y"},
			{},
		}
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, data, WithSortBy("alpha desc")))
		got := trimLines(lines(buf.String()))
		assert.Equal(t, 4, len(got))
		assert.Contains(t, got[1], "y")
		assert.Contains(t, got[2], "x")

		// Explicit templates support both field and index lookups on defined string-key maps.
		for _, tmpl := range []string{
			"{{.alpha}}\t{{.beta}}",
			`{{index . "alpha"}}` + "\t" + `{{index . "beta"}}`,
			`{{eq .alpha "x"}}` + "\t" + `{{printf "%s" .alpha}}`,
		} {
			buf.Reset()
			assert.NoError(t, Table(&buf, tmpl, data))
			assert.NotContains(t, buf.String(), "<no value>")
			assert.Contains(t, buf.String(), "x")
		}

		// Concrete-valued map with defined string key preserves zero value in printf.
		buf.Reset()
		typed := []map[mapKey]int{{mapKey("count"): 4}, {mapKey("other"): 1}}
		assert.NoError(t, Table(&buf, `{{printf "%03d" .count}}`+"\t"+`{{printf "%03d" (index . "count")}}`, typed))
		assert.Contains(t, buf.String(), "004")
		assert.Contains(t, buf.String(), "000")
	})

	t.Run("empty_nil_stringer_and_sanitization", func(t *testing.T) {
		for _, empty := range [][]map[string]any{{}, {{}, {}}} {
			var buf bytes.Buffer
			assert.NoError(t, TableAuto(&buf, empty))
			assert.Equal(t, "", buf.String())
		}
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, "{{.foo}}\t{{.bar}}", []map[string]any{}))
		assert.Equal(t, "FOO  BAR  \n", buf.String())

		n := 7
		data := []map[string]any{
			nil,
			{"val": mapStringerValue{"v"}, "ptr": &pointerStringerStruct{"p"}, "num": &n, "ctl": "\x1b[2J"},
			{"ptr": (*pointerStringerStruct)(nil), "num": (*int)(nil), "nil": nil},
		}
		buf.Reset()
		assert.NoError(t, TableAuto(&buf, data))
		out := buf.String()
		assert.NotContains(t, out, "<no value>")
		assert.NotContains(t, out, "<nil>")
		assert.NotContains(t, out, "\x1b[2J")
		assert.Contains(t, out, "stringer:p")
		assert.Contains(t, out, "val:v")

		cells := collectMapCells(t, "", data[1:],
			WithColumnFormat("ptr", func(s *pointerStringerStruct) string { return s.Value }),
			WithColumnFormat("num", func(v int) string { return strconv.Itoa(v * 2) }),
		)
		assert.Equal(t, "", strings.TrimSpace(cells[1][0])) // ctl stripped completely
		assert.Equal(t, "14", strings.TrimSpace(cells[1][2]))
		assert.Equal(t, "p", strings.TrimSpace(cells[1][3]))
		assert.Equal(t, "", strings.TrimSpace(cells[2][2]))
		assert.Equal(t, "", strings.TrimSpace(cells[2][3]))
	})

	t.Run("nested_paths_multi_index_and_boolean_actions", func(t *testing.T) {
		type owner struct{ Name string }
		when := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
		rows := []map[string]any{
			{
				"k":     "1",
				"a":     map[string]any{"b": "ok"},
				"x.y":   map[string]any{"c.d": "dot"},
				"Owner": owner{"Zoe"},
				"at":    when,
			},
			{"k": "2", "a": nil, "Owner": (*owner)(nil)},
			{"k": "3", "a": "leaf", "Owner": &owner{"Ada"}},
		}

		var buf bytes.Buffer
		tmpl := strings.Join([]string{
			`{{.k}}`,
			`{{.Owner.Name}}`,
			`{{.at.Year}}`,
			`{{index . "a" "b"}}`,
			`{{index . "x.y" "c.d"}}`,
			`{{if .a.b}}Y{{else}}N{{end}}`,
			`{{eq .a.b "ok"}}`,
			`{{eq (index . "a" "b") "ok"}}`,
		}, "\t")
		assert.NoError(t, Table(&buf, tmpl, rows, WithSortBy("Owner.Name")))
		out := buf.String()
		assert.NotContains(t, out, "<no value>")
		assert.NotContains(t, out, "<nil>")
		assert.Contains(t, out, "X.Y.C.D")
		assert.Contains(t, out, "2026")
		assert.Contains(t, out, "dot")
		assert.Contains(t, out, "true")
		assert.Contains(t, out, "false")
		assert.True(t, strings.Index(out, "2") < strings.Index(out, "Ada"))
		assert.True(t, strings.Index(out, "Ada") < strings.Index(out, "Zoe"))

		for _, colTmpl := range []string{
			`{{with .a.b}}{{.}}{{else}}N{{end}}`,
			`{{or .missing1 .missing2}}`,
			`{{and .k .missing}}`,
			`{{or .missing1 .missing2 | printf "%v"}}`,
			`{{.missing | printf "%s"}}`,
			`{{index . "a" "b" | printf "%s"}}`,
		} {
			buf.Reset()
			assert.NoError(t, TableAuto(&buf, rows, WithIncludeColumns("k"), WithColumnTemplate("k", colTmpl)))
			assert.NotContains(t, buf.String(), "<no value>")
			assert.NotContains(t, buf.String(), "<nil>")
		}
	})
}

func TestTableMapOptionsAndSorting(t *testing.T) {
	t.Run("sort_multi_mixed_precision_and_collisions", func(t *testing.T) {
		t1 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		mixed := []map[string]any{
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
		assert.NoError(t, Table(&buf, "{{.id}}", mixed, WithSortBy("v")))
		assert.Equal(
			t,
			[]string{"ID", "missing", "nil", "bfalse", "btrue", "n3", "n10", "t1", "t2", "str2"},
			trimLines(lines(buf.String())),
		)

		const (
			bigA int64  = (1 << 53) + 1
			bigB int64  = (1 << 53) + 2
			bigU uint64 = (1 << 53) + 3
		)
		nums := []map[string]any{
			{"id": "pos_inf", "v": math.Inf(1)},
			{"id": "u3", "v": bigU},
			{"id": "neg", "v": int64(-5)},
			{"id": "i2", "v": bigB},
			{"id": "nan", "v": math.NaN()},
			{"id": "neg_inf", "v": math.Inf(-1)},
			{"id": "f_huge", "v": float64(1 << 60)},
			{"id": "i1", "v": bigA},
			{"id": "f_exact", "v": float64(1 << 53)},
		}
		buf.Reset()
		assert.NoError(t, Table(&buf, "{{.id}}", nums, WithSortBy("v")))
		assert.Equal(
			t,
			[]string{"ID", "nan", "neg_inf", "neg", "f_exact", "i1", "i2", "u3", "f_huge", "pos_inf"},
			trimLines(lines(buf.String())),
		)

		// Dotted literal key vs nested map key collision.
		colliding := []map[string]any{{"a": map[string]any{"b": "hello"}}, {"a.b": 2}}
		buf.Reset()
		assert.NoError(t, TableAuto(&buf, colliding, WithSortBy("a.b")))
		assert.True(t, strings.Index(buf.String(), "2") < strings.Index(buf.String(), "hello"))

		// Struct field path sort when all map entries hold nil pointers to that struct.
		type nested struct{ Score int }
		nilStructs := []map[string]*nested{{"n": nil}, {}}
		buf.Reset()
		assert.NoError(t, TableAuto(&buf, nilStructs, WithSortBy("n.Score desc")))
	})

	t.Run("formatters_scales_and_layout", func(t *testing.T) {
		themedTable(t, theme.New(), "FORCE_COLOR=3")
		roles := term.Default.BindTheme(t.Context(), term.Default.CurrentTheme(), &bytes.Buffer{}, nil).Roles
		ratePtr := 0.25
		data := []map[string]any{
			{"name": "a", "rate": 0.0525, "mixed": 10, "ptr": &ratePtr, "tmpl": "hi"},
			{"name": "b", "rate": -0.05, "mixed": "txt", "ptr": (*float64)(nil)},
		}
		cells := collectMapCells(t, "", data,
			WithColumnFormat("mixed", func(v any) string { return fmt.Sprintf("any:%v", v) }),
			WithColumnFormat("ptr", func(v float64) string { return fmt.Sprintf("p=%.2f", v) }),
			WithColumnTypeFormat(func(v string) string { return "str:" + v }),
			WithColumnTemplate("tmpl", "T:{{.tmpl}}"),
		)
		assert.Equal(t, "any:10", strings.TrimSpace(terst.StripSGR(cells[1][0])))
		assert.Equal(t, "str:a", strings.TrimSpace(terst.StripSGR(cells[1][1])))
		assert.Equal(t, "p=0.25", strings.TrimSpace(terst.StripSGR(cells[1][2])))
		assert.Equal(t, "T:hi", strings.TrimSpace(terst.StripSGR(cells[1][4])))
		assert.Equal(t, "", strings.TrimSpace(terst.StripSGR(cells[2][2])))
		assert.Equal(t, "T:", strings.TrimSpace(terst.StripSGR(cells[2][4])))

		pct := collectMapCells(t, "", data, WithIncludeColumns("rate"), WithFloat64AsPercentPositiveColored())
		assert.Contains(t, pct[1][0], string(roles.Success)+"5.25%"+color.FgDefault)
		assert.Contains(t, pct[2][0], string(roles.Failure)+"-5%"+color.FgDefault)

		lv := scaleSGR(t)
		scaledData := []map[string]any{{"n": 0}, {"n": 100.0}, {}, {"n": uint(50)}}
		scaled := collectMapCells(t, "", scaledData, WithColumnGreenRedScale("n"))
		assertScaledCellContains(t, scaled[2][0], lv[4], "100.00")
		assertNoGreenRedScaleColor(t, lv, scaled[3][0])
		assertScaledCellContains(t, scaled[4][0], lv[2], "50")

		rev := collectMapCells(t, "", scaledData, WithColumnRedGreenScale("n"))
		assertScaledCellContains(t, rev[2][0], lv[0], "100.00")

		th := theme.New()
		th.Table.Header = `[{{ .Name }}:{{ .Kind }}]`
		th.Table.Cell = `<{{ .Value }}>`
		themedTable(t, th)
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, []map[string]any{
			{"a": "one\ntwo", "b": 1},
			{"a": "three"},
		}, WithMultilineCells(), WithMaxWidth(24)))
		assert.Contains(t, buf.String(), "[a:string]")
		assert.Contains(t, buf.String(), "<two>")
		assert.NotContains(t, buf.String(), "<>")
		for line := range strings.SplitSeq(strings.TrimRight(buf.String(), "\n"), "\n") {
			assert.True(t, ansi.Text(line).Width() <= 24)
		}
	})
}

func TestTableMapIterFactsAndErrors(t *testing.T) {
	t.Run("iter_modes_and_reused_map", func(t *testing.T) {
		rows := make([]map[string]any, 13)
		for i := range rows {
			rows[i] = map[string]any{"id": i}
		}
		rows[11]["late"] = "appeared"
		var buf bytes.Buffer
		assert.NoError(t, TableIter(&buf, "", iterate(rows)))
		assert.Contains(t, buf.String(), "LATE")
		assert.Contains(t, buf.String(), "app…")

		// Reused map mutated across yields is shallow-cloned when buffering.
		reusedIter := func(yield func(map[string]any, error) bool) {
			m := map[string]any{}
			for i := range 3 {
				m["id"] = i
				m["name"] = fmt.Sprintf("row-%d", i)
				if !yield(m, nil) {
					return
				}
			}
		}
		buf.Reset()
		assert.NoError(t, TableIter(&buf, "", reusedIter))
		assert.Contains(t, buf.String(), "row-0")
		assert.Contains(t, buf.String(), "row-2")

		// Pointer-to-map and nil rows are cloned safely by TableIter.
		p1 := map[string]any{"id": 1}
		var nilMap map[string]any
		buf.Reset()
		assert.NoError(t, TableIter(&buf, "", iterate([]*map[string]any{&p1, nil, &nilMap})))
		assert.Contains(t, buf.String(), "1")
		assert.Error(t, TableIter(&bytes.Buffer{}, "", iterate(rows[:2]), WithIncludeColumns("missing")))

		// Explicit template without sorting streams every 10 rows.
		buf.Reset()
		flushed := false
		assert.NoError(t, TableIter(&buf, "{{.name}}", func(yield func(map[string]any, error) bool) {
			for i := range 12 {
				if i == 10 && buf.Len() > 0 {
					flushed = true
				}
				if !yield(map[string]any{"name": fmt.Sprintf("r%02d", i)}, nil) {
					return
				}
			}
		}))
		assert.True(t, flushed)

		// Explicit template with WithSortBy sorts by non-template key.
		buf.Reset()
		assert.NoError(t, TableIter(&buf, "{{.name}}", iterate([]map[string]any{
			{"name": "b", "rank": 2},
			{"name": "a", "rank": 1},
		}), WithSortBy("rank")))
		assert.Equal(t, []string{"NAME", "a", "b"}, trimLines(lines(buf.String())))

		fetchErr := errors.New("boom")
		buf.Reset()
		err := TableIter(&buf, "", func(yield func(map[string]any, error) bool) {
			if yield(map[string]any{"a": 1}, nil) {
				yield(nil, fetchErr)
			}
		})
		assert.ErrorIs(t, err, fetchErr)
		assert.Equal(t, "", buf.String())
	})

	t.Run("facts", func(t *testing.T) {
		ttyWidth(t, 120)
		m := map[string]any{"Name": "Alice", "Rate": 0.5, "Nil": nil}
		for _, fn := range []func(*bytes.Buffer) error{
			func(b *bytes.Buffer) error {
				return Facts(b, m, WithFloat64AsPercent(), WithColumnTemplate("Name", "N:{{.Name}}"))
			},
			func(b *bytes.Buffer) error { return Facts(b, &m) },
			func(b *bytes.Buffer) error { return Facts[any](b, m) },
		} {
			var buf bytes.Buffer
			assert.NoError(t, fn(&buf))
			assert.NotContains(t, buf.String(), "<no value>")
			assert.NotContains(t, buf.String(), "<nil>")
			assert.Contains(t, buf.String(), "Alice")
		}
		var empty bytes.Buffer
		assert.NoError(t, Facts(&empty, map[string]any{}))
		assert.Equal(t, "", empty.String())
		assert.ErrorIs(t, Facts(&bytes.Buffer{}, m, WithSortBy("Name")), errs.ErrInvalidOption)
	})

	t.Run("validation_errors", func(t *testing.T) {
		assert.Error(t, Table[any](&bytes.Buffer{}, "{{.}}", []any{map[string]any{"a": 1}}))
		assert.Error(t, TableAuto(&bytes.Buffer{}, []map[int]string{{1: "a"}}))
		assert.Error(t, Facts(&bytes.Buffer{}, map[int]string{1: "a"}))

		for _, opt := range []option.Opt{option.WithHideAnswer(), WithMaxWidth(0), WithSortBy(), WithIncludeColumns("")} {
			consumed := false
			err := TableIter(&bytes.Buffer{}, "", func(yield func(map[string]any, error) bool) {
				consumed = true
				yield(map[string]any{"a": 1}, nil)
			}, opt)
			assert.Error(t, err)
			assert.True(t, !consumed)
		}

		data := issue267Rows()
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithIncludeColumns("missing")))
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithIncludeColumns("foo"), WithSkipColumns("foo")))
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithColumnTemplate("missing", "{{.}}")))
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithColumnFormat("zap", func(v string) string { return v })))
		assert.Error(t, TableAuto(&bytes.Buffer{}, data, WithColumnGreenRedScale("foo")))
		assert.Error(t, TableAuto(&bytes.Buffer{}, []map[string]any{{"x": []int{1}}}, WithSortBy("x")))
	})
}
