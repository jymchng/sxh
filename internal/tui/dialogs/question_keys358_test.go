package dialogs

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// keysPane has questions of two options each; "s" is a single-select
// question, "m" a multi-select one.
func keysPane(t *testing.T, kinds string) (*QuestionPane, Env) {
	t.Helper()
	var qs []map[string]any
	for i, k := range kinds {
		qs = append(qs, map[string]any{"question": fmt.Sprintf("Q%d?", i+1), "header": fmt.Sprintf("H%d", i+1), "multi_select": k == 'm',
			"options": []map[string]any{{"label": "A", "description": "first"}, {"label": "B", "description": "second"}}})
	}
	s := interactionSession(t, state.KindQuestion, map[string]any{"questions": qs}, "controller")
	return NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{CanAnswer: true, Editor: "Vim"}), env(s, "questions")
}

// where names the focus: "1:2" is row 2 of question 1, "R1" the first
// row of the review page.
func where(q *QuestionPane) string {
	if q.onReview() {
		return fmt.Sprintf("R%d", q.subCur+1)
	}
	return fmt.Sprintf("%d:%d", q.tab+1, q.cursor[q.tab]+1)
}

// The keys of the question dialog, as recorded from Claude Code 2.1.358
// (live, scripts/parity/gen-oddscreen.py scrask3 and scrask6; captures
// cc-2.1.358/question-dialog).
func TestQuestionKeys358(t *testing.T) {
	press := map[string]tea.KeyPressMsg{"Tab": key("tab"), "BTab": shiftTab(), "Up": key("up"), "Down": key("down"), "Enter": key("enter"),
		"Left": {Code: tea.KeyLeft}, "Right": {Code: tea.KeyRight}, "Space": {Code: tea.KeySpace, Text: " "}, "BSpace": {Code: tea.KeyBackspace}}
	for _, c := range []struct{ kinds, keys, want string }{
		{"m", "Down Down BTab Down Down Down BTab Tab Tab Up Tab BTab BTab", "1:2 1:3 1:2 1:3 1:4 1:4 1:3 1:4 1:4 1:3 1:4 1:3 1:2"},
		{"m", "3 h Up Down Tab", "1:1 1:3 1:2 1:3 1:4"},
		{"m", "Tab Enter Up Down Down Tab BTab Right Left 1 Tab", "1:4 R1 R2 R1 R2 R2 1:1 1:4 1:1 1:1 1:4"},
		{"m", "3 3 3 Tab Enter Left Up BSpace BTab", "1:1 1:1 1:1 1:4 R1 1:1 1:3 1:3 1:2"},
		{"m", "BTab", "1:3"},
		{"ss", "Tab Tab Tab BTab Up Down Down Tab BTab Enter a Tab BTab Enter", "2:1 R1 R1 2:1 2:3 2:3 2:3 2:3 2:3 2:3 2:3 2:3 2:3 R1"},
		{"ss", "Right Down Down Down BTab Left Right", "2:1 2:2 2:3 2:3 2:3 2:3 2:3"},
		{"ss", "b c Up 1 Down 2 Up Tab Up Down Down Left 2", "1:3 1:3 1:2 2:1 2:2 R1 R2 R2 R1 R2 R1 2:2 R1"},
		{"ss", "j k n Space BTab Left 3 z Up 3 Left BTab Enter", "1:3 1:3 1:3 1:3 1:3 1:3 1:3 1:3 1:2 2:1 1:1 1:1 2:1"},
		{"mm", "Tab Tab Tab BTab Down Down Down Tab BTab Up Enter Enter", "2:1 R1 R1 2:1 2:2 2:3 2:4 2:4 2:3 2:2 2:2 2:2"},
		{"mm", "1 Down Down Tab Left Right Space x Enter BTab Left Up Up BTab Up Right Right 2",
			"1:1 1:2 1:3 1:4 1:3 1:3 1:3 1:3 1:4 1:3 1:3 1:2 1:1 1:1 1:3 1:3 1:3 1:3"},
		{"mm", "3 Tab h Down Enter", "1:1 2:1 2:3 2:4 R1"},
	} {
		q, e := keysPane(t, c.kinds)
		var got []string
		for _, k := range strings.Fields(c.keys) {
			msg, ok := press[k]
			if !ok {
				msg = key(k)
			}
			if m := act(t, e, q, msg); m != nil {
				t.Fatalf("%s %s: %s gave %#v", c.kinds, c.keys, k, m)
			}
			got = append(got, where(q))
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s %s:\n%s\nwant\n%s", c.kinds, c.keys, g, c.want)
		}
	}
}

