package extmodule

import (
	"encoding/json"
	"testing"
)

// D352-43 (Claude Code 2.1.352; live on 2.1.353): a field of a hook's
// updatedInput that a built-in tool does not have is left out, so the
// call is not refused.
func TestKnownInputFields(t *testing.T) {
	closed := json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"timeout":{"type":"number"}},"additionalProperties":false}`)
	open := json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"}}}`)
	in := json.RawMessage(`{"command":"echo hi","extraField":"x","timeout":5000}`)
	if got := string(knownInputFields("Bash", closed, in)); got != `{"command":"echo hi","timeout":5000}` {
		t.Errorf("built-in tool: %s", got)
	}
	same := json.RawMessage(`{"command":"echo hi"}`)
	if got := string(knownInputFields("Bash", closed, same)); got != string(same) {
		t.Errorf("nothing to drop: %s", got)
	}
	if got := string(knownInputFields("mcp__srv__run", closed, in)); got != string(in) {
		t.Errorf("MCP tool: %s", got)
	}
	if got := string(knownInputFields("Custom", open, in)); got != string(in) {
		t.Errorf("a schema that takes other fields: %s", got)
	}
}
