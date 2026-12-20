package interactions

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func askPayload(question, header, label, description string) QuestionPayload {
	return QuestionPayload{Questions: []Question{{Question: question, Header: header, Options: []Option{
		{Label: label, Description: description}, {Label: "Other one", Description: "d"},
	}}}}
}

// S353-08: Claude Code 2.1.353's length limits of AskUserQuestion, in
// UTF-16 units: question, label and description 2000, header 48.
func TestQuestionLengthLimits(t *testing.T) {
	x := func(n int) string { return strings.Repeat("x", n) }
	cases := []struct {
		name string
		p    QuestionPayload
		long bool
	}{
		{"header 48", askPayload("Which?", x(48), "A", "d"), false},
		{"header 49", askPayload("Which?", x(49), "A", "d"), true},
		{"header 25 é (50 bytes)", askPayload("Which?", strings.Repeat("é", 25), "A", "d"), false},
		{"header 49 é", askPayload("Which?", strings.Repeat("é", 49), "A", "d"), true},
		{"header 24 emoji (48 units)", askPayload("Which?", strings.Repeat("😀", 24), "A", "d"), false},
		{"header 25 emoji (50 units)", askPayload("Which?", strings.Repeat("😀", 25), "A", "d"), true},
		{"question 2000 é", askPayload(strings.Repeat("é", 2000), "H", "A", "d"), false},
		{"question 2001", askPayload(x(2001), "H", "A", "d"), true},
		{"label 2000", askPayload("Which?", "H", x(2000), "d"), false},
		{"label 2001", askPayload("Which?", "H", x(2001), "d"), true},
		{"description 2000", askPayload("Which?", "H", "A", x(2000)), false},
		{"description 2001", askPayload("Which?", "H", "A", x(2001)), true},
	}
	for _, c := range cases {
		err := c.p.Validate()
		if got := errors.Is(err, ErrTooLong); got != c.long || (!c.long && err != nil) {
			t.Errorf("%s: err = %v, want too long = %v", c.name, err, c.long)
		}
	}
	if QuestionTooLong != "InputValidationError: A question, label or description (about 2,000 characters at most) or a header (a few words) is too long to show whole, so the user was not shown the question. Shorten it and ask again." {
		t.Error(QuestionTooLong)
	}
}

// A question dialog cancelled with ReasonNotAnswered (the call was
// allowed where nobody answers) gives Claude Code's result, which is
// not an error.
func TestQuestionNotAnsweredResult(t *testing.T) {
	m := &Module{}
	res := m.questionDeclined(context.Background(), "", QuestionPayload{}, Outcome{By: "tool:mcp__perm__ask", Note: ReasonNotAnswered}, map[string]any{})
	if res.IsError || res.Output != "The user did not answer the questions." {
		t.Fatalf("result = %+v", res)
	}
}
