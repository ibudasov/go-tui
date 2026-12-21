package main

import (
	"os"

	"github.com/nfx/go-tui"
)

func main() {
	rows := []map[string]any{
		{"foo": "bar"},
		{"bar": 1},
		{"foo": "baz", "zap": 3},
		{"bar": "baz", "zap": 4},
	}

	// Columns are discovered across all map keys in sorted order,
	// with missing keys rendered as empty cells.
	err := tui.TableAuto(os.Stdout, rows)
	if err != nil {
		panic(err)
	}
}
