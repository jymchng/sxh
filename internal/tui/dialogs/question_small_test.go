package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// smallPane is the question of captures cc-2.1.346/ask-small: four
// options whose descriptions wrap to three lines at 80 columns.
func smallPane(t *testing.T) (*QuestionPane, Env) {
	t.Helper()
	var opts []map[string]any
	for i, n := range []string{"one", "two", "three", "four"} {
		ord := []string{"First", "Second", "Third", "Fourth"}[i]
		opts = append(opts, map[string]any{"label": "Option " + n, "description": ord +
			". This option has a long description that goes on for a while so that it wraps across more than one line of a narrow terminal window, to see what is dropped."})
	}
	s := interactionSession(t, state.KindQuestion, map[string]any{"questions": []map[string]any{{
		"question": "Which approach should we take for the migration?", "header": "Approach", "options": opts}}}, "controller")
	e := env(s, "questions")
	return NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{CanAnswer: true}), e
}

// D345-24 (Claude Code 2.1.346, live: captures cc-2.1.346/ask-small):
// in a window too small for a question the focused option stays on
// screen with its whole description.
func TestQuestionSmallWindows(t *testing.T) {
	rule := strings.Repeat("─", 80)
	view := func(q *QuestionPane, e Env, w, h int) string {
		t.Helper()
		// The app gives the pane the whole screen when it asks for more.
		e.Rows = h
		lines := q.View(e, w, min(q.Height(e, w), h))
		if len(lines) > h {
			t.Fatalf("%d lines in %d rows", len(lines), h)
		}
		var out []string
		for _, l := range strings.Split(plain(lines), "\n") {
			out = append(out, strings.TrimRight(l, " "))
		}
		return strings.Join(out, "\n")
	}
	down := func(q *QuestionPane, e Env, n int) {
		for i := 0; i < n; i++ {
			act(t, e, q, key("down"))
		}
	}
	check := func(name, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s:\n%s\nwant:\n%s", name, got, want)
		}
	}
	// 80x16: a window of whole options, `↓ N more`, blank rows.
	q, e := smallPane(t)
	check("80x16", view(q, e, 80, 16), rule+`
  Ask · Approach

  Which approach should we take for the migration?
  ❯ 1. Option one
       First. This option has a long description that goes on for a while so
       that it wraps across more than one line of a narrow terminal window, to
       see what is dropped.
    ↓ 4 more


  ↑/↓ to navigate · enter to select · esc to cancel`)
	// 80x10: the focused option alone and `+N more options`.
	q, e = smallPane(t)
	down(q, e, 1)
	check("80x10", view(q, e, 80, 10), rule+`
  Ask · Approach

  Which approach should we take for the migration?
  ❯ 2. Option two
       Second. This option has a long description that goes on for a while so
       that it wraps across more than one line of a narrow terminal window, to
       see what is dropped.
  +4 more options
  ↑/↓ to navigate · enter to select · esc to cancel`)
	// 80x8: the top is cut and counted on the same row.
	check("80x8", view(q, e, 80, 8), `
  Which approach should we take for the migration?
  ❯ 2. Option two
       Second. This option has a long description that goes on for a while so
       that it wraps across more than one line of a narrow terminal window, to
       see what is dropped.
 ↑ 2 more lines · +4 more options
  ↑/↓ to navigate · enter to select · esc to cancel`)
	// The input row has no description: the dialog is short again.
	down(q, e, 3)
	check("80x10 on the input row", view(q, e, 80, 10), rule+`
  Ask · Approach

  Which approach should we take for the migration?
  ❯ 5. Type something else
  +4 more options
  ↑/↓ to navigate · enter to submit · esc to cancel`)
	// 40x12: the cut question behind a bar, `↑ N more` and `↓ N more`,
	// the count on its own row, no navigate hint.
	q, e = smallPane(t)
	check("40x12", view(q, e, 40, 12), `  │ the migration?
  ❯ 1. Option one
       First. This option has a long
       description that goes on for a
       while so that it wraps across
       more than one line of a narrow
       terminal window, to see what is
       dropped.
    ↓ 4 more

 ↑ 4 more lines
  enter to select · esc to cancel`)
	down(q, e, 1)
	check("40x12 second", view(q, e, 40, 12), `  │ the migration?
    ↑ 1 more
  ❯ 2. Option two
       Second. This option has a long
       description that goes on for a
       while so that it wraps across
       more than one line of a narrow
       terminal window, to see what is
       dropped.
    ↓ 3 more
 ↑ 4 more lines
  enter to select · esc to cancel`)
	// A window with room draws the whole dialog, and only its own rows.
	q, e = smallPane(t)
	if got := view(q, e, 80, 40); strings.Contains(got, " more\n") || !strings.Contains(got, "4. Option four") || !strings.Contains(got, "5. Type something else") {
		t.Fatalf("80x40:\n%s", got)
	}
}
