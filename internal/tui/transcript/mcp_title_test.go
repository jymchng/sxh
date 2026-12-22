package transcript

import (
	"encoding/json"
	"testing"
)

// TestMCPTitleURLArgument: the daemon's JSON writes & as \u0026; the
// row of an MCP call shows the character, as Claude Code's.
func TestMCPTitleURLArgument(t *testing.T) {
	title, arg, ok := mcpTitle("mcp__osrv__complete_authentication", json.RawMessage(`{"callback_url":"http://localhost:1/callback?code=c\u0026state=s","n":3}`))
	if !ok || title != "osrv - complete_authentication (MCP)" || arg != `callback_url: "http://localhost:1/callback?code=c&state=s", n: 3` {
		t.Fatalf("%q %q %v", title, arg, ok)
	}
}
