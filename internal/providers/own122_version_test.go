package providers

import "testing"

// OWN-122: a Claude model whose version the table does not have is a
// model Claude Code does not know (2.1.358, live, parity run
// oddcli2/model-unknown-claude: --model claude-opus-5-7 sends
// max_tokens 32000; sxh sent claude-opus-5's 64000).
func TestUnknownClaudeVersionHasTheAssumedLimit(t *testing.T) {
	if lim := ModelOutputLimit("claude-opus-5-7", 0); lim.Default != AssumedMaxOutput || !lim.Assumed {
		t.Errorf("claude-opus-5-7: %+v", lim)
	}
	for model, want := range map[string]string{
		"claude-opus-5-7":            "",
		"claude-sonnet-5-9[1m]":      "",
		"claude-opus-5-6":            "claude-opus-5-6",
		"claude-opus-5-20260101":     "claude-opus-5",
		"claude-opus-5-6-20261101":   "claude-opus-5-6",
		"us.anthropic.claude-opus-5": "claude-opus-5",
		"claude-opus-5@20260101":     "claude-opus-5",
		"claude-sonnet-4-5-20250929": "claude-sonnet-4-5",
	} {
		if got := ClaudeModelID(model); got != want {
			t.Errorf("ClaudeModelID(%q) = %q, want %q", model, got, want)
		}
	}
}
