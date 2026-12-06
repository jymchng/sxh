package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

func extendedPane(t *testing.T) (*QuestionPane, Env) {
	t.Helper()
	payload := map[string]any{"title": "Before I build your deck", "questions": []map[string]any{
		{"question": "What is the deck about?", "header": "Topic", "kind": "text", "placeholder": "e.g. Q3 results", "description": "One line is enough.", "options": []any{}},
		{"question": "How many slides?", "header": "Length", "kind": "number", "min": 3, "max": 20, "defaultValue": 8, "unit": "slides", "options": []any{}},
		{"question": "Which style?", "header": "Style", "options": []map[string]any{{"label": "Plain"}, {"label": "Bold"}}},
	}}
	s := interactionSession(t, state.KindQuestion, payload, "controller")
	return NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{CanAnswer: true}), env(s, "questions")
}

// TOOL-78: text and number questions take a typed answer, the title and
// the description are shown, a number outside min..max is refused, and a
// question left unanswered is skipped on submit.
func TestQuestionExtended(t *testing.T) {
	q, e := extendedPane(t)
	got := plain(q.View(e, 80, 40))
	for _, want := range []string{"Before I build your deck", "What is the deck about?", "One line is enough.", "1. e.g. Q3 results", "2. Chat about this"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	typeText(t, e, q, "Q3 results")
	act(t, e, q, key("enter"))
	got = plain(q.View(e, 80, 40))
	if !strings.Contains(got, "How many slides?") || !strings.Contains(got, "1. 8") {
		t.Fatalf("number tab with its default:\n%s", got)
	}
	act(t, e, q, key("backspace"))
	typeText(t, e, q, "42")
	act(t, e, q, key("enter"))
	if got = plain(q.View(e, 80, 40)); !strings.Contains(got, "Enter a number from 3 to 20 slides") {
		t.Fatalf("range notice:\n%s", got)
	}
	act(t, e, q, key("backspace"))
	act(t, e, q, key("backspace"))
	typeText(t, e, q, "12")
	act(t, e, q, key("enter"))
	// The choice question is left unanswered: Tab to the review tab.
	act(t, e, q, key("tab"))
	got = plain(q.View(e, 80, 40))
	if !strings.Contains(got, "(skipped)") {
		t.Fatalf("review:\n%s", got)
	}
	msg := act(t, e, q, key("enter"))
	d, ok := msg.(QuestionAnswerIntent)
	if !ok {
		t.Fatalf("intent: %#v", msg)
	}
	if a, _ := d.Answers["What is the deck about?"].(map[string]string); a["other"] != "Q3 results" {
		t.Fatalf("text answer: %#v", d.Answers)
	}
	if a, _ := d.Answers["How many slides?"].(map[string]string); a["other"] != "12" {
		t.Fatalf("number answer: %#v", d.Answers)
	}
	if _, ok := d.Answers["Which style?"]; ok {
		t.Fatalf("a skipped question was answered: %#v", d.Answers)
	}
	if an, _ := d.Annotations["Which style?"].(map[string]string); an["unanswered"] != "skipped" {
		t.Fatalf("annotations: %#v", d.Annotations)
	}
}

// TOOL-79: an HTML preview is shown as text, not as tags.
func TestQuestionHTMLPreview(t *testing.T) {
	payload := map[string]any{"preview_format": "html", "questions": []map[string]any{{
		"question": "Which layout?", "header": "Layout", "options": []map[string]any{
			{"label": "Grid", "preview": "<div><b>Grid</b> layout</div>"}, {"label": "List", "preview": "<pre>list</pre>"},
		}}}}
	s := interactionSession(t, state.KindQuestion, payload, "controller")
	q := NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{CanAnswer: true})
	got := plain(q.View(env(s, "questions"), 100, 40))
	if strings.Contains(got, "<div>") || !strings.Contains(got, "Grid") || !strings.Contains(got, "layout") {
		t.Fatalf("html preview:\n%s", got)
	}
}

func TestHTMLText(t *testing.T) {
	got := htmlText("<div><h3>Grid</h3><ul><li>one</li><li>two</li></ul><pre>a  b\nc</pre><p>x<br>y</p></div>")
	want := "Grid\n- one\n- two\na  b\nc\nx\ny"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
