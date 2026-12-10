package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// The "@" list where Claude Code 2.1.339 draws it (COMP-17, captured at
// 80x24 on 2026-12-10, with a short and a long transcript): right above
// the prompt's top rule, a blank row and at most five rows drawn over the
// transcript rows (nothing moves: the prompt box stays on its rows), the
// row under the prompt's bottom rule still the footer. Rows read
// "    + path" (two columns of padding, the pointer column, the icon).

// mentionFiles fills the workspace: small.txt, seven fNN.txt files and
// src/main.go.
func mentionFiles(t *testing.T, dir string) {
	t.Helper()
	files := []string{"small.txt", "src/main.go"}
	for i := 1; i <= 7; i++ {
		files = append(files, fmt.Sprintf("f%d.txt", i))
	}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// promptBox finds the prompt's rules: the rows above and below the row
// that starts with the prompt glyph and holds want.
func promptBox(t *testing.T, s harness.Screen, want string) (top, bottom int) {
	t.Helper()
	row := -1
	for i, l := range s.Lines {
		if strings.HasPrefix(l, promptGlyph) && strings.Contains(l, want) {
			row = i
		}
	}
	isRule := func(i int) bool { return i >= 0 && i < len(s.Lines) && strings.HasPrefix(s.Lines[i], "────") }
	if row < 0 || !isRule(row-1) || !isRule(row+1) {
		t.Fatalf("no prompt box around %q:\n%s", want, s.Framed())
	}
	return row - 1, row + 1
}

// checkMentionOverlay checks the overlay of rows above the prompt box
// and that the rows above it are the transcript rows seen before typing.
func checkMentionOverlay(t *testing.T, before, s harness.Screen, typed string, rows []string) {
	t.Helper()
	top, bottom := promptBox(t, s, typed)
	top0, _ := promptBox(t, before, "")
	if top != top0 {
		t.Fatalf("the prompt box moved from row %d to %d:\n%s", top0, top, s.Framed())
	}
	if top < len(rows)+1 {
		t.Fatalf("no room for the overlay:\n%s", s.Framed())
	}
	if got := s.Lines[top-len(rows)-1]; strings.TrimSpace(got) != "" {
		t.Fatalf("the row above the list is %q, want blank:\n%s", got, s.Framed())
	}
	for i, want := range rows {
		if got := strings.TrimRight(s.Lines[top-len(rows)+i], " "); got != want {
			t.Fatalf("overlay row %d = %q, want %q:\n%s", i, got, want, s.Framed())
		}
	}
	// Covered, not pushed: the transcript above the overlay is unchanged.
	for i := 0; i < top-len(rows)-1; i++ {
		if before.Lines[i] != s.Lines[i] {
			t.Fatalf("transcript row %d changed from %q to %q:\n%s", i, before.Lines[i], s.Lines[i], s.Framed())
		}
	}
	// Nothing of the list below the prompt: the footer row follows.
	for i := bottom + 1; i < len(s.Lines); i++ {
		if strings.Contains(s.Lines[i], "+ ") {
			t.Fatalf("a list row under the prompt (row %d):\n%s", i, s.Framed())
		}
	}
}

func TestMentionListAbovePrompt(t *testing.T) {
	f := newFixture(t)
	mentionFiles(t, f.workspace)
	term := f.start(classic)

	check := func(name string) {
		t.Helper()
		before := term.WaitStable()
		term.Type("@small")
		s := term.WaitFor("+ small.txt")
		checkMentionOverlay(t, before, s, "@small", []string{"    + small.txt"})
		term.Checkpoint(name + "-one-row")
		term.Send(harness.Ctrl('u'))
		term.WaitGone("+ small.txt")

		// Seven matches: five rows, the first ones.
		before = term.WaitStable()
		term.Type("@f")
		s = term.WaitFor("+ f5.txt")
		checkMentionOverlay(t, before, s, "@f", []string{"    + f1.txt", "    + f2.txt", "    + f3.txt", "    + f4.txt", "    + f5.txt"})
		if s.Contains("f6.txt") || s.Contains("more") {
			t.Fatalf("more than five rows, or a \"more\" row:\n%s", s.Framed())
		}
		// Down marks the first row; Up from it goes to the last of all
		// (the window follows).
		term.Send(harness.KeyDown)
		term.WaitFor("❯ + f1.txt")
		term.Send(harness.KeyUp)
		s = term.WaitFor("❯ + f7.txt")
		top, _ := promptBox(t, s, "@f")
		if strings.TrimSpace(s.Lines[top-1]) != "❯ + f7.txt" {
			t.Fatalf("the selected last row is not right above the prompt:\n%s", s.Framed())
		}
		term.Checkpoint(name + "-five-rows")
		term.Send(harness.Ctrl('u'))
		term.WaitGone("f7.txt")
	}

	check("short")
	submit(term, "e2e long")
	term.WaitFlat("Long-complete-marker.")
	waitIdle(term)
	check("long")
}

// Accepting a row: Tab completes the common prefix, then inserts the
// path and a space; the list closes; a name with a space is quoted.
func TestMentionAcceptInserts(t *testing.T) {
	f := newFixture(t)
	mentionFiles(t, f.workspace)
	if err := os.WriteFile(filepath.Join(f.workspace, "my notes.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	term := f.start(classic)
	term.Type("@smal")
	term.WaitFor("+ small.txt")
	term.Send(harness.KeyTab)
	term.WaitFor(promptGlyph + " @small.txt")
	term.Send(harness.KeyTab)
	term.WaitGone("+ small.txt")
	term.Type("x")
	term.WaitFor(promptGlyph + " @small.txt x")
	term.Send(harness.Ctrl('u'))
	term.Type("@my")
	term.WaitFor("+ my notes.txt")
	term.Send(harness.KeyTab)
	term.WaitFor(promptGlyph + ` @"my notes.txt"`)

	// Sent, the prompt shows what the mentions read right under it.
	term.Send(harness.Ctrl('u'))
	submit(term, "e2e hello @small.txt and @src")
	s := term.WaitFor("Listed directory src/")
	p := s.Row(promptGlyph + " e2e hello @small.txt")
	if p < 0 || !strings.Contains(s.Lines[p+1], "⎿  Read small.txt (1 line)") || !strings.Contains(s.Lines[p+2], "⎿  Listed directory src/") {
		t.Fatalf("the mention rows are not under the prompt:\n%s", s.Framed())
	}
}
