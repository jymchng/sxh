package extmodule

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp"
)

// The _meta keys a mod's $.mcp.call is not given are those Claude Code
// 2.1.353 withholds (live probe,
// docs/cc-parity/captures/cc-2.1.353/mods-mcp-call/meta-keys.md): the
// prefixes `anthropic/`, `claude/`, `claudecode/`, `com.anthropic/`,
// exactly; no domain form, no other spelling.
func TestModsMCPCallMetaKeysWithheld(t *testing.T) {
	t.Parallel()
	withheld := []string{
		"anthropic/maxResultSizeChars", "anthropic/x", "claude/x", "claudecode/x", "claudecode/toolUseId",
		"com.anthropic/x", "anthropic/", "claude/", "anthropic/a/b", "com.anthropic/", "com.anthropic/a/b",
	}
	given := []string{
		"anthropic.com/x", "claude.ai/x", "claude.com/x", "claude-code/x", "claude_code/x", "ai.claude/x",
		"api.anthropic.com/x", "sub.anthropic.com/x", "sub.claude.ai/x", "anthropicX/x", "Anthropic/x", "CLAUDE/x",
		"Com.Anthropic/x", "anthropic", "claude", "claudecode", "com.anthropic", "claude.ai", "anthropic-x", "claude.x",
		"anthropic:x", "x/anthropic/y", "notanthropic/x", "com.claude/x", "ai.anthropic/x", "com.anthropic.claude/x",
		"com.anthropic.claudecode/x", "com.claudecode/x", "anthropic.claude/x", "io.anthropic/x", "claudeai/x",
		"claude-ai/x", "org.anthropic/x", "dev.claude/x", "tengu/x", "cc/x", "sdk/x", "mcp/x",
		"modelcontextprotocol.io/x", "io.modelcontextprotocol/related-task", "ui", "ui/resourceUri",
		"openai/outputTemplate", "progressToken", "plain", "acme.dev/x",
	}
	for _, k := range withheld {
		if !engineMetaKey(k) {
			t.Errorf("%q is given to the mod; Claude Code withholds it", k)
		}
	}
	for _, k := range given {
		if engineMetaKey(k) {
			t.Errorf("%q is withheld; Claude Code gives it to the mod", k)
		}
	}

	res := mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: "ran"}}, Meta: map[string]json.RawMessage{}}
	for _, k := range append(append([]string{}, withheld...), given...) {
		res.Meta[k] = json.RawMessage(`1`)
	}
	meta, _ := mcpWholeResult(res)["_meta"].(map[string]any)
	if len(meta) != len(given) {
		t.Fatalf("_meta has %d keys, want the %d given ones", len(meta), len(given))
	}
	for _, k := range given {
		if _, ok := meta[k]; !ok {
			t.Errorf("_meta lacks %q", k)
		}
	}
	// Only withheld keys: no _meta at all.
	if _, ok := mcpWholeResult(mcp.CallResult{Meta: map[string]json.RawMessage{"com.anthropic/x": json.RawMessage(`1`)}})["_meta"]; ok {
		t.Fatal("_meta of withheld keys only is present")
	}
}
