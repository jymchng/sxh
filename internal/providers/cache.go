package providers

import "strings"

// Prompt caching follows Claude Code 2.1.337 (docs/cc-parity/prompt-caching.md).
// A request says how it uses the provider's prompt cache with
// Request.Cache and where the system prompt may be cut with
// Request.SystemLayout; the Anthropic adapter turns both into
// cache_control breakpoints. Providers that cache automatically
// (OpenAI-compatible) ignore them.

// Prompt cache lifetimes (PromptCache.TTL, PromptCache.MessagesTTL).
const (
	// CacheTTL5m is the provider default; it is never written on the wire.
	CacheTTL5m = "5m"
	// CacheTTL1h is the extended lifetime (cache writes cost twice the
	// input price instead of 1.25 times).
	CacheTTL1h = "1h"
)

// BetaExtendedCacheTTL is the anthropic-beta value sent with a one-hour
// system-prompt breakpoint.
const BetaExtendedCacheTTL = "extended-cache-ttl-2025-04-11"

// PromptCache says how one request uses the prompt cache. The zero value
// is Claude Code's default for an API key: caching on, five minutes.
type PromptCache struct {
	// Off sends no breakpoint at all (DISABLE_PROMPT_CACHING and its
	// per-model variants).
	Off bool
	// TTL is the lifetime of the system-prompt breakpoints: "" or "5m"
	// (the default, nothing written) or "1h".
	TTL string
	// MessagesTTL is the lifetime of the message breakpoints; "" follows
	// TTL (CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL=5m keeps the messages at
	// five minutes under a one-hour system prompt).
	MessagesTTL string
	// SkipWrite marks a request that continues a conversation for one
	// answer nobody continues from (compaction, a side question): its
	// last message is not written to the cache, the single message
	// breakpoint goes on the message before it, which the conversation
	// already cached.
	SkipWrite bool
	// NoBetas keeps the extended-lifetime beta header off the request
	// (CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS); the lifetime itself is
	// still sent.
	NoBetas bool
}

// SystemTTL is the lifetime written on system-prompt breakpoints ("" or "1h").
func (c PromptCache) SystemTTL() string {
	if c.TTL == CacheTTL1h {
		return CacheTTL1h
	}
	return ""
}

// MessageTTL is the lifetime written on message breakpoints ("" or "1h").
func (c PromptCache) MessageTTL() string {
	if c.MessagesTTL == CacheTTL5m {
		return ""
	}
	if c.MessagesTTL == CacheTTL1h {
		return CacheTTL1h
	}
	return c.SystemTTL()
}

// SystemLayout cuts Request.System for caching, as byte offsets:
// System[:Identity] is the constant opening line, System[Identity:Static]
// the part every session of the product shares, System[Static:] the
// sections of this session (instructions, memory, modes). The pieces
// concatenate to System. The zero value is "no cut" (one block).
type SystemLayout struct {
	Identity int
	Static   int
}

// Cut returns the identity line, the static part and the session part
// of system ("" for a piece the layout does not name). Offsets outside
// system or out of order are ignored.
func (l SystemLayout) Cut(system string) (identity, static, dynamic string) {
	id, st := l.Identity, l.Static
	if id < 0 || id > len(system) {
		id = 0
	}
	if st <= 0 || st > len(system) || st < id {
		st = len(system)
	}
	return system[:id], system[id:st], system[st:]
}

// CacheEnv is the environment and the settings that decide a request's
// PromptCache, read the way Claude Code 2.1.337 reads them.
type CacheEnv struct {
	// Lookup reads an environment variable (nil reads none).
	Lookup func(string) (string, bool)
	// SettingTTL and SubagentSettingTTL are the settings promptCacheTtl
	// and subagentPromptCacheTtl ("5m", "1h" or "").
	SettingTTL         string
	SubagentSettingTTL string
}

// CacheQuery describes the request a PromptCache is resolved for.
type CacheQuery struct {
	Model string
	// Main is true for the main conversation and the helpers that run
	// inline with it; false for subagents, background and other helper
	// requests. It selects which lifetime variable and setting apply.
	Main bool
	// AgentTTL is the cacheTtl of the agent definition the request runs
	// under ("" when it sets none).
	AgentTTL string
}

