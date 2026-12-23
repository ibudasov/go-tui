// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package prompt

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/nfx/go-tui/internal/errs"
	"github.com/nfx/go-tui/internal/option"
	"github.com/nfx/go-tui/internal/tcommon"
	"github.com/nfx/go-tui/internal/term"
	"github.com/nfx/go-tui/theme"

	"github.com/nfx/go-tui/internal/assert"
	"github.com/nfx/go-tui/internal/render"
	"github.com/nfx/go-tui/terst"
)

// bindInput prepares a literal input as run does: the installed theme bound to tt.
func bindInput(t *testing.T, i *input, tt *term.IO) {
	t.Helper()
	if i.theme == nil {
		i.theme = term.Default.CurrentTheme()
	}
	assert.NoError(t, i.bind(t.Context(), tt))
}

// literalInputs render the bare label and answer on an Inline theme into
// plain writers, like the inputs before themes.
func literalInputs(t *testing.T) {
	t.Helper()
	terst.WithEnv(t)
	th := theme.New()
	th.Inline = true
	th.Input.Label = `{{ .Label }}`
	th.Input.Answer = `{{ .Value }}`
	terst.UseTheme(t, th)
}

func TestInputShowAnswerVisibility(t *testing.T) {
	literalInputs(t)
	i := newInput(t.Context(), "Name")
	i.typed = "value"
	var out bytes.Buffer
	i.out = &out
	bindInput(t, i, &term.IO{Out: &out})

	err := i.showAnswer()
	assert.NoError(t, err)
	assert.Contains(t, out.String(), "value")

	out.Reset()
	i.HideAnswer = true
	err = i.showAnswer()
	assert.NoError(t, err)
	assert.Equal(t, "", out.String())

	i.HideAnswer = false
	i.Password = true
	err = i.showAnswer()
	assert.NoError(t, err)
	assert.Equal(t, "", out.String())
}

func TestInputReadOptionError(t *testing.T) {
	_, err := Input(t.Context(), "Label", func(any) error { return io.EOF })
	if !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestInputReadRunError(t *testing.T) {
	terst.UseTerminalInput(t, nil)
	_, err := Input(t.Context(), "Label", option.OpT(func(i *input) error {
		i.makeTermIO = func(io.Reader, io.Writer) (*term.IO, error) {
			return nil, io.EOF
		}
		return nil
	}))
	if !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestInputOptWrongType(t *testing.T) {
	err := option.OpT(func(*input) error { return nil })("nope")
	if !errors.Is(err, errs.ErrWrongWidget) {
		t.Fatalf("expected errs.ErrWrongWidget, got %v", err)
	}
}

func TestInputRunAcceptsTypedText(t *testing.T) {
	i := newInput(t.Context(), "Label")
	i.in = terst.NewKeys(t, "remote", terst.KeyEnter)
	var out bytes.Buffer
	i.out = &out
	i.makeTermIO = tcommon.FixedTermIO(20, 2)
	got, err := i.run(i.ctx)
	assert.NoError(t, err)
	assert.Equal(t, "remote", got)
	assert.Equal(t, "remote", i.typed)
	assert.Equal(t, 6, i.cursor)
}

func TestInputRunWithNonEmptyIgnoresEmptyConfirmation(t *testing.T) {
	i := newInput(t.Context(), "Label")
	i.in = terst.NewKeys(t, terst.KeyEnter, "remote", terst.KeyEnter)
	assert.NoError(t, WithNonEmpty()(i))
	var out bytes.Buffer
	i.out = &out
	i.makeTermIO = tcommon.FixedTermIO(20, 2)
	got, err := i.run(i.ctx)
	assert.NoError(t, err)
	assert.Equal(t, "remote", got)
}

// regression: readEvents goroutine must not exit on pasteTextError
func TestInputRunPasteFollowedByEnter(t *testing.T) {
	i := newInput(t.Context(), "Label")
	i.in = terst.NewKeys(t, "hi", terst.KeyEnter)
	var out bytes.Buffer
	i.out = &out
	i.makeTermIO = tcommon.FixedTermIO(20, 2)
	got, err := i.run(i.ctx)
	assert.NoError(t, err)
	assert.Equal(t, "hi", got)
}

// regression: multiple paste chunks interleaved with single keys
func TestInputRunTypeAndPaste(t *testing.T) {
	i := newInput(t.Context(), "Label")
	i.in = terst.NewKeys(t, "h", "el", "lo", terst.KeyEnter)
	var out bytes.Buffer
	i.out = &out
	i.makeTermIO = tcommon.FixedTermIO(20, 2)
	got, err := i.run(i.ctx)
	assert.NoError(t, err)
	assert.Equal(t, "hello", got)
}

func TestInputClearError(t *testing.T) {
	i := &input{}
	tio := &term.IO{Out: terst.FailingWriter{Err: io.EOF}}
	err := i.clear(tio)
	assert.Error(t, err)
}

// regression: multi-byte runes must be typed as runes, not as their bytes
func TestInputTypesMultiByteFromPipe(t *testing.T) {
	r, w, err := os.Pipe()
	assert.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, r.Close()) })
	// left three times, backspace over "é", then a Cyrillic rune
	_, err = w.WriteString("héllo\x1b[D\x1b[D\x1b[D\x7fж\r")
	assert.NoError(t, err)
	assert.NoError(t, w.Close())
	terst.UseTerminalInput(t, &tcommon.FDByteReader{F: r})
	got, err := Input(t.Context(), "Label")
	assert.NoError(t, err)
	assert.Equal(t, "hжllo", got)
}

