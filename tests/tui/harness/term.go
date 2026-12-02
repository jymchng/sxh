package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Options configure Open.
type Options struct {
	Command
	// Cols and Rows default to 120x40.
	Cols, Rows int
	// Label distinguishes several terminals of one test in artifact
	// paths and log lines (for example "second").
	Label string
	// Backend forces a backend ("pty" or "tmux"); empty follows the
	// environment (SXH_E2E_TMUX).
	Backend string
	// HardTimeout kills the program when the scenario runs longer
	// (default 90s, scaled), so a hung TUI fails with artifacts instead
	// of stalling the run.
	HardTimeout time.Duration
}

// Term is a started Terminal bound to a test: its methods fail the test
// (with the framed screen) instead of returning errors, checkpoints and
// failure dumps go to the artifact directory, and the program is reaped
// when the test ends.
type Term struct {
	tb    testing.TB
	term  Terminal
	label string
	dir   string // artifact directory
	seq   int
	hung  atomic.Bool
	timer *time.Timer
}

// Open selects the backend, starts the program and registers cleanup.
// It skips the test when the backend is unavailable (or fails it when
// SXH_E2E_REQUIRE_TMUX=1 demands tmux).
func Open(tb testing.TB, o Options) *Term {
	tb.Helper()
	p := SystemProbe()
	sel := p.Select()
	if o.Backend != "" {
		sel = p.SelectBackend(o.Backend)
	}
	sel.Apply(tb)
	return start(tb, sel.New(), o)
}

func start(tb testing.TB, term Terminal, o Options) *Term {
	tb.Helper()
	if o.Cols == 0 || o.Rows == 0 {
		o.Cols, o.Rows = 120, 40
	}
	x := &Term{tb: tb, term: term, label: o.Label}
	x.dir = artifactDir(tb, term.Backend(), o.Label)
	if err := term.Start(o.Command, o.Cols, o.Rows); err != nil {
		tb.Fatalf("start %s on %s backend: %v", o.Path, term.Backend(), err)
	}
	hard := o.HardTimeout
	if hard == 0 {
		hard = 90 * time.Second
	}
	x.timer = time.AfterFunc(Scale(hard), func() {
		x.hung.Store(true)
		_ = term.Signal(syscall.SIGKILL)
	})
	tb.Cleanup(func() {
		x.timer.Stop()
		if x.hung.Load() {
			tb.Errorf("%sscenario exceeded its hard timeout; the program was killed", x.prefix())
		}
		if tb.Failed() {
			x.dumpFailure()
		}
		term.Close()
	})
	return x
}

func (x *Term) prefix() string {
	if x.label == "" {
		return ""
	}
	return "[" + x.label + "] "
}

// Terminal returns the underlying backend.
func (x *Term) Terminal() Terminal { return x.term }

// Backend returns "pty" or "tmux".
func (x *Term) Backend() string { return x.term.Backend() }

// ArtifactDir returns the directory checkpoints and failure dumps of
// this terminal are written to.
func (x *Term) ArtifactDir() string { return x.dir }

func (x *Term) fatalf(format string, args ...any) {
	x.tb.Helper()
	x.tb.Fatalf("%s%s\nscreen (%s backend):\n%s", x.prefix(), fmt.Sprintf(format, args...), x.term.Backend(), x.term.Screen().Framed())
}

// Send presses keys.
func (x *Term) Send(keys ...Key) {
	x.tb.Helper()
	if err := x.term.Send(keys...); err != nil {
		x.fatalf("%v", err)
	}
}

// Type types text as key presses.
func (x *Term) Type(text string) {
	x.tb.Helper()
	if err := x.term.Type(text); err != nil {
		x.fatalf("%v", err)
	}
}

// Paste pastes text (bracketed when the program enabled it).
func (x *Term) Paste(text string) {
	x.tb.Helper()
	if err := x.term.Paste(text); err != nil {
		x.fatalf("%v", err)
	}
}

// Resize changes the terminal size.
func (x *Term) Resize(cols, rows int) {
	x.tb.Helper()
	if err := x.term.Resize(cols, rows); err != nil {
		x.fatalf("%v", err)
	}
}

// Screen returns the visible screen.
func (x *Term) Screen() Screen { return x.term.Screen() }

// Cursor returns the cursor state.
func (x *Term) Cursor() Cursor { return x.term.Cursor() }

// Modes returns the terminal modes.
func (x *Term) Modes() Modes { return x.term.Modes() }

// Title returns the window title.
func (x *Term) Title() string { return x.term.Title() }

// Output returns the raw bytes the program wrote.
func (x *Term) Output() []byte { return x.term.Output() }

// Signal sends a signal to the program.
func (x *Term) Signal(sig syscall.Signal) {
	x.tb.Helper()
	if err := x.term.Signal(sig); err != nil {
		x.fatalf("signal %v: %v", sig, err)
	}
}

// Cell returns the grapheme and width at a cell; ok is false on backends
// without cell access (tmux).
func (x *Term) Cell(col, row int) (content string, width int, ok bool) {
	cr, ok := x.term.(CellReader)
	if !ok {
		return "", 0, false
	}
	content, width = cr.Cell(col, row)
	return content, width, true
}

func timeoutOf(timeout []time.Duration) time.Duration {
	if len(timeout) > 0 && timeout[0] > 0 {
		return Scale(timeout[0])
	}
	return DefaultTimeout()
}

// WaitFor waits until cond holds (a string, *regexp.Regexp or
// func(Screen) bool) and returns the matching screen. The optional
// timeout defaults to DefaultTimeout and is scaled by
// SXH_TEST_TIMEOUT_SCALE.
func (x *Term) WaitFor(cond any, timeout ...time.Duration) Screen {
	x.tb.Helper()
	s, err := x.term.WaitFor(cond, timeoutOf(timeout))
	if err != nil {
		x.tb.Fatalf("%s%v\nscreen (%s backend):\n%s", x.prefix(), err, x.term.Backend(), s.Framed())
	}
	return s
}

