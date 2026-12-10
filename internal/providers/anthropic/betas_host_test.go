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

// Claude Code 2.1.339's compaction request carries fallback-credit
// before thinking-display-updates (parity harness compact/*,
// 2026-12-10); no other request does, and sxh never sends it to
// api.anthropic.com.
func TestCompactionFallbackCredit(t *testing.T) {
	f := wireFacts{model: "claude-opus-5-5", experimental: true, updates: true, effort: true}
	_, tail := requestBetas(providers.Request{Compaction: true}, f)
	if want := []string{betaFallbackCredit, betaThinkingDisplayUpdates}; !slices.Equal(tail, want) {
		t.Errorf("compaction tail = %v, want %v", tail, want)
	}
	if _, tail := requestBetas(providers.Request{}, f); slices.Contains(tail, betaFallbackCredit) {
		t.Errorf("a main request sends fallback-credit: %v", tail)
	}
	f.anthropicHost = true
	if _, tail := requestBetas(providers.Request{Compaction: true}, f); slices.Contains(tail, betaFallbackCredit) {
		t.Errorf("fallback-credit sent to api.anthropic.com: %v", tail)
	}
}
