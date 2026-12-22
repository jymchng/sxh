package providers

import (
	"encoding/json"
	"strings"
	"testing"
)

// OWN-106 (D354-24): the API error text of a refused response.
func TestRefusalText(t *testing.T) {
	for _, c := range refusalTexts {
		got := RefusalText(c.model, c.name, "req_stub", RefusalInfo{StopDetails: StopDetails{Category: c.category}, MessageID: "msg_1"})
		if got != c.text {
			t.Errorf("%s %q:\n got %q\nwant %q", c.model, c.category, got, c.text)
		}
	}
}

// At the terminal the text names what a person can do there (captures
// refusal-tui.txt).
func TestRefusalTextInteractive(t *testing.T) {
	for _, c := range []struct {
		model, category string
		feedback        bool
		want            []string
	}{
		{"claude-opus-5-5", "", false, []string{"\n\nDouble press esc to edit your last message, or try a different model with /model.\n\nYou can learn more: https://support.claude.com/en/articles/8106465"}},
		{"claude-opus-5-5", "", true, []string{"\n\nSend feedback with /feedback or learn more: https://support.claude.com/en/articles/8106465"}},
		{"claude-opus-5-5", "reasoning_extraction", false, []string{"\n\nDouble press esc and rewind to before that request, or later messages can be flagged too. Then:\n- To save the conversation to a file, run /export.\n- To hand off", "\n\nYou can learn more: https://code.claude.com/"}},
		{"claude-haiku-4-5", "", false, []string{"to continue.\n\nLearn more: https://www.anthropic.com/legal/aup"}},
		{"claude-haiku-4-5", "", true, []string{"to continue.\n\nSend feedback with /feedback or learn more: https://www.anthropic.com/legal/aup"}},
		{"claude-haiku-4-5", "cyber", true, []string{"cybersecurity work. Send feedback with /feedback or learn more: https://support.claude.com/"}},
	} {
		got := RefusalText(c.model, "X", "", RefusalInfo{StopDetails: StopDetails{Category: c.category}, Interactive: true, Feedback: c.feedback})
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s %q: %q lacks %q", c.model, c.category, got, w)
			}
		}
	}
}

func TestDescribeRefusal(t *testing.T) {
	err := NewRefusalError("anthropic", "claude-opus-5-5", Message{ID: "msg_1", RequestID: "req_1",
		StopDetails: json.RawMessage(`{"type":"refusal","category":"bio","explanation":"why"}`)}, RefusalInfo{})
	m, ok := DescribeAPIError(err)
	if !ok || m.Error != "invalid_request" || m.APIError != APIErrorRefusal || m.RequestID != "req_1" || m.Status != 0 ||
		m.Refusal == nil || m.Refusal.Category != "bio" || m.Refusal.Explanation != "why" || err.Retryable {
		t.Fatalf("%+v %v", m, ok)
	}
}
