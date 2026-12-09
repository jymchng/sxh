package anthropic

import (
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Owner's report (2026-12-09): with claude-code-20250219, Anthropic's API
// refused an API key's requests with "Your credit balance is too low";
// the same request without it was accepted. sxh omits it toward
// api.anthropic.com and keeps Claude Code's list for other base URLs.
func TestClaudeCodeBetaNotSentToAnthropicHost(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://api.anthropic.com", false},
		{"https://API.anthropic.com/", false},
		{"http://localhost:4000", true},
		{"https://gateway.example.com/anthropic", true},
	} {
		head, _ := requestBetas(providers.Request{}, wireFacts{model: "claude-haiku-4-5", experimental: true, anthropicHost: anthropicHost(tc.url)})
		if got := slices.Contains(head, betaClaudeCode); got != tc.want {
			t.Errorf("%s: claude-code beta sent = %v, want %v (%v)", tc.url, got, tc.want, head)
		}
	}
}
