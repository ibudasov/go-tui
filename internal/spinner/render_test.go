// Copyright 2026 Serge Smertin
// SPDX-License-Identifier: MIT

package spinner

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"text/template"
	"time"

	"github.com/nfx/go-tui/internal/option"
	"github.com/nfx/go-tui/internal/term"

	"github.com/nfx/go-tui/internal/assert"
	"github.com/nfx/go-tui/terst"
)

func TestThemedSpinnerStates(t *testing.T) {
	s, frames, tick, restored := themedSpinners(t, terst.ASCIITheme(), 40)
	build, err := s.Add(t.Context(), WithPrefixf("build"), WithKeep())
	assert.NoError(t, err)
	lint, err := s.Add(t.Context(), WithPrefixf("lint"))
	assert.NoError(t, err)
	docs, err := s.Add(t.Context())
	assert.NoError(t, err)
	build.Update("compiling")
	lint.Update("checking")
	docs.Update("writing")
	tick()
	assert.Equal(
		t,
		clipped("\r- build: compiling (0s)\n\r\r\\ lint: checking (0s)\n\r\r| writing (0s)\n\r"),
		frames.Next(),
	)

	// kept after Close is stopped, not a success; failed stays; the rest goes
	assert.NoError(t, build.Close())
	lint.Fail(errors.New("3 problems"))
	assert.NoError(t, docs.Close())
	tick()
	rows := clipped("\r- build: compiling (0s)\n\r\r! lint: 3 problems (0s)\n\r")
	assert.Equal(t, "\x1b[3A\r\x1b[K\x1b[1B\r\x1b[K\x1b[1B\r\x1b[K\x1b[2A\r"+rows, frames.Next())
	// ended spinners no longer animate
	tick()
	assert.Equal(t, "\x1b[2A\r\x1b[K\x1b[1B\r\x1b[K\x1b[1A\r"+rows, frames.Next())

	go s.Close()
	assert.Equal(t, "\x1b[2A\r\x1b[K\x1b[1B\r\x1b[K\x1b[1A\r", untilStopped(t, s, frames))
	assert.True(t, restored.Load())
}

func TestThemedSpinnerFramesAndGroupTheme(t *testing.T) {
	th := terst.ASCIITheme()
	th.Symbols.Spinner = []string{"a", "b"}
	s, frames, tick, _ := themedSpinners(t, th, 40)
	first, err := s.Add(t.Context())
	assert.NoError(t, err)
	first.Update("theme")

	// a theme installed later reaches neither the group nor its later spinners
	later := terst.ASCIITheme()
	later.Symbols.Spinner = []string{"x"}
	later.Spinner.Running = `changed`
	assert.NoError(t, term.Default.InstallTheme(later))
	added, err := s.Add(t.Context())
	assert.NoError(t, err)
	added.Update("later")
	tick()
	assert.Equal(t, clipped("\ra theme (0s)\n\r\rb later (0s)\n\r"), frames.Next())
}

func TestThemedSpinnerSlotsAndView(t *testing.T) {
	th := terst.ASCIITheme()
	th.Spinner.Running = `{{ .State }} {{ .Frame }} {{ .Prefix }}={{ .Message }}`
	th.Spinner.Failed = `{{ .State }} {{ .Frame }} {{ .Message }}`
	th.Symbols.Spinner = []string{"."}
	s, frames, tick, _ := themedSpinners(t, th, 40)
	sp, err := s.Add(t.Context(), WithPrefixf("p"))
	assert.NoError(t, err)
	sp.Update("line\none\ttab\x1b[2K")
	tick()
	assert.Equal(t, clipped("\rrunning . p=line one tab\n\r"), frames.Next())
	sp.Fail(errors.New("bad"))
	tick()
	// the failed row shows the frame it stopped at
	assert.Equal(t, "\x1b[1A\r\x1b[K"+clipped("\rfailed . bad\n\r"), frames.Next())
}

func TestThemedSpinnerClipsBeforeLastColumn(t *testing.T) {
	s, frames, tick, _ := themedSpinners(t, terst.ASCIITheme(), 10)
	sp, err := s.Add(t.Context())
	assert.NoError(t, err)
	sp.Update("a long message")
	tick()
	assert.Equal(t, clipped("\r- a long…\n\r"), frames.Next())
}

