package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// eachBackend runs fn once per backend, so the harness is proven on both
// in every run. The tmux half skips when tmux is missing (and fails when
// SXH_E2E_REQUIRE_TMUX=1); both skip in -short mode or without a PTY.
func eachBackend(t *testing.T, fn func(t *testing.T, backend string)) {
	t.Helper()
	for _, backend := range []string{BackendPTY, BackendTmux} {
		t.Run(backend, func(t *testing.T) {
			SystemProbe().SelectBackend(backend).Apply(t)
			t.Parallel()
			fn(t, backend)
		})
	}
}

func demo(t *testing.T, backend string, cols, rows int, env ...string) *Term {
	t.Helper()
	return Open(t, Options{
		Command: Command{Path: Binary(t, PkgDemo), Env: HermeticEnv(t.TempDir(), env...)},
		Cols:    cols, Rows: rows, Backend: backend,
	})
}

func sh(t *testing.T, backend, script string) *Term {
	t.Helper()
	return Open(t, Options{
		Command: Command{Path: "/bin/sh", Args: []string{"-c", script}, Env: HermeticEnv(t.TempDir(), "PS1=$ ")},
		Cols:    80, Rows: 24, Backend: backend,
	})
}

func TestDemoFlow(t *testing.T) {
	sizes := []struct{ cols, rows int }{{120, 40}, {80, 24}, {60, 20}, {40, 12}}
	eachBackend(t, func(t *testing.T, backend string) {
		for _, sz := range sizes {
			t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
				t.Parallel()
				term := demo(t, backend, sz.cols, sz.rows)
				term.WaitFor(fmt.Sprintf("size=%dx%d mode=default", sz.cols, sz.rows))
				m := term.WaitModes("full-screen modes on", func(m Modes) bool {
					return m.AltScreen && m.BracketedPaste && m.Mouse && !m.Cooked
				})
				if m.Restored() {
					t.Fatalf("modes while running look restored: %s", m)
				}
				term.Checkpoint("start")

				term.Send(KeyShiftTab)
				term.WaitFor("mode=acceptEdits")
				term.Send(KeyShiftTab)
				term.WaitFor("mode=plan")

				term.Type("hi there")
				term.WaitFor("❯ hi there")
				term.Send(KeyEnter)
				term.WaitFlat("assistant: Hello from the demo model, streaming word by word")
				term.WaitFor(regexp.MustCompile(`(?m)^> hi there$`))
				term.Checkpoint("answered")

				cols, rows := sz.cols-7, sz.rows-2
				term.Resize(cols, rows)
				s := term.WaitFor(fmt.Sprintf("size=%dx%d", cols, rows))
				if s.Cols != cols || s.Rows != rows || len(s.Lines) != rows {
					t.Fatalf("screen is %dx%d with %d lines after resize to %dx%d", s.Cols, s.Rows, len(s.Lines), cols, rows)
				}
				if !s.ContainsFlat("streaming word by word") {
					t.Fatalf("answer lost after resize:\n%s", s.Framed())
				}

				term.Send(KeyCtrlC)
				term.WaitFor("Press Ctrl+C again to exit")
				term.Send(KeyCtrlC)
				if code := term.WaitExit(); code != 0 {
					t.Fatalf("exit code %d, want 0", code)
				}
				term.WaitFor("demo-tui exited cleanly")
				m = term.WaitModes("terminal restored", Modes.Restored)
				t.Logf("after exit: %s", m)
				term.Checkpoint("exited")
				for _, name := range []string{"01-start.txt", "02-answered.txt", "03-exited.txt", "01-start.ansi"} {
					if st, err := os.Stat(filepath.Join(term.ArtifactDir(), name)); err != nil || st.Size() == 0 {
						t.Errorf("checkpoint artifact %s missing or empty (%v)", name, err)
					}
				}
			})
		}
	})
}

