package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

const gridPreview = "+------+------+\n| card | card |\n+------+------+"

func previewPane(t *testing.T, extra ...map[string]any) (*QuestionPane, Env) {
	t.Helper()
	qs := []map[string]any{{
		"question": "Which layout?", "header": "Layout",
		"options": []map[string]any{
			{"label": "Grid", "description": "Cards in rows", "preview": gridPreview},
			{"label": "List", "preview": "- one\n- two"},
			{"label": "Plain"},
		},
	}}
	qs = append(qs, extra...)
	s := interactionSession(t, state.KindQuestion, map[string]any{"questions": qs}, "controller")
	e := env(s, "questions")
	return NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{CanAnswer: true}), e
}

// TOOL-62: with option previews, the options are listed on the left and
// the focused option's preview is boxed on the right (Claude Code's
// side-by-side layout), with the notes line under them.
func TestQuestionPreviewSideBySide(t *testing.T) {
	q, e := previewPane(t)
	lines := q.View(e, 80, 40)
	checkWidth(t, lines, 80)
	got := plain(lines)
	want := strings.Join([]string{
		" ☐ Layout",
		"",
		"Which layout?",
		"",
		"❯ 1. Grid                       ╭──────────────────────────────────────────────╮",
		"     Cards in rows              │ +------+------+                              │",
		"  2. List                       │ | card | card |                              │",
		"  3. Plain                      │ +------+------+                              │",
		"  4. Type something.            ╰──────────────────────────────────────────────╯",
		"──────────────────────────────",
		"  5. Chat about this",
		"",
		"Notes: press n to add notes",
	}, "\n")
	if !strings.Contains(got, want) {
		t.Fatalf("view:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(got, "Enter to select · ↑/↓ to navigate · n to add notes · Esc to cancel") {
		t.Fatalf("hint:\n%s", got)
	}
	// Focus follows: List's preview, then none for Plain.
	act(t, e, q, key("down"))
	got = plain(q.View(e, 80, 40))
	if !strings.Contains(got, "     Cards in rows              │ - one") || !strings.Contains(got, "❯ 2. List                       │ - two") {
		t.Fatalf("list preview:\n%s", got)
	}
	act(t, e, q, key("down"))
	if got = plain(q.View(e, 80, 40)); !strings.Contains(got, "│ No preview available") {
		t.Fatalf("no preview:\n%s", got)
	}
}

// TOOL-62: on a narrow terminal the box goes under the options.
func TestQuestionPreviewStacked(t *testing.T) {
	q, e := previewPane(t)
	lines := q.View(e, 50, 40)
	checkWidth(t, lines, 50)
	got := plain(lines)
	want := strings.Join([]string{
		"  5. Chat about this",
		"",
		"╭────────────────────────────────────────────────╮",
		"│ +------+------+                                │",
	}, "\n")
	if !strings.Contains(got, want) {
		t.Fatalf("stacked view:\n%s", got)
	}
}

// TOOL-61, TOOL-62: "n" opens the notes field; the typed notes and the
// chosen option's preview are sent as Claude Code's annotations.
func TestQuestionPreviewNotesAndAnnotations(t *testing.T) {
	q, e := previewPane(t)
	act(t, e, q, key("n"))
	got := plain(q.View(e, 80, 40))
	if !strings.Contains(got, "Notes: Add notes on this design…") || !strings.Contains(got, "Enter or Esc to finish the notes") {
		t.Fatalf("notes focused:\n%s", got)
	}
	typeText(t, e, q, "keep 2 jk")
	if _, y, cell, ok := drawnCaret(q.View(e, 80, 40)); !ok || cell != " " || y != lineOf(q.View(e, 80, 40), "Notes: keep 2 jk") {
		t.Fatalf("caret: %v %q", ok, cell)
	}
	// Esc leaves the field and keeps the text; it does not decline.
	if msg := act(t, e, q, key("esc")); msg != nil {
		t.Fatalf("esc in notes sent %#v", msg)
	}
	if got = plain(q.View(e, 80, 40)); !strings.Contains(got, "Notes: keep 2 jk") {
		t.Fatalf("notes kept:\n%s", got)
	}
	msg := act(t, e, q, key("enter"))
	d, ok := msg.(QuestionAnswerIntent)
	if !ok || d.Answers["Which layout?"] != "Grid" {
		t.Fatalf("intent: %#v", msg)
	}
	ann, _ := d.Annotations["Which layout?"].(map[string]string)
	if ann["preview"] != gridPreview || ann["notes"] != "keep 2 jk" {
		t.Fatalf("annotations: %#v", d.Annotations)
	}
}

// Previews are for single-select questions: a multi-select one keeps the
// ordinary list, and a question without notes or previews has no
// annotation.
func TestQuestionPreviewMultiSelectIgnored(t *testing.T) {
	q, e := previewPane(t, map[string]any{"question": "Which extras?", "header": "Extras", "multi_select": true,
		"options": []map[string]any{{"label": "a", "preview": "A"}, {"label": "b", "preview": "B"}}})
	act(t, e, q, key("tab"))
	got := plain(q.View(e, 80, 40))
	if strings.Contains(got, "╭") || strings.Contains(got, "add notes") {
		t.Fatalf("multi-select shows previews:\n%s", got)
	}
	if q.annotation(1) != nil {
		t.Fatalf("annotation: %v", q.annotation(1))
	}
}
