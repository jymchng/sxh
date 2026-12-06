package interactions

import (
	"encoding/json"
	"strings"
	"testing"
)

func f64(v float64) *float64 { return &v }

// TOOL-78: Claude Code's extended questions: validation texts, answers
// and the result the model reads.
func TestExtendedQuestions(t *testing.T) {
	bad := []struct {
		q    Question
		want string
	}{
		{Question{Question: "A?", Kind: "choice", Options: []Option{{Label: "x"}}}, `A choice question needs 2-4 options; use kind "text" for an open-ended question.`},
		{Question{Question: "A?", Kind: "text", Options: []Option{{Label: "x"}, {Label: "y"}}}, `A "text" question takes no options; remove them or omit kind to ask a choice question.`},
		{Question{Question: "A?", Kind: "text", MultiSelect: true}, `multiSelect applies only to choice questions, not "text".`},
		{Question{Question: "A?", Kind: "text", Unit: "px"}, `unit applies only to "number" questions.`},
		{Question{Question: "A?", Kind: "number", Min: f64(3), Max: f64(1)}, "A number question needs numeric min and max with min < max."},
		{Question{Question: "A?", Kind: "number", Min: f64(1), Max: f64(3), DefaultValue: f64(9)}, "defaultValue must lie within min..max."},
		{Question{Question: "A?", Options: []Option{{Label: "[No preference]"}, {Label: "y"}}}, `The label "[No preference]" is reserved for a skipped question.`},
	}
	for _, c := range bad {
		err := QuestionPayload{Questions: []Question{c.q}}.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.q, err, c.want)
		}
	}
	html := QuestionPayload{PreviewFormat: "html", Questions: []Question{{Question: "A?", Options: []Option{{Label: "x", Preview: "plain"}, {Label: "y"}}}}}
	if err := html.Validate(); err == nil || !strings.Contains(err.Error(), `preview must contain HTML (previewFormat is set to "html")`) {
		t.Fatalf("html: %v", err)
	}
	html.Questions[0].Options[0].Preview = "<html><div>x</div></html>"
	if err := html.Validate(); err == nil || !strings.Contains(err.Error(), "not a full document") {
		t.Fatalf("html doc: %v", err)
	}
	html.Questions[0].Options[0].Preview = "<div style=\"color:red\">x</div>"
	if err := html.Validate(); err != nil {
		t.Fatalf("html ok: %v", err)
	}

	p := QuestionPayload{Title: "Before I start", Questions: []Question{
		{Question: "Name?", Kind: "text", Placeholder: "my-app"},
		{Question: "How many?", Kind: "number", Min: f64(1), Max: f64(10), Unit: "slides"},
		{Question: "Style?", Options: []Option{{Label: "A"}, {Label: "B"}}},
	}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	parse := func(raw string) (QuestionAnswer, error) {
		a, _, err := ParseQuestionAnswer(p, json.RawMessage(raw))
		return a, err
	}
	if _, err := parse(`{"answers":{"Name?":"x","How many?":"11","Style?":"A"}}`); err == nil || !strings.Contains(err.Error(), "within 1..10") {
		t.Fatalf("out of range: %v", err)
	}
	a, err := parse(`{"answers":{"Name?":"calc","How many?":"4","Style?":"A"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := QuestionResult(p, a); got != `The user answered: "Name?"="calc", "How many?"="4", "Style?"="A". Read the answers carefully — they may request clarification, changes, or that you not proceed — and follow what they actually say.` {
		t.Fatalf("text answer: %s", got)
	}
	a, err = parse(`{"answers":{"How many?":"4","Style?":"[No preference]"},"annotations":{"Name?":{"unanswered":"skipped"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := QuestionResult(p, a); got != `The user answered: "How many?"="4". Read the answers carefully — they may request clarification, changes, or that you not proceed — and follow what they actually say. The user skipped question 1, question 3; a skip is not a yes.` {
		t.Fatalf("skips: %s", got)
	}
	n := QuestionPayload{Questions: []Question{{Question: "How many?", Kind: "number", Min: f64(1), Max: f64(10)}}}
	a, _, err = ParseQuestionAnswer(n, json.RawMessage(`{"answers":{"How many?":"7"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := QuestionResult(n, a); got != `Your questions have been answered: "How many?"="7". You can now continue with these answers in mind.` {
		t.Fatalf("number: %s", got)
	}
}