// Resolve decides the prompt cache use of a request:
//
//   - caching is off under DISABLE_PROMPT_CACHING, or under the variant
//     of the model's family (DISABLE_PROMPT_CACHING_HAIKU, _SONNET, _OPUS,
//     _FABLE, _MYTHOS);
//   - the lifetime is, first match wins: five minutes under
//     FORCE_PROMPT_CACHING_5M; CLAUDE_CODE_PROMPT_CACHE_TTL (main) or
//     CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL (others); the setting
//     promptCacheTtl (main) or subagentPromptCacheTtl (others); the
//     agent definition's cacheTtl; one hour under ENABLE_PROMPT_CACHING_1H;
//     else five minutes (Claude Code's default without a Claude
//     subscription);
//   - CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL=5m keeps message breakpoints
//     at five minutes.
func (e CacheEnv) Resolve(q CacheQuery) PromptCache {
	var pc PromptCache
	if !e.enabled(q.Model) {
		pc.Off = true
		return pc
	}
	pc.TTL = e.ttl(q)
	if v, _ := e.get("CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL"); v == CacheTTL5m {
		pc.MessagesTTL = CacheTTL5m
	}
	pc.NoBetas = e.truthy("CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS")
	return pc
}

func (e CacheEnv) get(name string) (string, bool) {
	if e.Lookup == nil {
		return "", false
	}
	return e.Lookup(name)
}

// truthy reads a switch the way Claude Code reads its boolean variables:
// set and not one of "", 0, false, no, off.
func (e CacheEnv) truthy(name string) bool {
	v, ok := e.get(name)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

// cacheFamilies pairs a per-model switch with the model family it turns
// caching off for, and the variable naming that family's default model.
var cacheFamilies = []struct{ env, family, defaultEnv string }{
	{"DISABLE_PROMPT_CACHING_HAIKU", "haiku", "ANTHROPIC_DEFAULT_HAIKU_MODEL"},
	{"DISABLE_PROMPT_CACHING_SONNET", "sonnet", "ANTHROPIC_DEFAULT_SONNET_MODEL"},
	{"DISABLE_PROMPT_CACHING_OPUS", "opus", "ANTHROPIC_DEFAULT_OPUS_MODEL"},
	{"DISABLE_PROMPT_CACHING_FABLE", "fable", "ANTHROPIC_DEFAULT_FABLE_MODEL"},
	{"DISABLE_PROMPT_CACHING_MYTHOS", "mythos", ""},
}

func (e CacheEnv) enabled(model string) bool {
	if e.truthy("DISABLE_PROMPT_CACHING") {
		return false
	}
	m := strings.ToLower(model)
	for _, f := range cacheFamilies {
		if !e.truthy(f.env) {
			continue
		}
		if strings.Contains(m, f.family) {
			return false
		}
		if f.defaultEnv != "" {
			if d, _ := e.get(f.defaultEnv); d != "" && strings.EqualFold(d, model) {
				return false
			}
		}
	}
	// The small fast model is Claude Code's Haiku tier whatever its id.
	if e.truthy("DISABLE_PROMPT_CACHING_HAIKU") {
		if d, _ := e.get("ANTHROPIC_SMALL_FAST_MODEL"); d != "" && strings.EqualFold(d, model) {
			return false
		}
	}
	return true
}

func (e CacheEnv) ttl(q CacheQuery) string {
	if e.truthy("FORCE_PROMPT_CACHING_5M") {
		return CacheTTL5m
	}
	name, setting := "CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL", e.SubagentSettingTTL
	if q.Main {
		name, setting = "CLAUDE_CODE_PROMPT_CACHE_TTL", e.SettingTTL
	}
	if v, ok := e.get(name); ok && v != "" {
		return v
	}
	if setting == CacheTTL5m || setting == CacheTTL1h {
		return setting
	}
	if q.AgentTTL == CacheTTL5m || q.AgentTTL == CacheTTL1h {
		return q.AgentTTL
	}
	if e.truthy("ENABLE_PROMPT_CACHING_1H") {
		return CacheTTL1h
	}
	return CacheTTL5m
}
