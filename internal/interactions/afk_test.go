package interactions

import (
	"encoding/json"
	"strings"
	"testing"
)

// TOOL-80: an answer marked afk_timeout_ms (the client's dialog continued
// by itself) may be partial or empty, and the model reads Claude Code's
// text (2.1.337, function G and mapToolResultToToolResultBlockParam).
func TestAFKTimeoutAnswer(t *testing.T) {
	p := QuestionPayload{Questions: []Question{
		{Question: "Which colour do you prefer?", Header: "Colour", Options: []Option{{Label: "Red"}, {Label: "Blue", Preview: "blue box"}}},
		{Question: "Which sizes?", Header: "Size", MultiSelect: true, Options: []Option{{Label: "Small"}, {Label: "Large"}}},
	}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	const noResponse = "No response after 15s \u2014 the user may be away from keyboard. Proceed using your best judgment based on the context so far; you can re-ask this question later if it's still relevant."
	cases := []struct {
		raw, norm, want string
	}{
		{`{"answers":{},"afk_timeout_ms":15000}`, `{"answers":{},"afk_timeout_ms":15000}`, noResponse},
		{`{"afk_timeout_ms":15000}`, `{"answers":{},"afk_timeout_ms":15000}`, noResponse},
		{`{"answers":{"Which colour do you prefer?":"Blue"},"afk_timeout_ms":15000}`, `{"answers":{"Which colour do you prefer?":"Blue"},"afk_timeout_ms":15000}`,
			noResponse + "\n\n" + `Before going idle the user had selected: "Which colour do you prefer?"="Blue".`},
		{`{"answers":{"Which colour do you prefer?":"Blue","Which sizes?":["Small","Large"]},"annotations":{"Which colour do you prefer?":{"preview":"blue box","notes":"dark one"}},"afk_timeout_ms":15400}`, "",
			noResponse + "\n\n" + `Before going idle the user had selected: "Which colour do you prefer?"="Blue" selected preview:` + "\nblue box notes: dark one, " + `"Which sizes?"="Small, Large".`},
		// Claude Code rounds to the nearest second.
		{`{"answers":{},"afk_timeout_ms":60000}`, "", strings.Replace(noResponse, "15s", "60s", 1)},
		{`{"answers":{},"afk_timeout_ms":1500}`, "", strings.Replace(noResponse, "15s", "2s", 1)},
	}
	for _, c := range cases {
		a, norm, err := ParseQuestionAnswer(p, json.RawMessage(c.raw))
		if err != nil {
			t.Fatalf("%s: %v", c.raw, err)
		}
		if c.norm != "" && string(norm) != c.norm {
			t.Errorf("%s: normalised %s, want %s", c.raw, norm, c.norm)
		}
		if got := QuestionResult(p, a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.raw, got, c.want)
		}
	}
	for _, raw := range []string{
		`{"answers":{}}`, // nobody answered and no marker
		`{"answers":{"Which colour do you prefer?":"Blue"}}`,                              // partial without the marker
		`{"answers":{},"afk_timeout_ms":-1}`,                                              // not a duration
		`{"answers":{},"afk_timeout_ms":2147483648}`,                                      // out of range
		`{"answers":{"Which colour do you prefer?":"Green"},"afk_timeout_ms":15000}`,      // a selected answer is still checked
		`{"answers":{"Which colour do you prefer?":["Red","Blue"]},"afk_timeout_ms":900}`, // single-select
	} {
		if _, _, err := ParseQuestionAnswer(p, json.RawMessage(raw)); err == nil {
			t.Errorf("%s: accepted", raw)
		}
	}
}