// A terminal that does not join emoji draws a ZWJ family wider than the two
// columns it is measured at, and a clipped row then overflows. The overflow
// must not wrap, or each redraw leaves the top row of the last frame behind.
func TestThemedSpinnerWideClusterLeavesNoStaleRows(t *testing.T) {
	th := terst.ASCIITheme()
	th.Symbols.Spinner = []string{"."}
	s, frames, tick, _ := themedSpinners(t, th, 20, WithNoElapsed())
	frames.Resize(20, 10)
	build, err := s.Add(t.Context(), WithPrefixf("build"))
	assert.NoError(t, err)
	web, err := s.Add(t.Context(), WithPrefixf("web"))
	assert.NoError(t, err)
	build.Update("building")
	web.Update("\U0001F468\u200d\U0001F469\u200d\U0001F467 restarting the service")
	for range 3 {
		tick()
		frames.Next()
	}
	assert.Equal(t, ". build: building\n. web: \U0001F468\u200d\U0001F469\u200d\U0001F467 restar…", frames.Visible())
}

func TestThemedSpinnerRoles(t *testing.T) {
	terst.WithEnv(t, "FORCE_COLOR=3")
	th := terst.ASCIITheme()
	th.Light = true
	th.Symbols.Spinner = []string{"*"}
	s, frames, tick, _ := themedSpinners(t, th, 40)
	run, err := s.Add(t.Context())
	assert.NoError(t, err)
	run.Update("run")
	kept, err := s.Add(t.Context(), WithKeep())
	assert.NoError(t, err)
	assert.NoError(t, kept.Close())
	failed, err := s.Add(t.Context())
	assert.NoError(t, err)
	failed.Fail(errors.New("no"))
	tick()
	out := frames.Next()
	roles := term.Default.BindTheme(t.Context(), term.Default.CurrentTheme(), s.out, nil).Roles
	assert.True(t, len(roles.Accent) > 0 && len(roles.Muted) > 0 && len(roles.Failure) > 0)
	assert.Contains(t, out, string(roles.Accent)+"*")
	assert.Contains(t, out, string(roles.Muted)+"-")
	assert.Contains(t, out, string(roles.Failure)+"!")
	// Close is not success
	assert.True(t, !strings.Contains(out, string(roles.Success)))
}

func TestThemedSpinnerRenderErrorEndsGroup(t *testing.T) {
	th := terst.ASCIITheme()
	th.Funcs = template.FuncMap{"boom": func() (string, error) { return "", errors.New("boom") }}
	th.Spinner.Running = `{{ if eq .Message "bad" }}{{ boom }}{{ end }}{{ .Message }}`
	s, frames, tick, restored := themedSpinners(t, th, 40)
	sp, err := s.Add(t.Context())
	assert.NoError(t, err)
	sp.Update("ok")
	tick()
	assert.Equal(t, clipped("\rok\n\r"), frames.Next())

	sp.Update("bad")
	tick()
	// no partial frame: only the drawn row is cleared
	assert.Equal(t, "\x1b[1A\r\x1b[K", untilStopped(t, s, frames))
	assert.True(t, restored.Load())
	_, err = s.Add(t.Context())
	assert.Contains(t, err.Error(), "theme.Spinner.Running")
	assert.Contains(t, err.Error(), "boom")
	err = sp.Close()
	assert.Contains(t, err.Error(), "boom")
	sp.Update("ignored") // does not block
}

func TestThemedSpinnerWriteErrorEndsGroup(t *testing.T) {
	gone := errors.New("terminal gone")
	var released atomic.Bool
	s, frames, tick, _ := themedSpinners(t, terst.ASCIITheme(), 40, option.OpT(func(s *Spinners) error {
		s.makeTermIO = func(in io.Reader, _ io.Writer) (*term.IO, error) {
			return &term.IO{
				In:     in,
				Out:    terst.FailingWriter{Err: gone},
				Width:  40,
				Height: 10,
				Restore: func() error {
					released.Store(true)
					return nil
				},
			}, nil
		}
		return nil
	}))
	_, err := s.Add(t.Context())
	assert.NoError(t, err)
	tick()
	assert.Equal(t, "", untilStopped(t, s, frames))
	assert.True(t, released.Load())
	_, err = s.Add(t.Context())
	assert.ErrorIs(t, err, gone)
}

