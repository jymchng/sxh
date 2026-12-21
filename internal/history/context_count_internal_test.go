package history

import "testing"

// Claude Code 2.1.351 (parity run slash/context-json): a count whose
// tools lack SendMessage renders the Agent and ListAgents texts that say
// no message can be sent from here.
func TestCountTextsWithoutSendMessage(t *testing.T) {
	agent := "x\n" + agentContinueLine + "\ny"
	if got := withoutSendMessage("Agent", agent); got != "x\n"+agentNoContinueLine+"\ny" {
		t.Fatalf("Agent: %q", got)
	}
	if got := withoutSendMessage("ListAgents", "Lists agents you can SendMessage to — in-process subagents"); got != listAgentsNoSendMessage {
		t.Fatalf("ListAgents: %q", got)
	}
	if got := withoutSendMessage("Read", "r"); got != "r" {
		t.Fatalf("Read: %q", got)
	}
}

// Claude Code 2.1.353's last /context count of an empty conversation
// (parity run slash/context): the deferred tools' names, sorted, then
// each agent type's name and description, a line each.
func TestListingText(t *testing.T) {
	got := listingText([]string{"WebFetch", "CronCreate"}, [][2]string{{"claude", "Catch-all."}, {"Explore", "Read-only search agent."}})
	if want := "CronCreate\nWebFetch\nclaude\nCatch-all.\nExplore\nRead-only search agent."; got != want {
		t.Fatalf("listing = %q, want %q", got, want)
	}
	if got := listingText(nil, nil); got != "" {
		t.Fatalf("empty listing = %q", got)
	}
}
