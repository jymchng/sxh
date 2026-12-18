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
