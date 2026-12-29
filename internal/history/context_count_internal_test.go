package history

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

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

// Before a session's first request the count renders the loaded tools
// without SendMessage; once a request has gone out it has the texts that
// request had (Claude Code 2.1.358, live: /context as the first prompt
// against parity run sdk/context.sdk, whose count follows a turn).
func TestCountTextsFollowTheFirstRequest(t *testing.T) {
	agent := "x\n" + agentContinueLine + "\ny"
	defs := func(extra ...providers.ToolDef) []providers.ToolDef {
		return append([]providers.ToolDef{{Name: "Agent", Description: agent}, {Name: "ListAgents", Description: "Lists agents you can SendMessage to — rows"}}, extra...)
	}
	first := defs()
	countTexts(first, false)
	if first[0].Description != "x\n"+agentNoContinueLine+"\ny" || first[1].Description != listAgentsNoSendMessage {
		t.Errorf("before the first request: %+v", first)
	}
	later := defs()
	countTexts(later, true)
	if later[0].Description != agent || later[1].Description != "Lists agents you can SendMessage to — rows" {
		t.Errorf("after a request the texts are the ones sent: %+v", later)
	}
	loaded := defs(providers.ToolDef{Name: "SendMessage"})
	countTexts(loaded, false)
	if loaded[0].Description != agent {
		t.Errorf("with SendMessage loaded: %q", loaded[0].Description)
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
