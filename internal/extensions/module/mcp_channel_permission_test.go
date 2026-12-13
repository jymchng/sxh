package extmodule

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestRelayRequestShapes: the request id is five letters of Claude
// Code's alphabet (a-z without "l"), and the input preview is Claude
// Code 2.1.337's "{ key: <JSON>, … }" with credentials masked and long
// values cut to their head and tail.
func TestRelayRequestShapes(t *testing.T) {
	for i := 0; i < 200; i++ {
		id := newRelayID()
		if len(id) != 5 || strings.Trim(id, relayIDAlphabet) != "" || relayIDHasBlocked(id) {
			t.Fatalf("id %q", id)
		}
	}
	if got := relayInputPreview(json.RawMessage(`{"command":"ls  -la\n/tmp","timeout":5}`)); got != `{ command: "ls -la\n/tmp", timeout: 5 }` {
		t.Errorf("preview = %s", got)
	}
	if got := relayInputPreview(json.RawMessage(`{"command":"curl -H 'Authorization: Bearer abcdefgh12345678' x"}`)); strings.Contains(got, "abcdefgh12345678") {
		t.Errorf("credential in preview: %s", got)
	}
	long := relayInputPreview(json.RawMessage(`{"content":"` + strings.Repeat("a", 5000) + `"}`))
	if !strings.Contains(long, "\n\u22EF 1502 code points elided \u22EF\n") {
		t.Errorf("long preview not elided: %d bytes", len(long))
	}
	if got := relayInputPreview(json.RawMessage(`"text"`)); got != `"text"` {
		t.Errorf("non-object = %s", got)
	}
	if got := relayDescription("Run  the\ncommand"); got != "Run the command" {
		t.Errorf("description = %q", got)
	}
}
