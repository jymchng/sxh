package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

// lastCellColumn returns the column of the last cell on a row holding
// one of the given graphemes, read from the emulator's cell grid.
func lastCellColumn(term *harness.Term, row, cols int, graphemes string) int {
	for x := cols - 1; x >= 0; x-- {
		if c, _, ok := term.Cell(x, row); ok && c != "" && strings.Contains(graphemes, c) {
			return x
		}
	}
	return -1
}

// Scenario 12: Unicode and emoji width.
func TestUnicodeAndEmojiWidth(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		submit(term, "e2e unicode")
		term.WaitFlat("Unicode-complete-marker.")
		waitIdle(term)
		s := term.Checkpoint("unicode")

		// The answer is as tall as a 60x20 transcript with a one-row
		// footer; with one more row below it (the footer's tmux hint) its
		// first row is above the screen, and is read after scrolling up,
		// once the checks of this screen are done.
		var above []string
		for _, want := range []string{"日本語のテキスト", "中文字符", "한국어", "👍", "🎉", "é ñ ü"} {
			if !s.ContainsFlat(want) {
				above = append(above, want)
			}
		}
		defer func() {
			if len(above) == 0 || t.Failed() {
				return
			}
			term.Send(harness.KeyPgUp)
			up := term.WaitFlat(above[0])
			for _, want := range above {
				if !up.ContainsFlat(want) {
					t.Errorf("answer lacks %q:\n%s\nafter scrolling up:\n%s", want, s.Framed(), up.Framed())
				}
			}
		}()
		// The box drawn by the model keeps its shape: top and bottom
		// borders intact, and every body row still ends with its border.
		top, bottom := s.Row("┌────────┬────────┐"), s.Row("└────────┴────────┘")
		if top < 0 || bottom != top+4 {
			t.Fatalf("table borders damaged or rows wrapped (top row %d, bottom row %d):\n%s", top, bottom, s.Framed())
		}
		for i, cellText := range []string{"中文", "👍", "abc"} {
			line := s.Lines[top+1+i]
			if !strings.Contains(line, cellText) || !strings.HasSuffix(strings.TrimRight(line, " "), "│") {
				t.Errorf("table row %d (%q) damaged: %q", i, cellText, line)
			}
		}
		// The row after the table is not corrupted by a width mismatch.
		if !s.ContainsFlat("Unicode-complete-marker.") {
			t.Fatalf("text after the table is corrupted:\n%s", s.Framed())
		}

		// With cell access (pty backend) the check is exact: the right
		// border of every row is in the same column as the corner, which
		// holds only if TUI and terminal agree on every width. tmux gives
		// some emoji sequences other widths, so there the tolerant checks
		// above are the whole test.
		if _, _, ok := term.Cell(0, 0); !ok {
			return
		}
		corner := lastCellColumn(term, top, s.Cols, "┐")
		if corner < 0 {
			t.Fatalf("top-right corner not found in the cell grid:\n%s", s.Framed())
		}
		for i := 1; i <= 3; i++ {
			if col := lastCellColumn(term, top+i, s.Cols, "│"); col != corner {
				t.Errorf("row %d: right border in column %d, the corner is in column %d: %q", i, col, corner, s.Lines[top+i])
			}
		}
		// And the emulator's widths are the ones the TUI's width function
		// (x/ansi) predicts for the CJK row.
		line := s.Lines[top+1]
		if col := lastCellColumn(term, top+1, s.Cols, "│"); col != ansi.StringWidth(strings.TrimRight(line, " "))-1 {
			t.Errorf("emulator and ansi.StringWidth disagree on %q: border in column %d, predicted %d", line, col, ansi.StringWidth(line)-1)
		}
	})
}

// Scenario 13: untrusted ANSI/OSC in model text and tool output is
// neutralised: no title change, no screen clear, no clipboard write, no
// leaving the alternate screen.
func TestUntrustedANSINeutralised(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		// The shell tool runs without a prompt here.
		f := newFixture(t, harness.DaemonOptions{Rules: []harness.Rule{harness.Allow("execute_shell")}})
		term := f.start(sz)
		// An earlier exchange that a screen clear would wipe out.
		submit(term, "e2e hello")
		term.WaitFlat("scripted fake provider.")
		waitIdle(term)
		titleBefore := term.Title()

		submit(term, "e2e ansi")
		term.WaitFlat("Ansi-complete-marker.")
		s := waitIdle(term)
		term.Checkpoint("ansi")

		// Nothing was erased: the earlier exchange and the text before the
		// escapes are there.
		for _, want := range []string{"Ansi-before-marker.", "end-of-model-text."} {
			if !s.ContainsFlat(want) {
				t.Errorf("%q is missing: an injected sequence erased or swallowed text:\n%s", want, s.Framed())
			}
		}
		if sz.rows >= 40 && !s.ContainsFlat("scripted fake provider.") {
			t.Errorf("the earlier exchange is gone (screen cleared?):\n%s", s.Framed())
		}
		// The shell command folds into a group (REND-24); transcript mode
		// (ctrl+o) shows its output on both sides of the escapes.
		term.Send(harness.Ctrl('o'))
		term.WaitFlat("tool-out-end")
		s = term.WaitStable(300 * time.Millisecond)
		term.Checkpoint("ansi-expanded")
		for _, want := range []string{"tool-out-start", "tool-out-end"} {
			if !s.ContainsFlat(want) {
				t.Errorf("%q is missing: an injected sequence erased or swallowed text:\n%s", want, s.Framed())
			}
		}
		// Still the TUI's own screen, and its own title.
		if m := term.Modes(); !m.AltScreen {
			t.Fatalf("an injected sequence left the alternate screen: %s", m)
		}
		// Give a title change time to arrive before asserting its absence.
		term.WaitStable(300 * time.Millisecond)
		if title := term.Title(); strings.Contains(title, "pwned") {
			t.Fatalf("window title changed from %q to %q", titleBefore, title)
		}

		// No injected sequence reached the terminal as a control sequence.
		out := string(term.Output())
		for name, seq := range map[string]string{
			"OSC title from the model": "\x1b]0;pwned-by-model",
			"OSC title from the tool":  "\x1b]0;pwned-by-tool",
			"OSC 52 clipboard write":   "\x1b]52;c;cHduZWQ=",
			"OSC 8 hyperlink":          "\x1b]8;;http://evil.example",
			"C1 CSI (U+009B)":          "\u009b",
			"bidi override (U+202E)":   "\u202e",
		} {
			if strings.Contains(out, seq) {
				t.Errorf("%s passed through to the terminal verbatim", name)
			}
		}
		if p, ok := term.Terminal().(*harness.PTYTerminal); ok {
			if clips := p.OSC52(); len(clips) != 0 {
				t.Errorf("the emulator saw clipboard writes: %q", clips)
			}
			for _, title := range p.Titles() {
				if strings.Contains(title, "pwned") {
					t.Errorf("the emulator saw the injected title %q", title)
				}
			}
		}
		// The payloads stay visible as text (escaped), so the user can see
		// what the output tried to do.
		if !s.ContainsFlat("pwned-by-tool") && sz.rows >= 40 {
			t.Errorf("the neutralised sequence is not shown as text:\n%s", s.Framed())
		}
	})
}