// cutWriter is a terminal that receives the first n bytes of the first write
// before it fails, and every later write whole.
type cutWriter struct {
	io.Writer
	n   int
	cut bool
}

func (w *cutWriter) Write(p []byte) (int, error) {
	if w.cut {
		return w.Writer.Write(p)
	}
	w.cut = true
	n, _ := w.Writer.Write(p[:min(w.n, len(p))]) //nolint:errcheck // the write fails either way
	return n, io.ErrShortWrite
}

// A frame that fails after turning autowrap off turns it back on, as the
// group ends and draws no frame that would.
func TestThemedSpinnerWriteErrorRestoresAutowrap(t *testing.T) {
	frames := terst.NewOutput(t)
	s, _, tick, _ := themedSpinners(t, terst.ASCIITheme(), 40, option.OpT(func(s *Spinners) error {
		s.makeTermIO = func(in io.Reader, _ io.Writer) (*term.IO, error) {
			cut := &cutWriter{Writer: frames, n: len(term.AutowrapOff)}
			return &term.IO{In: in, Out: cut, Width: 40, Height: 10, Restore: func() error { return nil }}, nil
		}
		return nil
	}))
	_, err := s.Add(t.Context())
	assert.NoError(t, err)
	tick()
	assert.Equal(t, term.AutowrapOff+term.AutowrapOn+"\x1b[1A\r\x1b[K", untilStopped(t, s, frames))
	_, err = s.Add(t.Context())
	assert.ErrorIs(t, err, io.ErrShortWrite)
}

func TestThemedSpinnerInterval(t *testing.T) {
	realTicks := option.OpT(func(s *Spinners) error {
		s.ticks = s.ticker.C
		return nil
	})
	th := terst.ASCIITheme()
	th.Spinner.Interval = time.Millisecond
	s, frames, _, _ := themedSpinners(t, th, 40, realTicks)
	_, err := s.Add(t.Context())
	assert.NoError(t, err)
	frames.Next() // a frame at the theme interval
	go s.Close()
	untilStopped(t, s, frames)

	th.Spinner.Interval = time.Hour
	s, frames, _, _ = themedSpinners(t, th, 40, realTicks)
	_, err = s.Add(t.Context())
	assert.NoError(t, err)
	time.Sleep(300 * time.Millisecond) // three legacy intervals
	assert.Equal(t, "", frames.Unread())
}

func TestThemedSpinnerLogsWithoutTerminal(t *testing.T) {
	th := terst.ASCIITheme()
	th.Funcs = template.FuncMap{"boom": func() (string, error) { return "", errors.New("boom") }}
	th.Spinner.Running = `{{ boom }}`
	th.Spinner.Failed = `{{ boom }}`
	terst.UseTheme(t, th)
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	terst.Quiet(t)
	s, err := NewSpinners(t.Context())
	assert.NoError(t, err)
	sp, err := s.Add(t.Context(), WithPrefixf("job"))
	assert.NoError(t, err)
	sp.Update("working")
	sp.Fail(errors.New("lost"))
	assert.NoError(t, sp.Close())
	s.Close()
	assert.Equal(t, ""+
		"level=INFO msg=\"spinner started\" spinner=0 prefix=job status=started\n"+
		"level=INFO msg=working spinner=0 prefix=job status=running\n"+
		"level=ERROR msg=lost spinner=0 prefix=job status=failed\n", logs.String())
}

func TestRemoteSpinnerDeduplicatesButAlwaysSendsFinal(t *testing.T) {
	var values []string
	s := newSpinners(t.Context())
	defer s.ticker.Stop()
	defer s.cancel(nil)
	s.remote = func(value string) { values = append(values, value) }
	assert.NoError(t, s.renderRemote(false))
	assert.NoError(t, s.renderRemote(false))
	assert.Equal(t, 1, len(values))
	assert.NoError(t, s.renderRemote(true))
	assert.Equal(t, 2, len(values))
}
