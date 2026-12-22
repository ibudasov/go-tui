package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"github.com/nfx/go-tui"
)

type word string

func (w word) Title() string { return string(w) }

func main() {
	err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	words, err := loadWords()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	return process(ctx, "Indexing", words)
}

func process(ctx context.Context, label string, words []word) error {
	for _, err := range tui.NewSliceProgressBar(ctx, label, words, tui.WithProgressItemLabel()) {
		if err != nil {
			return err
		}
		time.Sleep(time.Duration(2+rand.IntN(19)) * time.Millisecond)
	}
	return nil
}

func loadWords() ([]word, error) {
	data, err := os.ReadFile("/usr/share/dict/words")
	if err != nil {
		return nil, fmt.Errorf("read /usr/share/dict/words: %w", err)
	}

	entries := strings.Fields(string(data))
	if len(entries) < 1000 {
		return nil, fmt.Errorf("/usr/share/dict/words contains %d words; need 1000", len(entries))
	}
	rand.Shuffle(len(entries), func(i, j int) {
		entries[i], entries[j] = entries[j], entries[i]
	})

	words := make([]word, 1000)
	for i, entry := range entries[:len(words)] {
		words[i] = word(entry)
	}
	return words, nil
}
