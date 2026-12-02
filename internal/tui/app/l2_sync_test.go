package app

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// recorder is a goroutine-safe output sink.
type recorder struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.Write(p)
}

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.String()
}

// runRaw starts the real program with a scripted terminal: what the
// program writes is recorded byte for byte, and in is what the terminal
// "types" back (replies to queries, keys).
func runRaw(t *testing.T) (*recorder, io.Writer) {
	t.Helper()
	link := daemonlink.NewFake()
	link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "sync", WorkspacePath: "/w", Status: "ACTIVE"}}
	snap, _ := link.Attach(context.Background(), "ses-1", daemonlink.RoleApprover)
	pr, pw := io.Pipe()
	rec := &recorder{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("program did not stop")
		}
		_ = pw.Close()
	})
	go func() {
		defer close(done)
		_, _ = Run(ctx, Options{
			Link: link, Caps: link.Caps, Role: daemonlink.RoleApprover, Snapshot: snap,
			Term: term.Caps{Glyphs: term.Unicode}, Theme: theme.Default(), Motion: anim.MotionReduced,
			Header:      transcript.Header{Version: "0.1.0"},
			HistoryPath: filepath.Join(t.TempDir(), "h.jsonl"), Workspace: "/w", Version: "0.1.0",
		}, tea.WithInput(pr), tea.WithOutput(rec), tea.WithWindowSize(80, 24),
			tea.WithColorProfile(colorprofile.ANSI256), tea.WithoutSignals(),
			tea.WithEnvironment([]string{"TERM=xterm-256color"}))
	}()
	return rec, pw
}

func waitOutput(t *testing.T, rec *recorder, want string) bool {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(rec.String(), want) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// TERM-13: bubbletea queries DEC 2026 at start and, when the terminal
// answers "supported, reset", wraps every paint in begin/end
// synchronized-update; otherwise it paints normally.
func TestL2SynchronizedOutputDetection(t *testing.T) {
	t.Run("supported", func(t *testing.T) {
		rec, in := runRaw(t)
		if !waitOutput(t, rec, "\x1b[?2026$p") {
			t.Fatalf("no DEC 2026 query in %q", rec.String())
		}
		_, _ = io.WriteString(in, "\x1b[?2026;2$y") // DECRPM: recognised, reset
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(in, "abc") // cause a repaint
		if !waitOutput(t, rec, "\x1b[?2026h") || !waitOutput(t, rec, "\x1b[?2026l") {
			t.Fatalf("paints are not wrapped in synchronized updates:\n%q", tail(rec.String(), 400))
		}
	})
	t.Run("unsupported", func(t *testing.T) {
		rec, in := runRaw(t)
		if !waitOutput(t, rec, "\x1b[?2026$p") {
			t.Fatal("no DEC 2026 query")
		}
		_, _ = io.WriteString(in, "\x1b[?2026;0$y") // not recognised
		time.Sleep(50 * time.Millisecond)
		before := len(rec.String())
		_, _ = io.WriteString(in, "Z") // one cell: a diff repaint writes it whole
		if !waitOutput(t, rec, "Z") || !strings.Contains(rec.String()[before:], "Z") {
			t.Fatal("no repaint")
		}
		time.Sleep(100 * time.Millisecond)
		if strings.Contains(rec.String(), "\x1b[?2026h") {
			t.Fatal("synchronized updates used although the terminal does not support them")
		}
	})
}

// The view asks for focus reporting (CSI ?1004h) and restores it on exit.
func TestL2FocusReportingEnabled(t *testing.T) {
	rec, _ := runRaw(t)
	if !waitOutput(t, rec, "\x1b[?1004h") {
		t.Fatalf("focus reporting not enabled: %q", tail(rec.String(), 300))
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