// What the keys answer (the same runs).
func TestQuestionAnswers358(t *testing.T) {
	for _, c := range []struct{ kinds, keys, want string }{
		{"m", "1 down h i up tab enter", `{"Q1?":{"labels":["A"],"other":"hi"}} null false`},
		{"m", "h 3 up 3 1 tab enter", `{"Q1?":["A"]} null false`},
		{"m", "3 tab enter enter", `{} null true`},
		{"s", "h i up 2", `{"Q1?":"B"} {"Q1?":{"notes":"hi"}} false`},
		{"ss", "tab a enter enter", `{"Q2?":{"other":"a"}} null true`},
	} {
		q, e := keysPane(t, c.kinds)
		var last tea.Msg
		for _, k := range strings.Fields(c.keys) {
			last = act(t, e, q, key(k))
		}
		a, ok := last.(QuestionAnswerIntent)
		if !ok {
			t.Errorf("%s %s: %#v", c.kinds, c.keys, last)
			continue
		}
		ans, _ := json.Marshal(a.Answers)
		notes, _ := json.Marshal(a.Annotations)
		if got := fmt.Sprintf("%s %s %v", ans, notes, a.Partial); got != c.want {
			t.Errorf("%s %s:\n%s\nwant\n%s", c.kinds, c.keys, got, c.want)
		}
	}
	q, e := keysPane(t, "ss")
	for _, k := range []string{"b", "up", "1"} {
		act(t, e, q, key(k))
	}
	act(t, e, q, key("2"))
	if got := plain(q.View(e, 80, 40)); !strings.Contains(got, "  H1:  A\n       Note: b\n") || !strings.Contains(got, "  H2:  B\n") {
		t.Errorf("review page:\n%s", got)
	}
}

// How many options a low screen shows (Claude Code 2.1.358, live,
// gen-oddscreen.py scrask3 and scrask5: heights of 10 to 44 rows).
func TestQuestionOptionsFor358(t *testing.T) {
	rep := func(n, h int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = h
		}
		return append(out, 1) // "Type something else"
	}
	const all, few, window = optionsAll, optionsFew, optionsWindow
	for _, c := range []struct {
		heights          []int
		multi, described bool
		rows             int
		view             optionView
		n                int
	}{
		{rep(4, 1), false, false, 10, few, 1}, {rep(3, 1), false, false, 12, few, 2}, {rep(4, 1), false, false, 14, few, 3},
		{rep(4, 1), false, false, 17, few, 4}, {rep(3, 1), false, false, 17, all, 4}, {rep(4, 1), false, false, 18, all, 5},
		{rep(4, 1), true, false, 10, few, 2}, {rep(4, 1), true, false, 12, few, 4}, {rep(4, 1), true, false, 14, all, 5},
		{rep(4, 3), true, true, 10, few, 1}, {rep(4, 3), true, true, 12, few, 2}, {rep(4, 3), true, true, 14, few, 3},
		{rep(4, 3), true, true, 17, few, 4}, {rep(4, 3), true, true, 18, all, 5},
		{rep(4, 2), false, true, 16, few, 4}, {rep(4, 3), false, true, 16, few, 4}, {rep(4, 3), false, true, 18, all, 5},
		{rep(2, 6), false, true, 16, all, 3}, {rep(2, 10), false, true, 16, window, 1}, {rep(2, 10), false, true, 20, window, 1},
		{rep(2, 10), false, true, 24, all, 3}, {rep(4, 6), false, true, 16, window, 1}, {rep(4, 6), false, true, 20, window, 1},
		{rep(4, 6), false, true, 24, window, 2}, {rep(4, 6), false, true, 32, all, 5}, {rep(4, 4), true, true, 16, window, 1},
		{rep(4, 4), true, true, 20, window, 2}, {rep(4, 4), true, true, 24, all, 5}, {[]int{15, 2, 1}, false, true, 16, few, 1},
		{[]int{15, 2, 1}, false, true, 20, window, 1}, {[]int{15, 2, 1}, false, true, 24, all, 3}, {rep(4, 7), false, true, 12, window, 1},
	} {
		if v, n := optionsFor(c.heights, c.multi, c.described, c.rows); v != c.view || n != c.n {
			t.Errorf("%v multi %v at %d rows: view %d with %d, want %d with %d", c.heights, c.multi, c.rows, v, n, c.view, c.n)
		}
	}
}

// A question of several rows stands behind a bar; the key row drops its
// first parts and wraps, it is never cut (Claude Code 2.1.358, live at 60
// and 44 columns).
func TestQuestionNarrow358(t *testing.T) {
	q, e := keysPane(t, "ss")
	q.qs[0].Question = "One\nTwo?"
	got := plain(q.View(e, 44, 40))
	for _, want := range []string{"  │ One\n  │ Two?\n", "  enter to select · esc to cancel"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	act(t, e, q, key("3"))
	if got = plain(q.View(e, 44, 40)); !strings.Contains(got, "  enter to submit · ctrl+g to edit in Vim\n  · esc to cancel") {
		t.Errorf("text row:\n%s", got)
	}
	if got = plain(q.View(e, 60, 40)); !strings.Contains(got, "  enter to submit · ctrl+g to edit in Vim · esc to cancel") {
		t.Errorf("text row at 60:\n%s", got)
	}
}

// Esc puts what was typed back into the prompt, every question's text on
// a line of its own (Claude Code 2.1.358, live, scrask8).
func TestQuestionDeclineKeepsText358(t *testing.T) {
	for keys, want := range map[string]string{"a up 1 b esc": "a\nb", "a enter esc": "a", "a up 1 b enter 2": "a\nb", "esc": ""} {
		q, e := keysPane(t, "ss")
		var last tea.Msg
		for _, k := range strings.Fields(keys) {
			last = act(t, e, q, key(k))
		}
		if c, ok := last.(InteractionCancelIntent); !ok || c.Draft != want {
			t.Errorf("%s: %#v", keys, last)
		}
	}
}
