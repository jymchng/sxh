package anthropic

import (
	"slices"
	"strings"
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
	// Not for the models before 5.5 (Claude Code 2.1.358, live, parity
	// run autocompact and probes on seven models, OWN-122).
	for _, m := range []string{"claude-sonnet-4-6", "claude-opus-4-8", "claude-sonnet-5", "claude-haiku-4-5"} {
		g := f
		g.model = m
		if _, tail := requestBetas(providers.Request{Compaction: true}, g); slices.Contains(tail, betaFallbackCredit) {
			t.Errorf("%s: a compaction sends fallback-credit: %v", m, tail)
		}
	}
	f.anthropicHost = true
	if _, tail := requestBetas(providers.Request{Compaction: true}, f); slices.Contains(tail, betaFallbackCredit) {
		t.Errorf("fallback-credit sent to api.anthropic.com: %v", tail)
	}
}

// Claude Code 2.1.351's beta list to api.anthropic.com (parity harness
// plain/api.json and plain/api.stream-json, 2026-12-17), less
// claude-code-20250219 (owner decision 2026-12-10): the cyber
// verification beta (owner decision 2026-12-17) and
// mid-conversation-system-clear-at after advanced-tool-use, and
// cache-diagnosis last, after thinking-display-updates. A base URL
// taken as first party gets neither of the two host-only betas.
func TestAnthropicHostBetaOrder(t *testing.T) {
	f := wireFacts{
		model: "claude-opus-5-5", experimental: true, firstParty: true, anthropicHost: true, scopeBeta: true,
		interleaved: true, contextManagement: true, midConversation: true, perTurn: true, toolSearch: true, effort: true,
	}
	names := func(f wireFacts) string {
		head, tail := requestBetas(providers.Request{}, f)
		all := append(append(head, cacheBetas(providers.PromptCache{}, f)...), tail...)
		return strings.Join(append(all, lastBetas(f)...), ",")
	}
	cc := "claude-code-20250219,interleaved-thinking-2025-05-14,context-management-2025-06-27,prompt-caching-scope-2026-01-05,per-turn-control-2026-07-01,mid-conversation-tool-changes-2026-07-01,thinking-token-count-2026-05-13,advanced-tool-use-2025-11-20,mid-conversation-system-clear-at-2026-08-21,cyber-verification-status-2026-10-26,effort-2025-11-24,thinking-binding-controls-2026-08-01,cache-diagnosis-2026-04-07"
	if got, want := names(f), without(cc, betaClaudeCode); got != want {
		t.Errorf("api.anthropic.com -p json:\n got %s\nwant %s", got, want)
	}
	ccStream := "claude-code-20250219,interleaved-thinking-2025-05-14,context-management-2025-06-27,prompt-caching-scope-2026-01-05,per-turn-control-2026-07-01,mid-conversation-tool-changes-2026-07-01,thinking-token-count-2026-05-13,advanced-tool-use-2025-11-20,mid-conversation-system-clear-at-2026-08-21,cyber-verification-status-2026-10-26,effort-2025-11-24,thinking-binding-controls-2026-08-01,thinking-display-updates-2026-08-18,cache-diagnosis-2026-04-07"
	f.updates = true
	if got, want := names(f), without(ccStream, betaClaudeCode); got != want {
		t.Errorf("api.anthropic.com stream-json:\n got %s\nwant %s", got, want)
	}
	// _CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL on a local stub (probe of
	// 2.1.351, 2026-12-17).
	f.updates, f.anthropicHost = false, false
	probe := "claude-code-20250219,interleaved-thinking-2025-05-14,context-management-2025-06-27,prompt-caching-scope-2026-01-05,per-turn-control-2026-07-01,mid-conversation-tool-changes-2026-07-01,thinking-token-count-2026-05-13,advanced-tool-use-2025-11-20,effort-2025-11-24,thinking-binding-controls-2026-08-01,cache-diagnosis-2026-04-07"
	if got := names(f); got != probe {
		t.Errorf("assumed first party:\n got %s\nwant %s", got, probe)
	}
}

// Claude Code 2.1.351's title request sent again after a turn in auto
// mode carries dangerous-tool-use (probe 2026-12-17); the first one,
// before any model call, does not (the caller leaves AutoMode off).
func TestHelperDangerousToolUseInAutoMode(t *testing.T) {
	f := wireFacts{model: "claude-haiku-5-5", experimental: true}
	if _, tail := requestBetas(providers.Request{Helper: true, AutoMode: true}, f); !slices.Contains(tail, betaDangerousToolUse) {
		t.Errorf("auto mode side query: %v", tail)
	}
	if _, tail := requestBetas(providers.Request{Helper: true}, f); slices.Contains(tail, betaDangerousToolUse) {
		t.Errorf("side query outside auto mode: %v", tail)
	}
}

// Claude Code 2.1.353's /btw request in auto mode (live, capture
// docs/cc-parity/captures/cc-2.1.353/btw/cc-btw-request.json): the
// conversation's betas with fallback-credit and dangerous-tool-use, the
// safeguards field, and no afk-mode.
func TestSideQuestionBetas(t *testing.T) {
	f := wireFacts{model: "claude-opus-5-5", experimental: true, updates: true, effort: true, safeguards: true}
	req := providers.Request{Fork: true, AutoMode: true, Tools: []providers.ToolDef{{Name: "Read"}}}
	_, tail := requestBetas(req, f)
	if want := []string{betaFallbackCredit, betaDangerousToolUse, betaThinkingDisplayUpdates}; !slices.Equal(tail, want) {
		t.Errorf("side question tail = %v, want %v", tail, want)
	}
	req.Fork = false
	if _, tail := requestBetas(req, f); !slices.Contains(tail, betaAFKMode) || slices.Contains(tail, betaFallbackCredit) {
		t.Errorf("main request tail = %v", tail)
	}
	// A compaction's summary request in auto mode (2.1.358, live, parity
	// run autocompact/failed-tui): dangerous-tool-use with the
	// safeguards, and no afk-mode.
	f.model = "claude-sonnet-4-6"
	req.Compaction = true
	if _, tail := requestBetas(req, f); !slices.Equal(tail, []string{betaDangerousToolUse, betaThinkingDisplayUpdates}) {
		t.Errorf("summary request tail = %v", tail)
	}
}

// OWN-122 (third round): thinking-token-count is for models that think,
// and advanced-tool-use for a tool list that holds ToolSearch (Claude
// Code 2.1.358, live, parity runs oddcli/model-odd3, tools-list).
func TestBetasOfOldModelsAndNarrowToolLists(t *testing.T) {
	head, _ := requestBetas(providers.Request{}, wireFacts{model: "claude-3-5-sonnet-20241022", experimental: true})
	if strings.Join(head, ",") != betaClaudeCode {
		t.Errorf("claude-3-5-sonnet: %v", head)
	}
	head, _ = requestBetas(providers.Request{}, wireFacts{model: "claude-opus-4", experimental: true})
	if !slices.Contains(head, betaThinkingTokenCount) {
		t.Errorf("claude-opus-4: %v", head)
	}
	if offersToolSearch([]anthropicTool{{Name: "Bash"}, {Name: "DeferredToolPlaceholder"}, {Name: "Read"}}) {
		t.Error("a list without ToolSearch")
	}
	if !offersToolSearch([]anthropicTool{{Name: "Bash"}, {Name: "ToolSearch"}}) {
		t.Error("a list with ToolSearch")
	}
}
