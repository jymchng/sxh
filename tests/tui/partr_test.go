package tui

import (
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// TERM-21: Ctrl+Z hands the terminal back (raw mode, alternate screen and
// paste mode released) and waits for SIGCONT; on SIGCONT the TUI takes
// the terminal again and repaints in full. The harness runs sxh as a
// session leader, whose process group the kernel treats as orphaned, so
// the SIGTSTP itself is discarded there; the wait for SIGCONT and the
// release and restore of the terminal are what this checks.
func TestCtrlZSuspendAndResume(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	submit(term, "e2e hello")
	term.WaitFlat("scripted fake provider.")
	waitIdle(term)

	term.Send(harness.Ctrl('z'))
	m := term.WaitModes("terminal released on ctrl+z", func(m harness.Modes) bool { return !m.AltScreen && m.Cooked && !m.BracketedPaste })
	t.Logf("suspended: %s", m)
	term.Checkpoint("suspended")

	term.Signal(syscall.SIGCONT)
	term.WaitModes("terminal taken back on SIGCONT", func(m harness.Modes) bool { return m.AltScreen && !m.Cooked && m.BracketedPaste })
	s := term.WaitFor(func(s harness.Screen) bool {
		return s.Contains(promptGlyph) && s.ContainsFlat("scripted fake provider.")
	}, 10*time.Second)
	term.Checkpoint("resumed")
	if !s.Contains(hintShortcuts) {
		t.Fatalf("not repainted in full after SIGCONT:\n%s", s.Framed())
	}
	// Still interactive.
	submit(term, "e2e again")
	waitIdle(term)
	if code := f.exit(term); code != 0 {
		t.Fatalf("exit code %d", code)
	}
}

// TERM-14: the title the terminal had is saved before sxh sets its own
// and restored after exit (XTWINOPS 22 before the first title, 23 after
// the renderer's last write).
func TestTitleStackSavedAndRestored(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	term.WaitFor(func(s harness.Screen) bool { return s.Contains(promptGlyph) })
	if code := f.exit(term); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	out := string(term.Output())
	push, title, pop := strings.Index(out, "\x1b[22;0t"), strings.Index(out, "\x1b]2;sxh"), strings.LastIndex(out, "\x1b[23;0t")
	if push < 0 || title < 0 || pop < 0 || !(push < title && title < pop) {
		t.Fatalf("push %d, first title %d, pop %d", push, title, pop)
	}
	if clear := strings.LastIndex(out, "\x1b]2;\x07"); clear > pop {
		t.Fatalf("the title is cleared after the pop (%d > %d)", clear, pop)
	}
}

// A11Y-03: the user setting sxhTui.screenReader turns on the linear
// screen-reader output in a real terminal ("[Screen Reader Mode: on via
// settings]", Claude Code 2.1.351's words); in a terminal each turn is framed by OSC 133 marks and a
// finished turn rings the bell.
func TestScreenReaderUserSettingAndTurnMarks(t *testing.T) {
	f := newFixture(t, harness.DaemonOptions{Rules: []harness.Rule{harness.Ask("Bash")},
		UserSettings: map[string]any{"sxhTui": map[string]any{"motion": "off", "screenReader": true}}})
	term := harness.Open(t, harness.Options{
		Command: harness.Command{
			Path: harness.TUIBinary(t), Args: tuiArgs(f.d),
			Env: tuiEnv(f.d, f.home), Dir: f.workspace,
		},
		Cols: classic.cols, Rows: classic.rows,
	})
	term.WaitFor("[Screen Reader Mode: on via settings]")
	term.WaitFor("type a prompt and Enter")
	if m := term.Modes(); m.AltScreen {
		t.Fatalf("screen-reader mode must not take the alternate screen: %s", m)
	}
	term.Type("e2e hello")
	term.Send(harness.KeyEnter)
	term.WaitFor("status: done")
	// The marks may come a moment after the status row is drawn (a
	// separate write): read the output until they are all there.
	var out string
	var c, d int
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		out = string(term.Output())
		c, d = strings.Index(out, "\x1b]133;C\a"), strings.Index(out, "\x1b]133;D;0\a")
		if (c >= 0 && d > c && strings.Contains(out[d:], "\x1b]133;A\a\x1b]133;B\a")) || time.Now().After(deadline) {
			break
		}
	}
	if c < 0 || d < c || !strings.Contains(out[d:], "\x1b]133;A\a\x1b]133;B\a") {
		t.Fatalf("OSC 133 marks: C at %d, D at %d", c, d)
	}
	if !strings.Contains(out[c:d], "\a") {
		t.Fatal("no bell on the finished turn")
	}
	term.Type("/exit")
	term.Send(harness.KeyEnter)
	if code := term.WaitExit(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
}