func TestInputReadsFromPipe(t *testing.T) {
	r, w, err := os.Pipe()
	assert.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, r.Close()) })
	_, err = w.WriteString("hi\r")
	assert.NoError(t, err)
	assert.NoError(t, w.Close())
	terst.UseTerminalInput(t, &tcommon.FDByteReader{F: r})
	got, err := Input(t.Context(), "Label")
	assert.NoError(t, err)
	assert.Equal(t, "hi", got)
}

func TestInputReadsMultipleLeftArrowsFromPipe(t *testing.T) {
	r, w, err := os.Pipe()
	assert.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, r.Close()) })
	_, err = w.Write([]byte{
		0x1b, 0x5b, 0x44,
		0x1b, 0x5b, 0x44,
		0x1b, 0x5b, 0x44,
		'q', 'q', 'q', '\r',
	})
	assert.NoError(t, err)
	assert.NoError(t, w.Close())
	terst.UseTerminalInput(t, &tcommon.FDByteReader{F: r})
	got, err := Input(
		t.Context(),
		"Label",
		option.WithDefault("apple"),
	)
	assert.NoError(t, err)
	assert.Equal(t, "apqqqple", got)
}

func TestInputIgnoresSpecialKeysFromPipe(t *testing.T) {
	r, w, err := os.Pipe()
	assert.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, r.Close()) })
	_, err = w.WriteString("a\x1b[3~b\x1b[Hc\x1bxd\x1b\x1bOPe\r")
	assert.NoError(t, err)
	assert.NoError(t, w.Close())
	terst.UseTerminalInput(t, &tcommon.FDByteReader{F: r})
	got, err := Input(t.Context(), "Label")
	assert.NoError(t, err)
	assert.Equal(t, "abcde", got)
}

func TestInputThenPasswordWithPasteDoesNotLoseBytes(t *testing.T) {
	r, w, err := os.Pipe()
	assert.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, r.Close()) })
	t.Cleanup(func() {
		if err := w.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Errorf("close pipe writer: %v", err)
		}
	})
	// step 1: feed login, run Input.
	_, err = w.WriteString("alice\r")
	assert.NoError(t, err)
	terst.UseTerminalInput(t, r)
	gotLogin, err := Input(t.Context(), "Login")
	assert.NoError(t, err)
	assert.Equal(t, "alice", gotLogin)
	// step 2: only after Input has returned, feed the password paste.
	// pre-fix, the Input's reader goroutine is still parked in [os.Stdin.Read]
	// here and grabs the first 16-byte chunk before the new goroutine spins up.
	wantPassword := "0123456789abcdefghijklmnopqrstuv"
	_, err = w.WriteString(wantPassword + "\r")
	assert.NoError(t, err)
	gotPassword, err := Password(t.Context(), "Password")
	assert.NoError(t, err)
	assert.Equal(t, wantPassword, gotPassword)
}

func TestInputRunContextDone(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	i := newInput(t.Context(), "Label")
	i.ctx = ctx
	i.makeTermIO = func(in io.Reader, out io.Writer) (*term.IO, error) {
		return &term.IO{
			In:      bytes.NewBuffer(nil),
			Out:     &bytes.Buffer{},
			Width:   20,
			Height:  2,
			Restore: func() error { return nil },
		}, nil
	}
	_, err := i.run(i.ctx)
	assert.Error(t, err)
}

// TestInputRunCancelledReadKeepsNextKey verifies cancellation preserves file input.
func TestInputRunCancelledReadKeepsNextKey(t *testing.T) {
	pr, pw, err := os.Pipe()
	assert.NoError(t, err)
	defer pr.Close() //nolint:errcheck // test cleanup
	defer pw.Close() //nolint:errcheck // test cleanup
	mk := tcommon.FixedTermIO(20, 2)
	ctx, cancel := context.WithCancel(context.Background())
	i := newInput(t.Context(), "first")
	i.ctx, i.in, i.out, i.makeTermIO = ctx, pr, &bytes.Buffer{}, mk
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
		time.Sleep(50 * time.Millisecond)
		_, _ = pw.Write([]byte{'x'})           //nolint:errcheck // test cleanup
		_, _ = pw.Write([]byte{term.KeyEnter}) //nolint:errcheck // test cleanup
	}()
	_, err = i.run(i.ctx)
	assert.Error(t, err)

	j := newInput(t.Context(), "second")
	j.in, j.out, j.makeTermIO = pr, &bytes.Buffer{}, mk
	got, err := j.run(j.ctx)
	assert.NoError(t, err)
	assert.Equal(t, "x", got)
}

