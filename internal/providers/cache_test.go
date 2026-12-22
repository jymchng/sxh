package providers

import (
	"testing"
)

func envOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

// The prompt cache decisions of Claude Code 2.1.337 (bundle: Dme, _6n,
// mWe, qye; docs/cc-parity/prompt-caching.md).
func TestCacheEnvResolve(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		set  CacheEnv
		q    CacheQuery
		want PromptCache
	}{
		{"default: on, five minutes", nil, CacheEnv{}, CacheQuery{Model: "claude-opus-5-5", Main: true},
			PromptCache{On: true, TTL: "5m"}},
		{"DISABLE_PROMPT_CACHING", map[string]string{"DISABLE_PROMPT_CACHING": "1"}, CacheEnv{}, CacheQuery{Model: "x", Main: true},
			PromptCache{}},
		{"DISABLE_PROMPT_CACHING=0 is not set", map[string]string{"DISABLE_PROMPT_CACHING": "0"}, CacheEnv{}, CacheQuery{Model: "x", Main: true},
			PromptCache{On: true, TTL: "5m"}},
		{"_SONNET names Claude Code's sonnet default", map[string]string{"DISABLE_PROMPT_CACHING_SONNET": "true"}, CacheEnv{},
			CacheQuery{Model: "claude-sonnet-5-6-20260101", Main: true}, PromptCache{}},
		{"_OPUS names Claude Code's opus default", map[string]string{"DISABLE_PROMPT_CACHING_OPUS": "true"}, CacheEnv{},
			CacheQuery{Model: "claude-opus-5-6", Main: true}, PromptCache{}},
		{"_OPUS spares Opus 5.5", map[string]string{"DISABLE_PROMPT_CACHING_OPUS": "true"}, CacheEnv{},
			CacheQuery{Model: "claude-opus-5-5", Main: true}, PromptCache{On: true, TTL: "5m"}},
		{"_HAIKU names Claude Code's haiku default", map[string]string{"DISABLE_PROMPT_CACHING_HAIKU": "true"}, CacheEnv{},
			CacheQuery{Model: "claude-haiku-5-5", Main: true}, PromptCache{}},
		{"_SONNET spares another sonnet", map[string]string{"DISABLE_PROMPT_CACHING_SONNET": "true"}, CacheEnv{},
			CacheQuery{Model: "claude-sonnet-4-5", Main: true}, PromptCache{On: true, TTL: "5m"}},
		{"_OPUS follows ANTHROPIC_DEFAULT_OPUS_MODEL", map[string]string{"DISABLE_PROMPT_CACHING_OPUS": "1", "ANTHROPIC_DEFAULT_OPUS_MODEL": "my-opus"}, CacheEnv{},
			CacheQuery{Model: "my-opus", Main: true}, PromptCache{}},
		{"_FABLE: any claude-fable-", map[string]string{"DISABLE_PROMPT_CACHING_FABLE": "1"}, CacheEnv{},
			CacheQuery{Model: "claude-fable-5-1", Main: true}, PromptCache{}},
		{"_MYTHOS: any claude-mythos-", map[string]string{"DISABLE_PROMPT_CACHING_MYTHOS": "1"}, CacheEnv{},
			CacheQuery{Model: "claude-mythos-5", Main: true}, PromptCache{}},
		{"_HAIKU: the small fast model", map[string]string{"DISABLE_PROMPT_CACHING_HAIKU": "1", "ANTHROPIC_SMALL_FAST_MODEL": "fast-1"}, CacheEnv{},
			CacheQuery{Model: "fast-1", MainModel: "big", Main: true}, PromptCache{}},
		{"_HAIKU spares the small fast model as the main model", map[string]string{"DISABLE_PROMPT_CACHING_HAIKU": "1", "ANTHROPIC_SMALL_FAST_MODEL": "fast-1"}, CacheEnv{},
			CacheQuery{Model: "fast-1", MainModel: "fast-1", Main: true}, PromptCache{On: true, TTL: "5m"}},
		{"ENABLE_PROMPT_CACHING_1H", map[string]string{"ENABLE_PROMPT_CACHING_1H": "1"}, CacheEnv{}, CacheQuery{Main: true},
			PromptCache{On: true, TTL: "1h"}},
		{"FORCE_PROMPT_CACHING_5M wins", map[string]string{"ENABLE_PROMPT_CACHING_1H": "1", "FORCE_PROMPT_CACHING_5M": "1", "CLAUDE_CODE_PROMPT_CACHE_TTL": "1h"},
			CacheEnv{SettingTTL: "1h"}, CacheQuery{Main: true}, PromptCache{On: true, TTL: "5m"}},
		{"main variable over setting", map[string]string{"CLAUDE_CODE_PROMPT_CACHE_TTL": "1h"}, CacheEnv{SettingTTL: "5m"},
			CacheQuery{Main: true}, PromptCache{On: true, TTL: "1h"}},
		{"main setting", nil, CacheEnv{SettingTTL: "1h", SubagentSettingTTL: "5m"}, CacheQuery{Main: true},
			PromptCache{On: true, TTL: "1h"}},
		{"subagent ignores the main variable and setting", map[string]string{"CLAUDE_CODE_PROMPT_CACHE_TTL": "1h"}, CacheEnv{SettingTTL: "1h"},
			CacheQuery{}, PromptCache{On: true, TTL: "5m"}},
		{"subagent variable", map[string]string{"CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL": "1h"}, CacheEnv{}, CacheQuery{},
			PromptCache{On: true, TTL: "1h"}},
		{"subagent setting over agent cacheTtl", nil, CacheEnv{SubagentSettingTTL: "5m"}, CacheQuery{AgentTTL: "1h"},
			PromptCache{On: true, TTL: "5m"}},
		{"agent cacheTtl over ENABLE_PROMPT_CACHING_1H", map[string]string{"ENABLE_PROMPT_CACHING_1H": "1"}, CacheEnv{}, CacheQuery{AgentTTL: "5m"},
			PromptCache{On: true, TTL: "5m"}},
		{"an invalid lifetime is ignored", map[string]string{"CLAUDE_CODE_PROMPT_CACHE_TTL": "2h"}, CacheEnv{}, CacheQuery{Main: true},
			PromptCache{On: true, TTL: "5m"}},
		{"messages at five minutes", map[string]string{"ENABLE_PROMPT_CACHING_1H": "1", "CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL": "5m"}, CacheEnv{},
			CacheQuery{Main: true}, PromptCache{On: true, TTL: "1h", MessagesTTL: "5m"}},
		{"experimental betas disabled", map[string]string{"CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS": "1"}, CacheEnv{}, CacheQuery{Main: true, SkipWrite: true},
			PromptCache{On: true, TTL: "5m", NoBetas: true, SkipWrite: true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := c.set
			e.Lookup = envOf(c.env)
			if got := e.Resolve(c.q); got != c.want {
				t.Fatalf("Resolve = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestPromptCacheTTLs(t *testing.T) {
	pc := PromptCache{On: true, TTL: "1h", MessagesTTL: "5m"}
	if pc.SystemTTL() != "1h" || pc.MessageTTL() != "" {
		t.Fatalf("ttl = %q %q", pc.SystemTTL(), pc.MessageTTL())
	}
	pc = PromptCache{On: true, TTL: "5m"}
	if pc.SystemTTL() != "" || pc.MessageTTL() != "" {
		t.Fatalf("5m ttl = %q %q", pc.SystemTTL(), pc.MessageTTL())
	}
}

func TestIdentityBlocks(t *testing.T) {
	got := IdentityBlocks("You are sxh.\nWorkspace root: /w\n")
	if len(got) != 2 || got[0].Text != "You are sxh." || got[1].Text != "\nWorkspace root: /w\n" || !got[0].Cache || !got[1].Cache {
		t.Fatalf("blocks = %+v", got)
	}
	if JoinSystem(got) != "You are sxh.\nWorkspace root: /w\n" {
		t.Fatal("blocks do not add up to the prompt")
	}
	if got := IdentityBlocks("one line\n"); len(got) != 1 {
		t.Fatalf("one line = %+v", got)
	}
	if IdentityBlocks("") != nil {
		t.Fatal("empty prompt has blocks")
	}
}

// A subagent's second system block has no newline at its start (Claude
// Code 2.1.351, parity harness guide.tui sub#1); the blocks still add up
// to the prompt and the newline between them is never sent.
func TestSubagentBlocks(t *testing.T) {
	const system = "You are sxh.\nYou are the Claude guide agent.\n\nNotes"
	got := SubagentBlocks("You are sxh.", "You are the Claude guide agent.\n\nNotes")
	if JoinSystem(got) != system {
		t.Fatalf("blocks add up to %q", JoinSystem(got))
	}
	sent := SystemBreakpoints(Request{System: system, SystemBlocks: got, Cache: PromptCache{On: true}}, LayoutPlain)
	if len(sent) != 2 || sent[0].Text != "You are sxh." || sent[1].Text != "You are the Claude guide agent.\n\nNotes" || !sent[0].Mark || !sent[1].Mark {
		t.Fatalf("sent = %+v", sent)
	}
	if got := SubagentBlocks("", "only"); len(got) != 1 || got[0].Text != "only" {
		t.Fatalf("no identity = %+v", got)
	}
}

// Cache writes with the one-hour lifetime cost twice the input price,
// five-minute ones 1.25 times, reads a tenth (the factors anthropic
// providers default to, usage.pricing).
func TestCostMicroUSD1h(t *testing.T) {
	p := Pricing{InputPerMTok: 10, OutputPerMTok: 50, CacheReadPerMTok: 1, CacheWritePerMTok: 12.5, CacheWrite1hPerMTok: 20}
	// 1M read = $1, 1M 5m write = $12.5, 1M 1h write = $20.
	got := p.CostMicroUSD1h(0, 0, 1_000_000, 2_000_000, 1_000_000)
	if want := int64(33_500_000); got != want {
		t.Fatalf("cost = %d, want %d", got, want)
	}
	if got := p.Cost(Usage{CacheWriteTokens: 1_000_000, CacheWrite1hTokens: 1_000_000}); got != 20_000_000 {
		t.Fatalf("Cost = %d", got)
	}
}
