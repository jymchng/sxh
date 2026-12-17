package dialogs

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

const qText = "Should I name the file gamma.txt or delta.txt?"

func otherPane(t *testing.T, multi bool, n int, editor string) (*QuestionPane, Env) {
	t.Helper()
	s := interactionSession(t, state.KindQuestion, questionPayload(multi, n), "controller")
	e := env(s, "questions")
	return NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{CanAnswer: true, Editor: editor}), e
}

func typeText(t *testing.T, e Env, q *QuestionPane, s string) {
	t.Helper()
	for _, r := range s {
		if r == ' ' {
			act(t, e, q, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			continue
		}
		act(t, e, q, key(string(r)))
	}
}

// lineOf returns the index of the first plain line containing s.
func lineOf(lines []string, s string) int {
	for i, l := range strings.Split(plain(lines), "\n") {
		if strings.Contains(l, s) {
			return i
		}
	}
	return -1
}

// drawnCaret finds the caret cell drawn in lines (an inverse cell, as
// Claude Code's input draws it): its line, plain column and text.
func drawnCaret(lines []string) (x, y int, cell string, ok bool) {
	sgr := regexp.MustCompile(`\x1b\[([0-9;]*)m`)
	for i, l := range lines {
		if strings.HasPrefix(ansi.Strip(l), "  Ask ") {
			continue // the current tab of the header is reverse video too
		}
		for _, m := range sgr.FindAllStringSubmatchIndex(l, -1) {
			if !slices.Contains(strings.Split(l[m[2]:m[3]], ";"), "7") {
				continue
			}
			rest := ansi.Strip(l[m[1]:])
			r, _ := utf8.DecodeRuneInString(rest)
			return term.Width(ansi.Strip(l[:m[0]])), i, string(r), true
		}
	}
	return 0, 0, "", false
}

// PLAN-06: the "Type something." row as Claude Code 2.1.336 draws it
// (live capture 2026-12-05): focused and empty, the placeholder's first
// character is the caret (an inverse cell) and the rest dim; the
// terminal cursor stays hidden; the hint gains "ctrl+g to edit in".
func TestQuestionOtherFocusedEmpty(t *testing.T) {
	q, e := otherPane(t, false, 1, "Vim")
	act(t, e, q, key("down"))
	act(t, e, q, key("down"))
	lines := q.View(e, 80, 40)
	got := plain(append([]string(nil), lines...))
	for _, want := range []string{"  ❯ 3. Type something else", "  ↑/↓ to navigate · enter to submit · ctrl+g to edit in Vim · esc to cancel"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "▏") {
		t.Fatalf("a drawn caret:\n%s", got)
	}
	x, y, cell, ok := drawnCaret(lines)
	if !ok || x != 7 || cell != "T" || y != lineOf(lines, "❯ 3. Type something else") {
		t.Fatalf("caret = %d,%d,%q,%v; want 7,%d,T", x, y, cell, ok, lineOf(lines, "❯ 3. Type something else"))
	}
	// Away from the row: no caret, no ctrl+g hint, placeholder stays.
	act(t, e, q, key("up"))
	lines = q.View(e, 80, 40)
	got = plain(append([]string(nil), lines...))
	if _, _, _, ok := drawnCaret(lines); ok || strings.Contains(got, "ctrl+g") || !strings.Contains(got, "    3. Type something else") {
		t.Fatalf("unfocused: ok=%v\n%s", ok, got)
	}
	// A multi-select question: boxes, and the row that submits.
	m, me := otherPane(t, true, 1, "")
	if got := plain(m.View(me, 80, 40)); !strings.Contains(got, "    3. [ ] Type something else\n       Submit\n") {
		t.Fatalf("multi-select rows:\n%s", got)
	}
}

// PLAN-06: typed text replaces the placeholder in the normal colour, the
// caret is an inverse cell (a blank one at the end) and moves with ←/→ (which no longer
// switch tabs), text inserts at the caret, long text word-wraps under
// the label column.
func TestQuestionOtherTyping(t *testing.T) {
	q, e := otherPane(t, false, 2, "")
	act(t, e, q, key("3"))
	typeText(t, e, q, "hello world")
	lines := q.View(e, 80, 40)
	if got := plain(append([]string(nil), lines...)); !strings.Contains(got, "❯ 3. hello world\n") || strings.Contains(got, "Type something") {
		t.Fatalf("typed:\n%s", got)
	}
	if x, _, cell, ok := drawnCaret(lines); !ok || x != 7+11 || cell != " " {
		t.Fatalf("caret x = %d %q ok=%v, want 18 blank", x, cell, ok)
	}
	act(t, e, q, tea.KeyPressMsg{Code: tea.KeyLeft})
	act(t, e, q, tea.KeyPressMsg{Code: tea.KeyLeft})
	if x, _, cell, _ := drawnCaret(q.View(e, 80, 40)); x != 16 || cell != "l" || q.tab != 0 {
		t.Fatalf("after ←←: x=%d %q tab=%d", x, cell, q.tab)
	}
	typeText(t, e, q, "X")
	act(t, e, q, tea.KeyPressMsg{Code: tea.KeyHome})
	typeText(t, e, q, "1")
	if q.other[0] != "1hello worXld" {
		t.Fatalf("text = %q", q.other[0])
	}
	act(t, e, q, tea.KeyPressMsg{Code: tea.KeyBackspace}) // at 1: deletes "1"
	act(t, e, q, tea.KeyPressMsg{Code: tea.KeyEnd})
	act(t, e, q, tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if q.other[0] != "hello " {
		t.Fatalf("after backspace, end, ctrl+w: %q", q.other[0])
	}
	// Word wrap at 40 columns: continuation rows indent to the text.
	act(t, e, q, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	act(t, e, q, tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	typeText(t, e, q, "a long answer that has to wrap past the edge of a narrow pane")
	lines = q.View(e, 42, 40)
	checkWidth(t, lines, 42)
	got := plain(append([]string(nil), lines...))
	for _, want := range []string{"  ❯ 3. a long answer that has to wrap past\n       the edge of a narrow pane\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("wrap: missing %q in\n%s", want, got)
		}
	}
	x, y, _, ok := drawnCaret(lines)
	if !ok || x != 7+len("the edge of a narrow pane") || y != lineOf(lines, "     the edge of a narrow pane") {
		t.Fatalf("wrapped caret = %d,%d,%v", x, y, ok)
	}
	// Enter answers with the text and moves to the next tab; the tab is
	// marked ✔ and the row shows the text with a ✔ when unfocused.
	act(t, e, q, key("enter"))
	if q.tab != 1 {
		t.Fatalf("enter with text stayed on tab %d", q.tab)
	}
	act(t, e, q, shiftTab())
	act(t, e, q, key("up"))
	got = plain(q.View(e, 120, 40))
	if !strings.Contains(got, "Filename ✔") || !strings.Contains(got, "  3. a long answer that has to wrap past the edge of a narrow pane ✔") {
		t.Fatalf("answered:\n%s", got)
	}
}

// PLAN-06: Enter on an empty "Type something." declines (Claude Code's
// input cancels on an empty submit); Esc declines even with text typed;
// the row's number answers with the text when there is some.
func TestQuestionOtherEnterEscNumber(t *testing.T) {
	q, e := otherPane(t, false, 1, "")
	act(t, e, q, key("3"))
	if c, ok := act(t, e, q, key("enter")).(InteractionCancelIntent); !ok || c.Kind != state.KindQuestion {
		t.Fatalf("enter on empty = %#v", c)
	}
	q, e = otherPane(t, false, 1, "")
	act(t, e, q, key("3"))
	typeText(t, e, q, "zeta")
	if c, ok := act(t, e, q, key("esc")).(InteractionCancelIntent); !ok || c.Kind != state.KindQuestion {
		t.Fatalf("esc with text = %#v", c)
	}
	q, e = otherPane(t, false, 1, "")
	act(t, e, q, key("3"))
	typeText(t, e, q, "zeta")
	act(t, e, q, key("down"))
	a, ok := act(t, e, q, key("3")).(QuestionAnswerIntent)
	if o, _ := a.Answers[qText].(map[string]string); !ok || o["other"] != "zeta" {
		t.Fatalf("3 with text = %#v", a)
	}
}

// PLAN-06: a paste on an option row goes to "Type something." (Claude
// Code's input takes paste from the other rows); ctrl+g asks the app for
// the external editor and SetOther brings the text back.
func TestQuestionOtherPasteAndEditor(t *testing.T) {
	q, e := otherPane(t, false, 1, "nano")
	if !q.Paste("pasted answer") || !q.onOther() || q.other[0] != "pasted answer" {
		t.Fatalf("paste: onOther=%v text=%q", q.onOther(), q.other[0])
	}
	ed, ok := act(t, e, q, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}).(QuestionEditIntent)
	if !ok || ed.InteractionID != "int-1" || ed.Question != 0 || ed.Text != "pasted answer" {
		t.Fatalf("ctrl+g = %#v", ed)
	}
	q.SetOther(0, "from the editor\nsecond line\n")
	if q.other[0] != "from the editor second line" || q.ocur[0] != len([]rune(q.other[0])) {
		t.Fatalf("SetOther: %q caret %d", q.other[0], q.ocur[0])
	}
	// Without an editor name ctrl+g does nothing and no hint shows.
	q, e = otherPane(t, false, 1, "")
	act(t, e, q, key("3"))
	if msg := act(t, e, q, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}); msg != nil {
		t.Fatalf("ctrl+g without editor = %#v", msg)
	}
}

func TestWrapRunesAndCaret(t *testing.T) {
	rs := []rune("abc def")
	rows := wrapRunes(rs, 4)
	if len(rows) != 2 || string(rs[rows[0][0]:rows[0][1]]) != "abc" || string(rs[rows[1][0]:rows[1][1]]) != "def" {
		t.Fatalf("rows = %v", rows)
	}
	for c, want := range map[int][2]int{0: {0, 0}, 3: {0, 3}, 4: {1, 0}, 7: {1, 3}} {
		if r, col := caretAt(rs, rows, c); r != want[0] || col != want[1] {
			t.Errorf("caret %d = %d,%d want %v", c, r, col, want)
		}
	}
	long := []rune("abcdefgh")
	if rows := wrapRunes(long, 3); len(rows) != 3 || rows[2] != [2]int{6, 8} {
		t.Fatalf("hard break rows = %v", rows)
	}
}

// Claude Code 2.1.349 (live, captures cc-2.1.351/tui/question-paste-lines):
// pasted lines stay lines, each on its own row under "3.", and the
// answer keeps them.
func TestQuestionOtherPasteKeepsLines(t *testing.T) {
	q, e := otherPane(t, false, 1, "")
	q.Paste("first line\r\nsecond line\nthird")
	if q.other[0] != "first line\nsecond line\nthird" {
		t.Fatalf("pasted %q", q.other[0])
	}
	lines := q.View(e, 120, 40)
	at := lineOf(lines, "3. first line")
	rows := strings.Split(plain(lines), "\n")
	if at < 0 || at+2 >= len(rows) || strings.TrimRight(rows[at+1], " ") != "       second line" || strings.TrimRight(rows[at+2], " ") != "       third" {
		t.Fatalf("rows:\n%s", plain(lines))
	}
	act(t, e, q, key("left"))
	act(t, e, q, key("left"))
	act(t, e, q, key("X"))
	if q.other[0] != "first line\nsecond line\nthiXrd" {
		t.Fatalf("typed %q", q.other[0])
	}
	a, ok := act(t, e, q, key("enter")).(QuestionAnswerIntent)
	if o, _ := a.Answers[qText].(map[string]string); !ok || o["other"] != "first line\nsecond line\nthiXrd" {
		t.Fatalf("answer = %#v", a)
	}
}