// TestInputRunCancelledWrappedReadKeepsNextKey verifies handoff of a blocked read across fresh termIO instances.
func TestInputRunCancelledWrappedReadKeepsNextKey(t *testing.T) {
	pr, pw, err := os.Pipe()
	assert.NoError(t, err)
	defer pr.Close() //nolint:errcheck // test cleanup
	defer pw.Close() //nolint:errcheck // test cleanup
	in := tcommon.NewNotifyingReader(pr)
	mk := func(in io.Reader, out io.Writer) (*term.IO, error) {
		return &term.IO{
			In:      in,
			Out:     out,
			Input:   term.SharedInputState(in),
			Width:   20,
			Height:  2,
			Restore: func() error { return nil },
		}, nil
	}
	first := newInput(t.Context(), "first")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first.ctx, first.in, first.out, first.makeTermIO = ctx, in, &bytes.Buffer{}, mk
	finished := make(chan error, 1)
	go func() {
		_, err := first.run(first.ctx)
		finished <- err
	}()
	terst.Recv(t, in.Started)
	cancel()
	err = terst.Recv(t, finished)
	assert.ErrorIs(t, err, context.Canceled)
	// Write before starting another prompt: the result must survive without a consumer.
	_, err = pw.Write([]byte{'x', term.KeyEnter})
	assert.NoError(t, err)
	second := newInput(t.Context(), "second")
	second.ctx, cancel = context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	second.in, second.out, second.makeTermIO = in, &bytes.Buffer{}, mk
	got, err := second.run(second.ctx)
	assert.NoError(t, err)
	assert.Equal(t, "x", got)
}

// TestInputRunBufferedWrappedReader ensures buffered input does not wait on its fd.
func TestInputRunBufferedWrappedReader(t *testing.T) {
	pr, pw, err := os.Pipe()
	assert.NoError(t, err)
	defer pr.Close() //nolint:errcheck // test cleanup
	defer pw.Close() //nolint:errcheck // test cleanup
	in := &tcommon.MockDescriptor{Reader: bytes.NewBufferString("x\r"), FD: pr.Fd()}
	prompt := newInput(t.Context(), "buffered")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	prompt.ctx, prompt.in, prompt.out = ctx, in, &bytes.Buffer{}
	prompt.makeTermIO = tcommon.FixedTermIO(20, 2)
	got, err := prompt.run(prompt.ctx)
	assert.NoError(t, err)
	assert.Equal(t, "x", got)
}

func pasteEvent(text string) term.KeyEvent {
	return term.KeyEvent{Err: &term.PasteTextError{Buf: []byte(text)}, Paste: []byte(text)}
}

// regression: keys returned by one read keep their meaning
func TestInputHandleBufferedKeys(t *testing.T) {
	i := &input{typed: "x", cursor: 1}
	done, err := i.handleKeyEvent(t.Context(), pasteEvent("ab\x7f\x1b[Dc\rd"), true)
	assert.NoError(t, err)
	assert.True(t, done)
	assert.Equal(t, "xca", i.typed)
}

func runInputOn(t *testing.T, in io.Reader, opts ...option.Opt) (string, error) {
	t.Helper()
	i := newInput(t.Context(), "Label")
	i.in, i.out = in, &bytes.Buffer{}
	i.makeTermIO = tcommon.FixedTermIO(20, 2)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	i.ctx = ctx
	return i.read(t.Context(), opts...)
}

// regression: a, b, Backspace and Enter typed together must submit "a"
func TestInputRunBufferedKeystrokes(t *testing.T) {
	got, err := runInputOn(t, terst.NewKeys(t, "ab\x7f\r"))
	assert.NoError(t, err)
	assert.Equal(t, "a", got)
}

func TestInputRunBufferedKeysInTheMiddle(t *testing.T) {
	in := terst.NewKeys(t, "\x1b[Da\x1b[Cé\x1b[D\x1b[D", "é\r")
	got, err := runInputOn(t, in, option.WithDefault("\u65e5\u672c"))
	assert.NoError(t, err)
	assert.Equal(t, "\u65e5aé\u672cé", got)
}

