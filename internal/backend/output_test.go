// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package backend

import (
	"context"
	"testing"

	"github.com/nfx/go-tui/theme"
)

type displayAdapter struct {
	text  string
	style theme.Theme
}

func (a *displayAdapter) Theme() theme.Theme { return a.style }

func (a *displayAdapter) Writer(context.Context) func(string) {
	return func(text string) { a.text = text }
}
func (*displayAdapter) Dropdown(context.Context, Dropdown) (int, error) { return 0, nil }
func (*displayAdapter) Reader(context.Context, Input, func(context.Context, Answer) bool) error {
	return nil
}

func (*displayAdapter) Multichoice(context.Context, Multichoice) ([]int, error) {
	return nil, nil
}
func (*displayAdapter) Table(context.Context, Table) error { return nil }

func TestBindingInheritsAndReplacesAdapter(t *testing.T) {
	first := &displayAdapter{style: theme.New()}
	first.style.Symbols.Spinner = []string{"a"}
	ctx, err := WithBackend(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	first.style.Symbols.Spinner[0] = "b"
	if FromContext(ctx).Theme.Source.Symbols.Spinner[0] != "a" {
		t.Fatal("frames were not copied")
	}
	inherited, err := WithBackend(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if FromContext(inherited).Backend != first {
		t.Fatal("adapter not inherited")
	}
	second := &displayAdapter{}
	replaced, err := WithBackend(inherited, second)
	if err != nil {
		t.Fatal(err)
	}
	if FromContext(replaced).Backend != second || FromContext(ctx).Backend != first {
		t.Fatal("adapter not replaced")
	}
	FromContext(replaced).Backend.Writer(replaced)("status")
	if second.text != "status" {
		t.Fatalf("text = %q", second.text)
	}
}

func TestWithBackendRejectsInvalidTheme(t *testing.T) {
	adapter := &displayAdapter{style: theme.New()}
	adapter.style.Symbols.Spinner = []string{"invalid"}
	ctx, err := WithBackend(t.Context(), adapter)
	if err == nil || ctx != nil {
		t.Fatalf("context = %v, error = %v", ctx, err)
	}
}
