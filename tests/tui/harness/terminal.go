// Package harness is the terminal-driven end-to-end test infrastructure
// for sxh: it runs real binaries in a real terminal and lets tests
// type keys, resize, and assert on the rendered screen.
//
// Two backends implement one [Terminal] interface:
//
//   - pty (default): creack/pty with the in-process charmbracelet/x/vt
//     emulator. No external binary, cell-level access, raw byte log.
//   - tmux (SXH_E2E_TMUX=1): a private tmux server per test
//     (tmux -S <short socket>), an independent emulator and the capture
//     tool for side-by-side parity screenshots.
//
// Tests normally use [Open], which selects the backend, starts the
// program, registers cleanup and failure artifacts, and returns a [Term]
// whose methods fail the test instead of returning errors.
//
// The package also starts real sxh-daemon subprocesses ([StartDaemon]) and
// builds the binaries under test once per run ([Main]).
//
// See docs/testing-tui.md.
package harness

import (
	"fmt"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Command describes the program a Terminal runs.
type Command struct {
	Path string
	Args []string
	// Env is the complete environment of the program ("K=V"); nothing is
	// inherited from the test process. See [HermeticEnv].
	Env []string
	// Dir is the working directory ("" keeps the test's).
	Dir string
}

// Terminal is a terminal emulator with one program running in it. Both
// backends implement it with the same observable behaviour, so a scenario
// written against it runs unchanged on either.
type Terminal interface {
	// Backend names the implementation: "pty" or "tmux".
	Backend() string
	// Start runs the program in a new terminal of the given size.
	Start(c Command, cols, rows int) error
	// Send presses keys (see keys.go), encoded for the keyboard mode the
	// program has negotiated.
	Send(keys ...Key) error
	// Type types text as individual key presses (no paste brackets).
	Type(text string) error
	// Paste pastes text, bracketed when the program enabled mode 2004.
	Paste(text string) error
	// Resize changes the terminal size (the program gets SIGWINCH).
	Resize(cols, rows int) error
	// Screen returns the visible screen as plain text.
	Screen() Screen
	// ScreenANSI returns the visible screen with SGR styling ("" when the
	// backend cannot produce it).
	ScreenANSI() string
	// WaitFor polls the screen until cond holds. cond is a string
	// (substring of the screen text), a *regexp.Regexp, or a
	// func(Screen) bool. It returns the matching screen, or the last
	// screen and an error on timeout or when the program exits first.
	WaitFor(cond any, timeout time.Duration) (Screen, error)
	// WaitStable returns once the screen has not changed for quiet (or
	// timeout passes). It is for taking captures, not for sequencing.
	WaitStable(quiet, timeout time.Duration) Screen
	// Cursor returns the cursor position (0-based) and visibility.
	Cursor() Cursor
	// Modes returns the terminal modes the program has set.
	Modes() Modes
	// Title returns the window title last set by the program (OSC 0/2).
	Title() string
	// Output returns the raw bytes the program has written so far.
	Output() []byte
	// Signal sends a signal to the program.
	Signal(sig syscall.Signal) error
	// WaitExit waits for the program to exit and returns its exit code
	// (-1 when it was killed by a signal). The terminal stays inspectable
	// (Screen, Modes) until Close.
	WaitExit(timeout time.Duration) (exitCode int, err error)
	// Close stops the program if it is still running (SIGTERM, then
	// SIGKILL), releases the terminal and returns the exit code (-1 when
	// unknown or killed). It is idempotent.
	Close() (exitCode int)
}

// CellReader is implemented by backends with cell-level access (pty).
type CellReader interface {
	// Cell returns the grapheme at column x, row y and its width in
	// cells. A wide grapheme is reported at its first column; the
	// following column returns "" with width 0.
	Cell(x, y int) (content string, width int)
}

// Cursor is the cursor state.
type Cursor struct {
	X, Y    int
	Visible bool
}

// Modes are the terminal modes a full-screen program changes and must
// restore on exit.
type Modes struct {
	AltScreen      bool // DECSET 1049
	CursorVisible  bool // DECTCEM (25)
	BracketedPaste bool // DECSET 2004
	Mouse          bool // any of 1000/1002/1003
	MouseSGR       bool // 1006
	// KittyKeyboard reports whether the program has pushed kitty keyboard
	// flags that are still in effect; ModifyOtherKeys reports xterm
	// modifyOtherKeys level > 0. Both are derived from the program's
	// output, so they describe what the program asked for.
	KittyKeyboard   bool
	ModifyOtherKeys bool
	// Cooked reports ICANON|ECHO on the terminal line discipline: false
	// while a TUI holds raw mode, true again once it has restored it.
	Cooked bool
}

// Restored reports whether the modes are those of an untouched terminal.
func (m Modes) Restored() bool {
	return !m.AltScreen && m.CursorVisible && !m.BracketedPaste && !m.Mouse &&
		!m.KittyKeyboard && !m.ModifyOtherKeys && m.Cooked
}

func (m Modes) String() string {
	return fmt.Sprintf("alt=%v cursor=%v paste=%v mouse=%v sgr=%v kitty=%v modkeys=%v cooked=%v",
		m.AltScreen, m.CursorVisible, m.BracketedPaste, m.Mouse, m.MouseSGR, m.KittyKeyboard, m.ModifyOtherKeys, m.Cooked)
}

// Screen is a plain-text snapshot of the visible screen.
type Screen struct {
	Cols, Rows int
	// Lines holds one entry per row, trailing blanks trimmed.
	Lines []string
}

// String returns the rows joined with newlines (trailing empty rows are
// dropped).
func (s Screen) String() string {
	n := len(s.Lines)
	for n > 0 && s.Lines[n-1] == "" {
		n--
	}
	return strings.Join(s.Lines[:n], "\n")
}

// Contains reports whether text appears on one row.
func (s Screen) Contains(text string) bool { return strings.Contains(s.String(), text) }

// Flat returns the screen text with all white space removed. Matching
// against it ignores wrapping, indentation and alignment, which is what
// scenarios at 60 and 40 columns need.
func (s Screen) Flat() string { return flatten(s.String()) }

// ContainsFlat reports whether text appears on the screen once white
// space is ignored on both sides (so wrapped text still matches).
func (s Screen) ContainsFlat(text string) bool {
	return strings.Contains(s.Flat(), flatten(text))
}

// Row returns the index of the first row containing text, or -1.
func (s Screen) Row(text string) int {
	for i, l := range s.Lines {
		if strings.Contains(l, text) {
			return i
		}
	}
	return -1
}

// LastRow returns the index of the last row containing text, or -1.
func (s Screen) LastRow(text string) int {
	for i := len(s.Lines) - 1; i >= 0; i-- {
		if strings.Contains(s.Lines[i], text) {
			return i
		}
	}
	return -1
}

// Count returns how many times text occurs on the screen.
func (s Screen) Count(text string) int { return strings.Count(s.String(), text) }

// Framed renders the screen inside a border for failure messages.
func (s Screen) Framed() string {
	var b strings.Builder
	fmt.Fprintf(&b, "┌─ %dx%d %s\n", s.Cols, s.Rows, strings.Repeat("─", 20))
	for _, l := range s.Lines {
		b.WriteString("│" + l + "\n")
	}
	b.WriteString("└" + strings.Repeat("─", 30))
	return b.String()
}

func flatten(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// Flat is a WaitFor condition: text is on the screen, ignoring white
// space (wrapping).
func Flat(text string) func(Screen) bool {
	return func(s Screen) bool { return s.ContainsFlat(text) }
}

// Not inverts a WaitFor condition.
func Not(cond any) func(Screen) bool {
	m := mustMatcher(cond)
	return func(s Screen) bool { return !m(s) }
}

// All is a WaitFor condition that holds when every condition holds.
func All(conds ...any) func(Screen) bool {
	ms := make([]func(Screen) bool, len(conds))
	for i, c := range conds {
		ms[i] = mustMatcher(c)
	}
	return func(s Screen) bool {
		for _, m := range ms {
			if !m(s) {
				return false
			}
		}
		return true
	}
}

// Any is a WaitFor condition that holds when one condition holds.
func Any(conds ...any) func(Screen) bool {
	ms := make([]func(Screen) bool, len(conds))
	for i, c := range conds {
		ms[i] = mustMatcher(c)
	}
	return func(s Screen) bool {
		for _, m := range ms {
			if m(s) {
				return true
			}
		}
		return false
	}
}

func matcher(cond any) (func(Screen) bool, error) {
	switch c := cond.(type) {
	case string:
		return func(s Screen) bool { return s.Contains(c) }, nil
	case *regexp.Regexp:
		return func(s Screen) bool { return c.MatchString(s.String()) }, nil
	case func(Screen) bool:
		return c, nil
	default:
		return nil, fmt.Errorf("harness: unsupported WaitFor condition %T (want string, *regexp.Regexp or func(Screen) bool)", cond)
	}
}

func mustMatcher(cond any) func(Screen) bool {
	m, err := matcher(cond)
	if err != nil {
		panic(err)
	}
	return m
}

func describe(cond any) string {
	switch c := cond.(type) {
	case string:
		return fmt.Sprintf("%q", c)
	case *regexp.Regexp:
		return "/" + c.String() + "/"
	default:
		return "condition"
	}
}

// ErrExited is wrapped by WaitFor errors when the program exited before
// the condition held.
var ErrExited = fmt.Errorf("program exited")

// waitFor is the polling loop shared by the backends. exited reports
// whether the program has finished (after which the screen cannot change
// except for output still in flight, so one more look decides).
func waitFor(screen func() Screen, exited func() bool, cond any, timeout, poll time.Duration) (Screen, error) {
	m, err := matcher(cond)
	if err != nil {
		return Screen{}, err
	}
	deadline := time.Now().Add(timeout)
	for {
		done := exited()
		s := screen()
		if m(s) {
			return s, nil
		}
		if done {
			return s, fmt.Errorf("%w while waiting for %s", ErrExited, describe(cond))
		}
		if time.Now().After(deadline) {
			return s, fmt.Errorf("timeout after %v waiting for %s", timeout, describe(cond))
		}
		time.Sleep(poll)
	}
}

func waitStable(screen func() Screen, quiet, timeout, poll time.Duration) Screen {
	deadline := time.Now().Add(timeout)
	last := screen()
	lastText, since := last.String(), time.Now()
	for time.Now().Before(deadline) {
		time.Sleep(poll)
		s := screen()
		if t := s.String(); t != lastText {
			last, lastText, since = s, t, time.Now()
		} else if time.Since(since) >= quiet {
			return s
		}
	}
	return last
}

func padLines(lines []string, rows int) []string {
	for i, l := range lines {
		// The plain text reads the no-break space Claude Code (and sxh)
		// draws after "❯" and "⎿" as the space it shows.
		lines[i] = strings.TrimRight(strings.ReplaceAll(l, "\u00a0", " "), " ")
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	if rows > 0 && len(lines) > rows {
		lines = lines[:rows]
	}
	return lines
}