// WaitGone waits until cond no longer holds.
func (x *Term) WaitGone(cond any, timeout ...time.Duration) Screen {
	x.tb.Helper()
	s, err := x.term.WaitFor(Not(cond), timeoutOf(timeout))
	if err != nil {
		x.tb.Fatalf("%sstill present: %s: %v\nscreen (%s backend):\n%s", x.prefix(), describe(cond), err, x.term.Backend(), s.Framed())
	}
	return s
}

// WaitFlat waits until text is on the screen ignoring white space, so
// text wrapped at small sizes still matches.
func (x *Term) WaitFlat(text string, timeout ...time.Duration) Screen {
	x.tb.Helper()
	s, err := x.term.WaitFor(Flat(text), timeoutOf(timeout))
	if err != nil {
		x.tb.Fatalf("%s%v (ignoring white space: %q)\nscreen (%s backend):\n%s", x.prefix(), err, text, x.term.Backend(), s.Framed())
	}
	return s
}

// WaitStable waits until the screen stops changing (150 ms quiet by
// default). Use it before captures, never to sequence a test.
func (x *Term) WaitStable(quiet ...time.Duration) Screen {
	q := 150 * time.Millisecond
	if len(quiet) > 0 {
		q = quiet[0]
	}
	return x.term.WaitStable(q, DefaultTimeout())
}

// WaitModes waits until the terminal modes satisfy pred.
func (x *Term) WaitModes(what string, pred func(Modes) bool, timeout ...time.Duration) Modes {
	x.tb.Helper()
	deadline := time.Now().Add(timeoutOf(timeout))
	for {
		m := x.term.Modes()
		if pred(m) {
			return m
		}
		if time.Now().After(deadline) {
			x.fatalf("timeout waiting for terminal modes: %s; modes: %s", what, m)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// WaitExit waits for the program to exit and returns its exit code.
func (x *Term) WaitExit(timeout ...time.Duration) int {
	x.tb.Helper()
	code, err := x.term.WaitExit(timeoutOf(timeout))
	if err != nil {
		x.fatalf("%v", err)
	}
	return code
}

// Close stops the program now (it is also stopped when the test ends).
func (x *Term) Close() int { return x.term.Close() }

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._=-]+`)

func safeName(s string) string { return strings.Trim(unsafeName.ReplaceAllString(s, "_"), "_") }

// ArtifactRoot returns the artifact directory: $SXH_E2E_ARTIFACTS, or
// tests/tui/artifacts in the repository (git-ignored).
func ArtifactRoot() string {
	if v := os.Getenv(EnvArtifacts); v != "" {
		return v
	}
	if root, err := RepoRoot(); err == nil {
		return filepath.Join(root, "tests", "tui", "artifacts")
	}
	return filepath.Join(os.TempDir(), "sxh-tui-artifacts")
}

// artifactDir returns <root>/<backend>/<test>[/<label>], emptied of
// files from an earlier run.
func artifactDir(tb testing.TB, backend, label string) string {
	dir := filepath.Join(ArtifactRoot(), backend, safeName(strings.ReplaceAll(tb.Name(), "/", "__")))
	if label != "" {
		dir = filepath.Join(dir, safeName(label))
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return dir
}

func (x *Term) write(name string, data []byte) string {
	if err := os.MkdirAll(x.dir, 0o755); err != nil {
		x.tb.Logf("artifacts: %v", err)
		return ""
	}
	p := filepath.Join(x.dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		x.tb.Logf("artifacts: %v", err)
		return ""
	}
	return p
}

// Checkpoint saves the current screen as <NN>-<name>.txt (plain, what
// `tmux capture-pane -p` prints) and <NN>-<name>.ansi (with colours,
// `capture-pane -e -p`) in the artifact directory, for side-by-side
// comparison with the Claude Code captures in docs/cc-parity/captures.
// It waits for the screen to settle first and returns it.
func (x *Term) Checkpoint(name string) Screen {
	x.tb.Helper()
	s := x.WaitStable()
	x.seq++
	base := fmt.Sprintf("%02d-%s", x.seq, safeName(name))
	x.write(base+".txt", []byte(s.String()+"\n"))
	if ansi := x.term.ScreenANSI(); ansi != "" {
		x.write(base+".ansi", []byte(ansi))
	}
	return s
}

// tailBytes is how much of the raw output a failure dump keeps and logs.
const (
	dumpTail = 64 * 1024
	logTail  = 1024
)

func tail(b []byte, n int) []byte {
	if len(b) > n {
		return b[len(b)-n:]
	}
	return b
}

func (x *Term) dumpFailure() {
	s := x.term.Screen()
	out := x.term.Output()
	screenPath := x.write("FAILED.txt", []byte(s.String()+"\n"))
	if ansi := x.term.ScreenANSI(); ansi != "" {
		x.write("FAILED.ansi", []byte(ansi))
	}
	x.write("FAILED.output", tail(out, dumpTail))
	x.tb.Logf("%sfailure artifacts (%s backend): %s\n  screen: %s\n  modes: %s  cursor: %+v\n  last %d of %d output bytes: %q\nscreen at failure:\n%s",
		x.prefix(), x.term.Backend(), x.dir, screenPath, x.term.Modes(), x.term.Cursor(),
		len(tail(out, logTail)), len(out), tail(out, logTail), s.Framed())
}

// RepoRoot finds the repository root (the directory with go.mod) above
// the working directory.
func RepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("harness: go.mod not found above the working directory")
		}
		dir = parent
	}
}
