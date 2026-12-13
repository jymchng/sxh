package application

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// TestStopHookTranscriptBudget: a Stop prompt hook's transcript is cut
// to half the evaluator's window as Claude Code 2.1.337 does (H2i): the
// most recent rounds that fit stay, and a first user message carries
// the "earlier messages omitted" note with the number left out.
func TestStopHookTranscriptBudget(t *testing.T) {
	text := func(role providers.Role, n int) providers.Message {
		return providers.Message{Role: role, Blocks: []providers.ContentBlock{providers.TextBlock{Text: strings.Repeat("x", n)}}}
	}
	var msgs []providers.Message
	for i := 0; i < 5; i++ { // five rounds of 100+100 tokens
		msgs = append(msgs, text(providers.RoleUser, 400), text(providers.RoleAssistant, 400))
	}
	// Within the budget: whole.
	if got := stopHookTranscript(msgs, 400, 1000, 0.5); len(got) != len(msgs) {
		t.Fatalf("a transcript within the budget was cut to %d", len(got))
	}
	// Over it: 500 tokens keep two rounds (400 tokens).
	got := stopHookTranscript(msgs, 900, 1000, 0.5)
	if len(got) != 5 {
		t.Fatalf("kept %d messages, want the note and two rounds", len(got))
	}
	note := got[0].Blocks[0].(providers.TextBlock).Text
	want := "[Earlier conversation truncated to fit the hook evaluator's context window — 6 earlier messages omitted. Evaluate the condition against the recent transcript below; if the required evidence may be in the omitted prefix, return {\"ok\": false, \"reason\": \"insufficient evidence in transcript\"}.]"
	if got[0].Role != providers.RoleUser || note != want {
		t.Fatalf("note = %q", note)
	}
	// The last round stays even when it alone is over the budget.
	if got := stopHookTranscript(msgs, 900, 100, 0.5); len(got) != 3 {
		t.Fatalf("kept %d messages, want the note and the last round", len(got))
	}
	// An unknown window is taken as 200,000 tokens.
	if got := stopHookTranscript(msgs, 90000, 0, 0.5); len(got) != len(msgs) {
		t.Fatalf("unknown window: cut to %d", len(got))
	}
}
