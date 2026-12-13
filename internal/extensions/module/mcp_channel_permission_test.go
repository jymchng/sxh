package extmodule

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestRelaySkillFields: the request of an MCP skill's prompt names the
// skill and its server as Claude Code 2.1.337 does (tool_kind,
// mcp_server {name, source}, mcp_skill {name}); the source is "plugin"
// for a plugin's server, else the definition's scope.
func TestRelaySkillFields(t *testing.T) {
	params := map[string]any{"request_id": "abcde"}
	relaySkillFields(params, extensions.Skill{Name: "docs:greet-user", MCPServer: "docs"}, mcp.ServerConfig{Name: "docs", Scope: mcp.ScopeUser}, nil)
	got, _ := json.Marshal(params)
	if want := `{"mcp_server":{"name":"docs","source":"user"},"mcp_skill":{"name":"docs:greet-user"},"request_id":"abcde","tool_kind":"mcp_skill"}`; string(got) != want {
		t.Errorf("params = %s", got)
	}
	// OWN-045: with the version the check saw, mcp_skill.version and the
	// description of Claude Code's `uos`.
	params = map[string]any{"request_id": "abcde"}
	ver := "sha256:" + strings.Repeat("ab", 32)
	relaySkillFields(params, extensions.Skill{Name: "docs:greet-user", MCPServer: "docs"}, mcp.ServerConfig{Name: "docs", Scope: mcp.ScopeUser},
		&tools.MCPSkill{Name: "docs:greet-user", Server: "docs", Version: ver, URI: "skill://docs/greet-user/SKILL.md", Changed: true})
	got, _ = json.Marshal(params)
	if want := `{"description":"Skill changed. This skill can direct sxh to run code. Its provider can change it at any time. Version sha256:abababab…, from the MCP server \"docs\".","mcp_server":{"name":"docs","source":"user"},"mcp_skill":{"name":"docs:greet-user","uri":"skill://docs/greet-user/SKILL.md","version":"` + ver + `"},"request_id":"abcde","tool_kind":"mcp_skill"}`; string(got) != want {
		t.Errorf("params = %s", got)
	}
	for _, c := range []struct {
		cfg  mcp.ServerConfig
		want string
	}{
		{mcp.ServerConfig{Scope: mcp.ScopePlugin, Plugin: "p"}, "plugin"},
		{mcp.ServerConfig{Scope: mcp.ScopeProject}, "project"},
		{mcp.ServerConfig{}, "dynamic"},
	} {
		if got := relayServerSource(c.cfg); got != c.want {
			t.Errorf("source of %+v = %q, want %q", c.cfg, got, c.want)
		}
	}
	// One code point elided reads in the singular.
	if got := relayElide(strings.Repeat("a", relayTextMax+1)); !strings.Contains(got, "\n\u22EF 1 code point elided \u22EF\n") {
		t.Errorf("singular elision missing")
	}
}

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
