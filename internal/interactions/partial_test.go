package interactions

import (
	"encoding/json"
	"testing"
)

// HEAD-45: an answer marked partial gives what was answered and no
// more, and the model reads Claude Code's text (2.1.358, live, probes
// qb to qi of round 7: the SDK host's "allow" with some answers, or
// none).
func TestPartialAnswer(t *testing.T) {
	p := QuestionPayload{Questions: []Question{
		{Question: "Which color?", Header: "Color", Options: []Option{{Label: "Red", Preview: "RED PREVIEW"}, {Label: "Blue"}}},
		{Question: "Which sizes?", Header: "Size", MultiSelect: true, Options: []Option{{Label: "S"}, {Label: "L"}}},
		{Question: "Which shape?", Header: "Shape", Options: []Option{{Label: "Round"}, {Label: "Square"}}},
	}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	const careful = ". Read the answers carefully \u2014 they may request clarification, changes, or that you not proceed \u2014 and follow what they actually say."
	for _, c := range []struct{ raw, want string }{
		{`{"answers":{},"partial":true}`, "The user did not answer the questions."},
		{`{"partial":true}`, "The user did not answer the questions."},
		{`{"answers":{"Which color?":"Blue","Which shape?":{"other":"my own"}},"annotations":{"Which color?":{"notes":"a note"}},"partial":true}`,
			`The user answered: "Which color?"="Blue" notes: a note, "Which shape?"="my own"` + careful},
		{`{"answers":{"Which color?":"Red","Which sizes?":["S"]},"annotations":{"Which color?":{"preview":"RED PREVIEW","notes":"n1"},"Which shape?":{"notes":"only a note"}},"partial":true}`,
			`The user answered: "Which color?"="Red" selected preview:` + "\nRED PREVIEW" + ` notes: n1, "Which sizes?"="S", "Which shape?"=(no option selected) notes: only a note` + careful},
		{`{"answers":{"Which color?":"Blue","Which sizes?":{"other":"S, other size"},"Which shape?":[]},"partial":true}`,
			`The user answered: "Which color?"="Blue", "Which sizes?"="S, other size"` + careful},
		{`{"answers":{"Which sizes?":{"labels":["S","L"],"other":"hi"}},"partial":true}`,
			`The user answered: "Which sizes?"="S, L, hi"` + careful},
		{`{"answers":{"Which color?":"Blue"},"partial":true}`,
			`Your questions have been answered: "Which color?"="Blue". You can now continue with these answers in mind.`},
	} {
		a, norm, err := ParseQuestionAnswer(p, json.RawMessage(c.raw))
		if err != nil {
			t.Fatalf("%s: %v", c.raw, err)
		}
		var back QuestionAnswer
		if err := json.Unmarshal(norm, &back); err != nil || !back.Partial {
			t.Errorf("%s: normalised %s lost the mark (%v)", c.raw, norm, err)
		}
		if got := QuestionResult(p, a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.raw, got, c.want)
		}
	}
	// What is given is still checked, and without the mark a partial
	// answer is refused.
	for _, raw := range []string{
		`{"answers":{"Which color?":"Green"},"partial":true}`,
		`{"answers":{"Which hat?":"Blue"},"partial":true}`,
		`{"answers":{"Which color?":"Blue"}}`,
		`{"answers":{"Which color?":"Blue","Which sizes?":[],"Which shape?":"Round"}}`,
	} {
		if _, _, err := ParseQuestionAnswer(p, json.RawMessage(raw)); err == nil {
			t.Errorf("%s: accepted", raw)
		}
	}
}
