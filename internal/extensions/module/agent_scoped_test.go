package extmodule

import (
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/hooks"
)

// AGENT-10: a subagent's mcpServers add its inline servers to its
// dynamic scope (names refer to servers it already has); its hooks join
// its view, Stop as SubagentStop; a preloaded skill starts with Claude
// Code's loading metadata.
func TestAgentScopedExtensions(t *testing.T) {
	got := withAgentServers(`{"mcpServers":{"a":{"command":"x"}}}`, `["github",{"db":{"command":"db-mcp"}},{"a":{"command":"other"}}]`)
	if got != `{"mcpServers":{"a":{"command":"x"},"db":{"command":"db-mcp"}}}` {
		t.Fatalf("merged servers %s", got)
	}
	if got := withAgentServers("", `["github"]`); got != "" {
		t.Fatalf("names only: %q", got)
	}
	snap := withAgentHooks(map[string]string{application.ConfigAgentHooks: `{"Stop":[{"hooks":[{"type":"command","command":"true"}]}]}`}, &snapshot{})
	if len(snap.hooks) != 1 || snap.hooks[0].Event != hooks.SubagentStop {
		t.Fatalf("agent hooks %+v", snap.hooks)
	}
	if got := skillLoadingMetadata("a<b"); got != "<command-message>a&lt;b</command-message>\n<command-name>a&lt;b</command-name>\n<skill-format>true</skill-format>" {
		t.Fatalf("metadata %q", got)
	}
}