// regression: keys after a confirming Enter stay for the next prompt
func TestInputRunKeepsKeysAfterEnter(t *testing.T) {
	in := terst.NewKeys(t, "a\rbc\r")
	got, err := runInputOn(t, in)
	assert.NoError(t, err)
	assert.Equal(t, "a", got)
	got, err = runInputOn(t, in)
	assert.NoError(t, err)
	assert.Equal(t, "bc", got)
}

func TestInputShowAnswerRendersControlsSafely(t *testing.T) {
	var out bytes.Buffer
	literalInputs(t)
	i := &input{Label: "L", typed: "a\rb"}
	i.out = &out
	bindInput(t, i, &term.IO{Out: &out})
	assert.NoError(t, i.showAnswer())
	assert.Equal(t, "a␍b\n", out.String())
}

func TestSetTextWithCursor(t *testing.T) {
	i := &input{typed: "abc", cursor: 3}
	cursor := 1
	i.setText("abcd", &cursor)
	assert.Equal(t, 1, i.cursor)
	cursor = 10
	i.setText("ab", &cursor)
	assert.Equal(t, 2, i.cursor)
	// without a cursor, it is derived from the change in text length
	i.setText("abx", nil)
	assert.Equal(t, 3, i.cursor)
}

// blockingReader reports the start of each read and returns chunks on demand.
type blockingReader struct {
	started chan struct{}
	chunks  chan []byte
}

func (r *blockingReader) Read(p []byte) (int, error) {
	r.started <- struct{}{}
	chunk, ok := <-r.chunks
	if !ok {
		return 0, io.EOF
	}
	return copy(p, chunk), nil
}

// regression: a resize must not authorize a read beyond the confirming Enter
func TestInputRunResizeDoesNotReadAhead(t *testing.T) {
	in := &blockingReader{started: make(chan struct{}, 4), chunks: make(chan []byte)}
	resized := make(chan struct{})
	i := newInput(t.Context(), "Label")
	i.in, i.out = in, &bytes.Buffer{}
	i.makeTermIO = func(in io.Reader, out io.Writer) (*term.IO, error) {
		return &term.IO{
			In:       in,
			Out:      out,
			Width:    20,
			Height:   2,
			OnResize: resized,
			Restore:  func() error { return nil },
		}, nil
	}
	secondRead := make(chan bool, 1)
	// confirmation waits for a read started after Enter
	i.rules = append(i.rules, func(context.Context, string) error {
		select {
		case <-in.started:
			secondRead <- true
		case <-time.After(200 * time.Millisecond):
			secondRead <- false
		}
		return nil
	})
	finished := make(chan error, 1)
	go func() {
		_, err := i.run(i.ctx)
		finished <- err
	}()
	terst.Recv(t, in.started)
	resized <- struct{}{}
	in.chunks <- []byte{term.KeyEnter}
	assert.True(t, !<-secondRead)
	close(in.chunks)
	err := terst.Recv(t, finished)
	assert.NoError(t, err)
}

func TestInputRejectionClearsOnEditAndKeepsText(t *testing.T) {
	_, out, err := runValidated(
		t,
		false,
		"ab\rc",
		WithValidation(func(context.Context, string) error { return errors.New("nope") }),
	)
	assert.ErrorIs(t, err, io.EOF)
	// the stale row is erased by the next frame
	assert.Contains(t, out, "\n\r\x1b[K\x1b[1A\x1b[")
	assert.Contains(t, out, "abc")
}

func TestInputNeedsTwoRowsForFeedback(t *testing.T) {
	i := newInput(t.Context(), "Label")
	i.in = terst.NewKeys(t, "a", terst.KeyEnter)
	i.out = &bytes.Buffer{}
	i.makeTermIO = tcommon.FixedTermIO(20, 1)
	assert.NoError(t, WithValidation(func(context.Context, string) error { return errors.New("no") })(i))
	_, err := i.run(i.ctx)
	assert.ErrorIs(t, err, errs.ErrNoSpace)
}

func TestNewInputUsesDefaultIO(t *testing.T) {
	terst.UseTerminalInput(t, nil)
	in, out := term.DefaultStreams(t.Context())

	i := newInput(t.Context(), "label")
	assert.Equal(t, in, i.in)
	assert.Equal(t, out, i.out)
}

func TestInputHidesAnswerByFamilyPolicy(t *testing.T) {
	th := terst.ASCIITheme()
	th.Number.HideAnswer = true
	c, err := render.Compile(th)
	assert.NoError(t, err)

	i := &input{theme: c}
	assert.True(t, !i.hidesAnswer())
	i.numeric = true
	assert.True(t, i.hidesAnswer())

	th = terst.ASCIITheme()
	th.Input.HideAnswer = true
	c, err = render.Compile(th)
	assert.NoError(t, err)
	i = &input{theme: c}
	assert.True(t, i.hidesAnswer())
	i.numeric = true
	assert.True(t, !i.hidesAnswer())
	i.HideAnswer = true
	assert.True(t, i.hidesAnswer())
}
