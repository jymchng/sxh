package tui

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// The user message is highlighted as in Claude Code: its row carries a
// background colour across the whole width, on a 16-colour terminal
// (TERM=xterm: PuTTY and many SSH clients) as on a 256-colour one
// (REND-02). Backticked text in it is coloured as inline code.
func TestUserMessageBand(t *testing.T) {
	for _, termName := range []string{"xterm", "xterm-256color"} {
		t.Run(termName, func(t *testing.T) {
			f := newFixture(t)
			writeTUIConfig(t, f.home)
			term := harness.Open(t, harness.Options{
				Command: harness.Command{
					Path: harness.TUIBinary(t),
					Args: tuiArgs(f.d),
					Env:  harness.MergeEnv(tuiEnv(f.d, f.home), []string{"TERM=" + termName}),
					Dir:  f.workspace,
				},
				Cols: classic.cols, Rows: classic.rows,
			})
			f.ready(term)
			submit(term, "e2e hello `band-code` here")
			term.WaitFlat("scripted fake provider.")
			s := waitIdle(term)
			row := s.Row(promptGlyph + " e2e hello")
			if row < 0 {
				t.Fatalf("user message not on screen:\n%s", s.Framed())
			}
			term.Checkpoint("band")
			lines := strings.Split(term.Terminal().ScreenANSI(), "\n")
			if row >= len(lines) {
				t.Skipf("backend %s gives no styled screen", term.Backend())
			}
			line := lines[row]
			if got := backgroundCells(line); got < classic.cols-1 {
				t.Errorf("TERM=%s: user row has a background on %d of %d cells: %q", termName, got, classic.cols, line)
			}
			want := "48;5;235" // darker band (owner, 2026-12-03: softer than Claude Code, then darker)
			// Inside tmux the program writes 256 colours whatever TERM
			// says (the colour profile is the best of TERM and tmux,
			// which takes 256 colours and maps them to its client's
			// terminal), so the 16-colour band is seen without tmux only.
			if termName == "xterm" && term.Backend() != harness.BackendTmux {
				want = "100" // bright black
			}
			if !hasSGR(line, want) {
				t.Errorf("TERM=%s: user row lacks background SGR %s: %q", termName, want, line)
			}
			if !strings.Contains(ansi.Strip(line), "`band-code`") {
				t.Errorf("backticked text changed: %q", ansi.Strip(line))
			}
			if !codeColoured(line, "`band-code`") {
				t.Errorf("TERM=%s: backticked text not coloured as inline code: %q", termName, line)
			}
		})
	}
}

var sgrSeq = regexp.MustCompile(`\x1b\[([0-9;:]*)m`)

// sgrParams splits SGR parameters (either separator).
func sgrParams(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == ';' || r == ':' })
}

// hasSGR reports whether some SGR on the line contains the parameter
// sequence want ("48;5;235", "100").
func hasSGR(line, want string) bool {
	w := sgrParams(want)
	for _, m := range sgrSeq.FindAllStringSubmatch(line, -1) {
		ps := sgrParams(m[1])
		for i := 0; i+len(w) <= len(ps); i++ {
			if strings.Join(ps[i:i+len(w)], ";") == strings.Join(w, ";") {
				return true
			}
		}
	}
	return false
}

// bgAfter applies one SGR to the background state.
func bgAfter(params string, on bool) bool {
	ps := sgrParams(params)
	if len(ps) == 0 {
		return false
	}
	for i := 0; i < len(ps); i++ {
		n, _ := strconv.Atoi(ps[i])
		switch {
		case n == 0 || n == 49:
			on = false
		case (n >= 40 && n <= 47) || (n >= 100 && n <= 107):
			on = true
		case n == 38 || n == 48 || n == 58:
			if n == 48 {
				on = true
			}
			if i+1 < len(ps) && ps[i+1] == "5" {
				i += 2
			} else if i+1 < len(ps) && ps[i+1] == "2" {
				i += 4
			}
		}
	}
	return on
}

// backgroundCells counts the cells of a styled row drawn on a background.
func backgroundCells(line string) int {
	n, on, prev := 0, false, 0
	for _, m := range sgrSeq.FindAllStringSubmatchIndex(line, -1) {
		if on {
			n += ansi.StringWidth(line[prev:m[0]])
		}
		on = bgAfter(line[m[2]:m[3]], on)
		prev = m[1]
	}
	if on {
		n += ansi.StringWidth(line[prev:])
	}
	return n
}

// codeColoured reports whether text is drawn with a foreground colour
// other than the row's first one (the band text).
func codeColoured(line, text string) bool {
	i := strings.Index(line, text)
	if i < 0 {
		return false // split by styling: look at the plain text instead
	}
	before := sgrSeq.FindAllStringSubmatch(line[:i], -1)
	if len(before) < 2 {
		return false
	}
	return before[len(before)-1][1] != before[0][1]
}
