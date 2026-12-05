package dialogs

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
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

// PLAN-06: the "Type something." row as Claude Code 2.1.336 draws it:
// focused and empty, the dim placeholder with the terminal cursor on its
// first cell (no drawn caret), and the hint gains "ctrl+g to edit in".
func TestQuestionOtherFocusedEmpty(t *testing.T) {
	q, e := otherPane(t, false, 1, "vim")
	act(t, e, q, key("down"))
	act(t, e, q, key("down"))
	lines := q.View(e, 80, 40)
	got := plain(append([]string(nil), lines...))
	for _, want := range []string{"❯ 3. Type something.", "Enter to select · ↑/↓ to navigate · ctrl+g to edit in vim · Esc to cancel"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "▏") {
		t.Fatalf("a drawn caret:\n%s", got)
	}
	x, y, ok := q.Cursor(e, 80, 40)
	if !ok || x != 5 || y != lineOf(lines, "❯ 3. Type something.") {
		t.Fatalf("cursor = %d,%d,%v; want 5,%d", x, y, ok, lineOf(lines, "❯ 3. Type something."))
	}
	// Away from the row: no cursor, no ctrl+g hint, placeholder stays.
	act(t, e, q, key("down"))
	got = plain(q.View(e, 80, 40))
	if _, _, ok := q.Cursor(e, 80, 40); ok || strings.Contains(got, "ctrl+g") || !strings.Contains(got, "  3. Type something.") {
		t.Fatalf("unfocused: ok=%v\n%s", ok, got)
	}
	// Multi-select questions drop the period (Claude Code).
	m, me := otherPane(t, true, 1, "")
	if got := plain(m.View(me, 80, 40)); !strings.Contains(got, "3. Type something\n") || strings.Contains(got, "Type something.") {
		t.Fatalf("multi-select placeholder:\n%s", got)
	}
}

// PLAN-06: typed text replaces the placeholder in the normal colour, the
// caret is the terminal cursor and moves with ←/→ (which no longer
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
	if x, _, ok := q.Cursor(e, 80, 40); !ok || x != 5+11 {
		t.Fatalf("cursor x = %d ok=%v, want %d", x, ok, 16)
	}
	act(t, e, q, tea.KeyPressMsg{Code: tea.KeyLeft})
	act(t, e, q, tea.KeyPressMsg{Code: tea.KeyLeft})
	q.View(e, 80, 40)
	if x, _, _ := q.Cursor(e, 80, 40); x != 14 || q.tab != 0 {
		t.Fatalf("after ←←: x=%d tab=%d", x, q.tab)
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
	lines = q.View(e, 40, 40)
	checkWidth(t, lines, 40)
	got := plain(append([]string(nil), lines...))
	for _, want := range []string{"❯ 3. a long answer that has to wrap past\n     the edge of a narrow pane\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("wrap: missing %q in\n%s", want, got)
		}
	}
	x, y, ok := q.Cursor(e, 40, 40)
	if !ok || x != 5+len("the edge of a narrow pane") || y != lineOf(lines, "     the edge of a narrow pane") {
		t.Fatalf("wrapped cursor = %d,%d,%v", x, y, ok)
	}
	// Enter answers with the text and moves to the next tab; the chip is
	// checked (☒) and the row shows the text with a ✔ when unfocused.
	act(t, e, q, key("enter"))
	if q.tab != 1 {
		t.Fatalf("enter with text stayed on tab %d", q.tab)
	}
	act(t, e, q, shiftTab())
	act(t, e, q, key("down"))
	got = plain(q.View(e, 120, 40))
	if !strings.Contains(got, "☒ Filename") || !strings.Contains(got, "  3. a long answer that has to wrap past the edge of a narrow pane ✔") {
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
