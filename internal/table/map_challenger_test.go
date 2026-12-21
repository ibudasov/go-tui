// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package table

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/nfx/go-tui/internal/assert"
)

func TestTableMapChallengerSortDottedKeyCollision(t *testing.T) {
	t.Run("nested_string_and_literal_int", func(t *testing.T) {
		rows := []map[string]any{
			{"a": map[string]any{"b": "hello"}},
			{"a.b": 2},
		}
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, rows, WithSortBy("a.b")))
		got := lines(buf.String())
		assert.Equal(t, 3, len(got))
		// Number (2) sorts before string ("hello").
		assert.True(t, strings.Index(buf.String(), "2") < strings.Index(buf.String(), "hello"))
	})

	t.Run("nested_int_and_literal_string", func(t *testing.T) {
		rows := []map[string]any{
			{"a.b": "world"},
			{"a": map[string]any{"b": 1}},
		}
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, rows, WithSortBy("a.b")))
		assert.True(t, strings.Index(buf.String(), "1") < strings.Index(buf.String(), "world"))
	})
}

func TestTableMapChallengerIterReusedMap(t *testing.T) {
	iter := func(yield func(map[string]any, error) bool) {
		reused := map[string]any{}
		for i := range 3 {
			reused["id"] = i
			reused["name"] = fmt.Sprintf("row-%d", i)
			if !yield(reused, nil) {
				return
			}
		}
	}

	t.Run("auto_template", func(t *testing.T) {
		var buf bytes.Buffer
		assert.NoError(t, TableIter(&buf, "", iter))
		out := buf.String()
		assert.Contains(t, out, "row-0")
		assert.Contains(t, out, "row-1")
		assert.Contains(t, out, "row-2")
	})

	t.Run("explicit_template_sorted", func(t *testing.T) {
		var buf bytes.Buffer
		assert.NoError(t, TableIter(&buf, "{{.id}}\t{{.name}}", iter, WithSortBy("id")))
		out := buf.String()
		assert.Contains(t, out, "row-0")
		assert.Contains(t, out, "row-1")
		assert.Contains(t, out, "row-2")
	})
}

func TestTableMapChallengerOrAndMissingKeys(t *testing.T) {
	rows := []map[string]any{{"k": "1"}}

	for _, tc := range []struct {
		name string
		tmpl string
	}{
		{"or_both_missing", `{{or .missing1 .missing2}}`},
		{"and_missing", `{{and .k .missing}}`},
		{"or_pipe_printf", `{{or .missing1 .missing2 | printf "%v"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			assert.NoError(t, TableAuto(&buf, rows, WithColumnTemplate("k", tc.tmpl)))
			out := buf.String()
			assert.NotContains(t, out, "<no value>")
			assert.NotContains(t, out, "<nil>")
		})
	}
}

func TestTableMapChallengerConditionalNestedPath(t *testing.T) {
	rows := []map[string]any{
		{"k": "1", "a": map[string]any{"b": "ok"}},
		{"k": "2", "a": nil},
		{"k": "3"},
		{"k": "4", "a": "not-a-map"},
	}

	t.Run("explicit_if_nested", func(t *testing.T) {
		var buf bytes.Buffer
		assert.NoError(t, Table(&buf, `{{.k}}`+"\t"+`{{if .a.b}}Y{{else}}N{{end}}`, rows))
		got := trimLines(lines(buf.String()))
		assert.Equal(t, []string{"K  A.B", "1  Y", "2  N", "3  N", "4  N"}, got)
	})

	t.Run("column_template_with_nested", func(t *testing.T) {
		var buf bytes.Buffer
		assert.NoError(t, TableAuto(&buf, rows,
			WithIncludeColumns("k"),
			WithColumnTemplate("k", `{{with .a.b}}{{.}}{{else}}N{{end}}`),
		))
		out := buf.String()
		assert.Contains(t, out, "ok")
		assert.Contains(t, out, "N")
	})
}
