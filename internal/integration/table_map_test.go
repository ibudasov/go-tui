// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package integration

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	tui "github.com/nfx/go-tui"
	"github.com/nfx/go-tui/internal/assert"
	"github.com/nfx/go-tui/terst"
	"github.com/nfx/go-tui/theme"
)

func TestPublicTableAutoAndTableWithMaps(t *testing.T) {
	terst.WithEnv(t, "FORCE_COLOR=3")
	th := theme.New()
	th.Light = true
	terst.UseTheme(t, th)

	rows := []map[string]any{
		{"foo": "bar"},
		{"bar": 1},
		{"foo": "baz", "zap": 3},
		{"bar": "baz", "zap": 4},
	}

	var buf bytes.Buffer
	assert.NoError(t, tui.TableAuto(&buf, rows, tui.WithColumnGreenRedScale("zap")))
	out := buf.String()

	plain := terst.StripSGR(out)
	assert.NotContains(t, plain, "<no value>")
	assert.NotContains(t, plain, "<nil>")
	lines := strings.Split(strings.TrimSuffix(plain, "\n"), "\n")
	assert.Equal(t, 5, len(lines))

	barIdx := strings.Index(lines[0], "BAR")
	fooIdx := strings.Index(lines[0], "FOO")
	zapIdx := strings.Index(lines[0], "ZAP")
	assert.True(t, barIdx >= 0 && fooIdx > barIdx && zapIdx > fooIdx)
	// Missing-key cells in row 1 (BAR and ZAP) emit no SGR escapes.
	rawLines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	assert.Equal(t, strings.Repeat(" ", fooIdx), rawLines[1][:fooIdx])
	assert.Equal(t, 3, len(sgr.FindAllString(rawLines[1], -1)))
	afterBar := rawLines[1][strings.Index(rawLines[1], "\x1b[0m")+4:]
	assert.NotContains(t, afterBar, "\x1b")
	assert.Contains(t, lines[1], "bar")
	assert.Contains(t, lines[2], "1")
	assert.Contains(t, lines[3], "baz")
	assert.Contains(t, lines[3], "3")
	assert.Contains(t, lines[4], "baz")
	assert.Contains(t, lines[4], "4")

	// Explicit template with special key, missing nested owner, and sorting.
	terst.WithEnv(t)
	type owner struct{ Name string }
	specialRows := []map[string]any{
		{"user-id": 20, "Owner": owner{Name: "Zoe"}, "note": "a\nb"},
		{"user-id": 10, "note": "single"},
	}
	buf.Reset()
	err := tui.Table(&buf, `{{index . "user-id"}}`+"\t"+`{{.Owner.Name}}`+"\t"+`{{.note}}`, specialRows,
		tui.WithSortBy("user-id"),
		tui.WithMultilineCells(),
	)
	assert.NoError(t, err)
	plain = buf.String()
	assert.NotContains(t, plain, "<no value>")
	assert.Contains(t, plain, "USER-ID")
	assert.Contains(t, plain, "OWNER.NAME")
	assert.True(t, strings.Index(plain, "10") < strings.Index(plain, "20"))
}

func TestPublicTableOptionsAndErrorsWithMaps(t *testing.T) {
	terst.WithEnv(t)
	rows := []map[string]any{
		{"name": "alpha", "rate": 0.25, "score": 10, "extra": "drop"},
		{"name": "beta", "rate": -0.10, "score": 20},
	}

	var buf bytes.Buffer
	err := tui.TableAuto(&buf, rows,
		tui.WithIncludeColumns("name", "rate", "score"),
		tui.WithSkipColumns("extra"),
		tui.WithSortBy("score desc"),
		tui.WithFloat64AsPercentPositiveColored(),
		tui.WithColumnTypeFormat(func(v string) string { return strings.ToUpper(v) }),
		tui.WithColumnFormat("score", func(v int) string { return "#" + strconv.Itoa(v) }),
		tui.WithColumnTemplate("name", "N:{{.name}}"),
		tui.WithColumnRedGreenScale("score"),
		tui.WithMaxWidth(80),
	)
	assert.NoError(t, err)
	out := buf.String()
	assert.NotContains(t, out, "EXTRA")
	assert.Contains(t, out, "25%")
	assert.Contains(t, out, "-10%")
	assert.Contains(t, out, "#20")
	assert.Contains(t, out, "N:beta")
	assert.True(t, strings.Index(out, "N:beta") < strings.Index(out, "N:alpha"))

	// Interface element slices remain rejected by public Table/TableAuto/TableIter.
	assert.Error(t, tui.Table[any](&bytes.Buffer{}, "{{.}}", []any{map[string]any{"a": 1}}))
	assert.Error(t, tui.TableAuto[any](&bytes.Buffer{}, []any{map[string]any{"a": 1}}))
	assert.Error(t, tui.TableIter[any](&bytes.Buffer{}, "{{.}}", func(yield func(any, error) bool) {
		yield(map[string]any{"a": 1}, nil)
	}))
}

func TestPublicTableIterAndFactsWithMaps(t *testing.T) {
	terst.WithEnv(t)
	rows := make([]map[string]any, 12)
	for i := range rows {
		rows[i] = map[string]any{"id": i}
	}
	rows[11]["late"] = "ok"

	var buf bytes.Buffer
	err := tui.TableIter(&buf, "", func(yield func(map[string]any, error) bool) {
		for _, r := range rows {
			if !yield(r, nil) {
				return
			}
		}
	})
	assert.NoError(t, err)
	assert.Contains(t, buf.String(), "LATE")
	assert.Contains(t, buf.String(), "ok")

	// Pre-iteration invalid option fails before consuming the iterator.
	consumed := false
	err = tui.TableIter(&bytes.Buffer{}, "", func(yield func(map[string]any, error) bool) {
		consumed = true
		yield(map[string]any{"a": 1}, nil)
	}, tui.WithHideAnswer())
	assert.ErrorIs(t, err, tui.ErrBug)
	assert.True(t, !consumed)

	// Facts accepts both typed maps and Facts[any].
	term := newASCIITerminal(t)
	fact := map[string]any{"host": "db-1", "load": 0.42, "tag": nil}
	assert.NoError(t, tui.Facts[any](tui.Stderr(), fact, tui.WithMaxWidth(40)))
	term.AwaitOutput("HOST", "LOAD", "db-1", "0.42")
	assert.NotContains(t, term.String(), "<no value>")
	assert.NotContains(t, term.String(), "<nil>")

	// Facts rejects WithSortBy.
	err = tui.Facts(&bytes.Buffer{}, fact, tui.WithSortBy("host"))
	assert.ErrorIs(t, err, tui.ErrInvalidOption)

	// Explicit TableIter with SortBy sorts by a key not rendered in rowTmpl.
	buf.Reset()
	err = tui.TableIter(&buf, "{{.name}}", func(yield func(map[string]any, error) bool) {
		for _, item := range []map[string]any{
			{"name": "two", "order": 2},
			{"name": "one", "order": 1},
		} {
			if !yield(item, nil) {
				return
			}
		}
	}, tui.WithSortBy("order"))
	assert.NoError(t, err)
	assert.True(t, strings.Index(buf.String(), "one") < strings.Index(buf.String(), "two"))
}