func TestKeysReachTheProgram(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := demo(t, backend, 100, 30)
		term.WaitFor("size=100x30")
		term.WaitModes("raw mode", func(m Modes) bool { return !m.Cooked && m.AltScreen })
		// Key and the name bubbletea reports for it.
		cases := []struct {
			key  Key
			want string
		}{
			{KeyTab, "tab"},
			{KeyShiftTab, "shift+tab"},
			{KeyEsc, "esc"},
			{KeyUp, "up"}, {KeyDown, "down"}, {KeyLeft, "left"}, {KeyRight, "right"},
			{KeyPgUp, "pgup"}, {KeyPgDn, "pgdown"},
			{KeyHome, "home"}, {KeyEnd, "end"},
			{KeyCtrlHome, "ctrl+home"}, {KeyCtrlEnd, "ctrl+end"},
			{KeyF1, "f1"},
			{KeyCtrlO, "ctrl+o"}, {KeyCtrlR, "ctrl+r"}, {KeyCtrlT, "ctrl+t"}, {KeyCtrlG, "ctrl+g"}, {KeyCtrlL, "ctrl+l"},
			{Alt('b'), "alt+b"}, {Alt('v'), "alt+v"},
			{KeyCtrlLeft, "ctrl+left"}, {KeyAltRight, "alt+right"}, {KeyShiftUp, "shift+up"},
			{KeyBackspace, "backspace"}, {KeyDelete, "delete"}, {KeySpace, "space"},
			{KeyShiftEnterCSIu, "shift+enter"},
			{KeyShiftEnterKitty, "shift+enter"},
			{KeyShiftEnterXterm, "shift+enter"},
			{KeyAltEnter, "alt+enter"},
			{KeyCtrlJ, "ctrl+j"},
		}
		for _, c := range cases {
			term.Send(c.key)
			// Wait for each key before sending the next, as scenarios
			// must after Esc (or Esc and the next key merge into Alt+key).
			term.WaitFor(regexp.MustCompile(`(?m)^key=`+regexp.QuoteMeta(c.want)+` `), 5*time.Second)
		}
		if backend == BackendPTY {
			// The pty backend answers the kitty query and encodes for the
			// negotiated mode, so mode-dependent Shift+Enter works too.
			if !term.Modes().KittyKeyboard {
				t.Fatalf("bubbletea should have pushed kitty keyboard flags: %s", term.Modes())
			}
			term.WaitFor("kitty=on")
			term.Send(KeyTab, KeyShiftEnter)
			term.WaitFor(regexp.MustCompile(`(?m)^key=shift\+enter `))
		}
		// Several keys in one call arrive in order.
		term.Send(KeyTab, KeyUp, KeyF1)
		term.WaitFor(regexp.MustCompile(`(?m)^key=f1 `))
		term.Type("a;")
		term.WaitFor(regexp.MustCompile(`❯ .*a;$`))
	})
}

func TestPasteIsBracketed(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := demo(t, backend, 80, 24)
		term.WaitFor("size=80x24")
		term.WaitModes("bracketed paste on", func(m Modes) bool { return m.BracketedPaste })
		term.Paste("first line\nsecond; line")
		s := term.WaitFor(regexp.MustCompile(`paste="first line(\\n|\\r)second; line"`))
		// A bracketed paste is one event: its newline must not submit.
		if s.Contains("> first line") || s.Contains("assistant:") {
			t.Fatalf("pasted newline was taken as Enter:\n%s", s.Framed())
		}
	})
}

func TestMouseSGR(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := demo(t, backend, 80, 24)
		term.WaitFor("size=80x24")
		term.WaitModes("mouse reporting on", func(m Modes) bool { return m.Mouse && m.MouseSGR })
		term.Send(MouseWheelUp(3, 4))
		term.WaitFor("mouse=wheelup@3,4")
		term.Send(MouseWheelDown(10, 2))
		term.WaitFor("mouse=wheeldown@10,2")
		term.Send(MousePress(7, 5))
		term.WaitFor("mouse=click-left@7,5")
		term.Send(MouseRelease(7, 5))
		term.WaitFor("mouse=release@7,5")
		term.Send(MouseClick(1, 1))
		term.WaitFor("mouse=release@1,1")
	})
}

func TestExitCodeTitleAndCursor(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := demo(t, backend, 80, 24)
		term.WaitFor("size=80x24")
		deadline := time.Now().Add(DefaultTimeout())
		for term.Title() != "demo-tui default" {
			if time.Now().After(deadline) {
				t.Fatalf("title = %q, want %q", term.Title(), "demo-tui default")
			}
			time.Sleep(20 * time.Millisecond)
		}
		// The tmux backend's raw output is copied by pipe-pane into a
		// file, which can trail the screen: wait for it as for the title.
		for out := term.Output(); !strings.Contains(string(out), "demo-tui size="); out = term.Output() {
			if time.Now().After(deadline) {
				t.Fatalf("raw output lacks the program's text (%d bytes)", len(out))
			}
			time.Sleep(20 * time.Millisecond)
		}
		term.Type("exit 3")
		s := term.WaitFor("❯ exit 3")
		if c := term.Cursor(); c.Y < 0 || c.Y >= s.Rows || c.X < 0 || c.X >= s.Cols {
			t.Fatalf("cursor %+v outside the %dx%d screen", c, s.Cols, s.Rows)
		}
		term.Send(KeyEnter)
		if code := term.WaitExit(); code != 3 {
			t.Fatalf("exit code %d, want 3", code)
		}
		term.WaitModes("terminal restored", Modes.Restored)
		if !term.Cursor().Visible {
			t.Fatal("cursor hidden after exit")
		}
		if code := term.Close(); code != 3 {
			t.Fatalf("Close() = %d, want the exit code 3", code)
		}
		if code := term.Close(); code != 3 {
			t.Fatalf("second Close() = %d, want 3 (idempotent)", code)
		}
	})
}

func TestWideCells(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := demo(t, backend, 80, 24)
		s := term.WaitFor("wide: 中文 ok|")
		row := s.Row("wide:")
		// CJK is two cells per rune in every emulator; the marker must sit
		// at the column the TUI's width function predicts.
		want := ansi.StringWidth("wide: 中文 ok")
		if content, width, ok := term.Cell(want, row); ok {
			if content != "|" || width != 1 {
				t.Fatalf("cell (%d,%d) = %q width %d, want the marker", want, row, content, width)
			}
			if content, width, _ := term.Cell(6, row); content != "中" || width != 2 {
				t.Fatalf("cell (6,%d) = %q width %d, want 中 width 2", row, content, width)
			}
		} else if backend == BackendPTY {
			t.Fatal("the pty backend must provide cell access")
		}
		// Emoji widths differ between emulators (tmux and vt disagree on
		// some sequences), so the portable check is that the row is intact
		// and the next row is not corrupted.
		if !regexp.MustCompile(`(?m)^emoji: .* done\|$`).MatchString(s.String()) || !s.Contains("\nkey=") {
			t.Fatalf("emoji row or the row after it is corrupted:\n%s", s.Framed())
		}
	})
}

func TestShellRoundTripAndResize(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := sh(t, backend, `echo ready; while read -r line; do case "$line" in size) stty size;; quit) exit 4;; *) echo "got:$line";; esac; done`)
		term.WaitFor("ready")
		if m := term.Modes(); !m.Cooked || m.AltScreen || !m.CursorVisible {
			t.Fatalf("a plain shell should leave the terminal untouched: %s", m)
		}
		term.Type("hello")
		term.Send(KeyEnter)
		term.WaitFor("got:hello")
		term.Type("size")
		term.Send(KeyEnter)
		term.WaitFor(regexp.MustCompile(`(?m)^24 80$`))
		term.Resize(100, 30)
		term.Type("size")
		term.Send(KeyEnter)
		term.WaitFor(regexp.MustCompile(`(?m)^30 100$`))
		term.Type("quit")
		term.Send(KeyEnter)
		if code := term.WaitExit(); code != 4 {
			t.Fatalf("exit code %d, want 4", code)
		}
	})
}

// TestDetectsInjectedTitleAndClear proves the harness can see what
// scenario 13 must prove absent: a program that prints untrusted bytes
// verbatim changes the title and clears the screen.
func TestDetectsInjectedTitleAndClear(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := sh(t, backend, `printf 'before-marker\n'; printf '\033]0;pwned\007\033[2J\033[Hafter-marker\n'; read -r x`)
		s := term.WaitFor("after-marker")
		if s.Contains("before-marker") {
			t.Fatalf("clear-screen not applied by the emulator:\n%s", s.Framed())
		}
		deadline := time.Now().Add(DefaultTimeout())
		for term.Title() != "pwned" {
			if time.Now().After(deadline) {
				t.Fatalf("title = %q, want the injected title to be visible to the harness", term.Title())
			}
			time.Sleep(20 * time.Millisecond)
		}
		// tmux's output log (pipe-pane into cat) may trail the screen.
		for !strings.Contains(string(term.Output()), "\x1b]0;pwned\x07") {
			if time.Now().After(deadline) {
				t.Fatalf("raw output log lacks the injected sequence: %q", term.Output())
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

func TestSignalAndWaitForAfterExit(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := sh(t, backend, `trap 'echo got-term; exit 7' TERM; echo ready; while :; do sleep 0.05; done`)
		term.WaitFor("ready")
		term.Signal(syscall.SIGTERM)
		if code := term.WaitExit(); code != 7 {
			t.Fatalf("exit code %d, want 7", code)
		}
		term.WaitFor("got-term")
		// Waiting for something that can no longer appear fails fast with
		// ErrExited instead of running into the timeout.
		start := time.Now()
		_, err := term.Terminal().WaitFor("never printed", 30*time.Second)
		if !errors.Is(err, ErrExited) {
			t.Fatalf("WaitFor after exit: err = %v, want ErrExited", err)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Fatalf("WaitFor after exit took %v", d)
		}
		if _, err := term.Terminal().WaitFor(42, time.Second); err == nil {
			t.Fatal("WaitFor must reject unsupported condition types")
		}
	})
}

func TestWaitForTimeoutReportsScreen(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		term := sh(t, backend, `echo ready; read -r x`)
		term.WaitFor("ready")
		s, err := term.Terminal().WaitFor("never printed", 200*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), `timeout after 200ms waiting for "never printed"`) {
			t.Fatalf("err = %v", err)
		}
		if !s.Contains("ready") {
			t.Fatalf("the screen returned with the timeout lacks the content:\n%s", s.Framed())
		}
		if got := term.WaitStable(50 * time.Millisecond); !got.Contains("ready") {
			t.Fatalf("WaitStable:\n%s", got.Framed())
		}
	})
}

func TestFailureArtifacts(t *testing.T) {
	root := t.TempDir()
	t.Setenv(EnvArtifacts, root)
	for _, backend := range []string{BackendPTY, BackendTmux} {
		t.Run(backend, func(t *testing.T) {
			SystemProbe().SelectBackend(backend).Apply(t)
			term := sh(t, backend, `printf '\033[31mred-marker\033[0m\n'; read -r x`)
			term.WaitFor("red-marker")
			// The raw output stream can lag the rendered screen (tmux
			// pipes it asynchronously); wait for it before dumping.
			deadline := time.Now().Add(DefaultTimeout())
			for !strings.Contains(string(term.term.Output()), "red-marker") && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if !strings.HasPrefix(term.ArtifactDir(), filepath.Join(root, backend)) {
				t.Fatalf("artifact dir %s is not under %s/%s", term.ArtifactDir(), root, backend)
			}
			term.dumpFailure()
			for name, want := range map[string]string{
				"FAILED.txt":    "red-marker",
				"FAILED.ansi":   "\x1b[31m",
				"FAILED.output": "\x1b[31mred-marker",
			} {
				b, err := os.ReadFile(filepath.Join(term.ArtifactDir(), name))
				if err != nil || !strings.Contains(string(b), want) {
					t.Errorf("%s: err=%v, content %q lacks %q", name, err, b, want)
				}
			}
		})
	}
}

func TestHardTimeoutKillsTheProgram(t *testing.T) {
	eachBackend(t, func(t *testing.T, backend string) {
		// A recorder stands in for the test, so the expected failure is
		// observed instead of failing this test.
		r := &cleanupRecorder{TB: t}
		term := start(r, SystemProbe().SelectBackend(backend).New(), Options{
			Command:     Command{Path: "/bin/sh", Args: []string{"-c", "echo ready; exec sleep 600"}, Env: HermeticEnv(t.TempDir())},
			HardTimeout: 300 * time.Millisecond,
		})
		defer r.run()
		term.WaitFor("ready")
		if _, err := term.Terminal().WaitExit(Scale(20 * time.Second)); err != nil {
			t.Fatalf("the program was not killed at the hard timeout: %v", err)
		}
		r.run()
		if !strings.Contains(r.errors, "hard timeout") {
			t.Fatalf("the hard timeout was not reported as a test failure: %q", r.errors)
		}
	})
}

// cleanupRecorder is a testing.TB whose cleanups run on demand and whose
// errors are recorded instead of failing the real test.
type cleanupRecorder struct {
	testing.TB
	cleanups []func()
	errors   string
}

func (r *cleanupRecorder) Helper()                   {}
func (r *cleanupRecorder) Cleanup(f func())          { r.cleanups = append(r.cleanups, f) }
func (r *cleanupRecorder) Errorf(f string, a ...any) { r.errors += fmt.Sprintf(f, a...) + "\n" }
func (r *cleanupRecorder) Failed() bool              { return false }
func (r *cleanupRecorder) run() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
	r.cleanups = nil
}
