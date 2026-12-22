package providers

import (
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/claudemodel"
)

// Prompt caching follows Claude Code 2.1.337 (docs/cc-parity/prompt-caching.md).
// A request says whether and how it uses the provider's prompt cache
// with Request.Cache, how its system prompt is cut into blocks with
// Request.SystemBlocks and, for a caller that places its own message
// breakpoints, TextBlock.CacheBreakpoint. The Anthropic adapter turns
// them into cache_control breakpoints; providers that cache on their own
// (OpenAI-compatible) ignore them.

// Prompt cache lifetimes (PromptCache.TTL, PromptCache.MessagesTTL).
const (
	// CacheTTL5m is the provider default; it is never written on the wire.
	CacheTTL5m = "5m"
	// CacheTTL1h is the extended lifetime (cache writes cost twice the
	// input price instead of 1.25 times).
	CacheTTL1h = "1h"
)

// BetaExtendedCacheTTL is the anthropic-beta value Claude Code sends
// with one-hour breakpoints.
const BetaExtendedCacheTTL = "extended-cache-ttl-2025-04-11"

// PromptCache says how one request uses the prompt cache. The zero value
// sends no breakpoint: Claude Code's one-prompt helpers (session titles,
// summaries, web page reading) send none either.
type PromptCache struct {
	// On places breakpoints (Claude Code's enablePromptCaching, true for
	// the conversation unless DISABLE_PROMPT_CACHING or a per-model
	// variant is set).
	On bool
	// TTL is the lifetime of the breakpoints: "" or "5m" (the default,
	// nothing written) or "1h".
	TTL string
	// MessagesTTL is the lifetime of the message breakpoints; "" follows
	// TTL (CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL=5m keeps the messages at
	// five minutes under one-hour system breakpoints).
	MessagesTTL string
	// SkipWrite marks a request that forks the conversation for one
	// answer nobody continues from (compaction, a side question, a
	// prompt suggestion): its last message is not written to the cache;
	// the single message breakpoint goes on the message before it, which
	// the conversation already cached.
	SkipWrite bool
	// Key identifies the conversation for providers that route requests
	// to a prompt cache by key (OpenAI's prompt_cache_key): the id of the
	// session's main conversation, shared by its subagents and forks.
	// "" sends none. It is never user-identifying data.
	Key string
	// NoBetas: CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS. As Claude Code
	// then does, the one-hour lifetime is still written but its beta
	// header is not sent, and only one message breakpoint is placed.
	NoBetas bool
}

// SystemTTL is the lifetime written on system breakpoints ("" or "1h").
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
	return c.SystemTTL()
}

// SystemBlock is one block of the system prompt for a provider with
// explicit breakpoints.
type SystemBlock struct {
	Text string
	// Cache ends a breakpoint with this block (when the request caches).
	Cache bool
	// Kind places the block in Claude Code's layout: SystemIdentity (the
	// opening identity line), SystemStatic (the part that is the same in
	// every session and project, before Claude Code's dynamic boundary)
	// or "" (the rest).
	Kind string
}

// System block kinds (SystemBlock.Kind).
const (
	SystemIdentity = "identity"
	SystemStatic   = "static"
	// SystemGap is the blank line between the static part and the
	// session's part: sent inside the one block that follows the
	// identity line, dropped where the static part is a block of its own
	// (Claude Code's first-party layout).
	SystemGap = "gap"
)

// IdentityBlocks cuts a conversation's system prompt the way Claude
// Code sends its own when it has no static part: the opening identity
// line in a block of its own and the rest (starting with the newline
// after that line) in a second block, both ending a breakpoint. A prompt
// of one line is one block.
func IdentityBlocks(system string) []SystemBlock {
	if system == "" {
		return nil
	}
	i := strings.IndexByte(system, '\n')
	if i <= 0 || i == len(system)-1 {
		return []SystemBlock{{Text: system, Cache: true}}
	}
	return []SystemBlock{{Text: system[:i], Cache: true, Kind: SystemIdentity}, {Text: system[i:], Cache: true}}
}

// SubagentBlocks cuts a subagent's system prompt as Claude Code 2.1.351
// sends it: the identity line and the agent's prompt, each a block
// ending a breakpoint, with no newline at the start of the second
// (parity harness guide.tui, agent.stream-json and teams.stream-json:
// "You are the Claude guide agent. …", "You are an agent for Claude
// Code, …"; only the main prompt's second block starts with one). The
// newline between them is a SystemGap, so the blocks still add up to
// identity + "\n" + rest.
func SubagentBlocks(identity, rest string) []SystemBlock {
	if identity == "" || rest == "" {
		return IdentityBlocks(identity + rest)
	}
	return []SystemBlock{
		{Text: identity, Cache: true, Kind: SystemIdentity},
		{Text: "\n", Kind: SystemGap},
		{Text: rest, Cache: true},
	}
}

// ConversationBlocks is the system prompt of a conversation cut as
// Claude Code 2.1.337 cuts its own at its dynamic boundary
// (__SYSTEM_PROMPT_DYNAMIC_BOUNDARY__): the identity line; the static
// part ("\n" + static), the same bytes in every session and project; the
// blank line between the parts (SystemGap); the session's own part
// (dynamic). The blocks add up to identity + "\n" + static + "\n\n" +
// dynamic. Without a static part it is IdentityBlocks of identity +
// "\n" + dynamic.
func ConversationBlocks(identity, static, dynamic string) []SystemBlock {
	if static == "" {
		return IdentityBlocks(identity + "\n" + dynamic)
	}
	out := []SystemBlock{
		{Text: identity, Cache: true, Kind: SystemIdentity},
		{Text: "\n" + static, Cache: true, Kind: SystemStatic},
	}
	if dynamic != "" {
		out = append(out, SystemBlock{Text: "\n\n", Kind: SystemGap}, SystemBlock{Text: dynamic, Cache: true})
	}
	return out
}

// JoinSystem concatenates blocks.
func JoinSystem(blocks []SystemBlock) string {
	var b strings.Builder
	for _, s := range blocks {
		b.WriteString(s.Text)
	}
	return b.String()
}

// CacheEnv is the environment and the settings that decide a request's
// PromptCache, read the way Claude Code 2.1.337 reads them.
type CacheEnv struct {
	// Lookup reads an environment variable, aliases resolved (nil reads
	// none).
	Lookup func(string) (string, bool)
	// SettingTTL and SubagentSettingTTL are the settings promptCacheTtl
	// and subagentPromptCacheTtl ("5m", "1h" or "").
	SettingTTL         string
	SubagentSettingTTL string
}

// CacheQuery describes the request a PromptCache is resolved for.
type CacheQuery struct {
	Model string
	// MainModel is the model of the session's main conversation (the
	// DISABLE_PROMPT_CACHING_HAIKU small-fast-model rule spares it).
	MainModel string
	// Main is true for the main conversation and the requests Claude
	// Code counts with it (its forks: compaction, side questions, the
	// auto mode classifier); false for subagents. It selects the
	// lifetime variable and setting.
	Main bool
	// AgentTTL is the cacheTtl of the agent definition the request runs
	// under ("" when it sets none).
	AgentTTL string
	// SkipWrite: see PromptCache.SkipWrite.
	SkipWrite bool
}

// Resolve decides the prompt cache use of a request:
//
//   - caching is off under DISABLE_PROMPT_CACHING, or under the variant
//     naming the request model's family (DISABLE_PROMPT_CACHING_HAIKU,
//     _SONNET, _OPUS, _FABLE, _MYTHOS; see disabledFor);
//   - the lifetime is, first match wins: five minutes under
//     FORCE_PROMPT_CACHING_5M; CLAUDE_CODE_PROMPT_CACHE_TTL (main) or
//     CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL (subagents); the setting
//     promptCacheTtl (main) or subagentPromptCacheTtl (subagents); the
//     agent definition's cacheTtl; one hour under ENABLE_PROMPT_CACHING_1H;
//     else five minutes (Claude Code's default on an API key);
//   - CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL=5m keeps message breakpoints
//     at five minutes.
func (e CacheEnv) Resolve(q CacheQuery) PromptCache {
	if e.disabledFor(q.Model, q.MainModel) {
		return PromptCache{}
	}
	pc := PromptCache{On: true, TTL: e.ttl(q), SkipWrite: q.SkipWrite}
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

// truthy reads a boolean variable the way Claude Code parses its
// boolean environment variables: set and not one of "", 0, false, no, off.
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

// Claude Code 2.1.354's default model of each family (probe of
// 2026-12-22: the switches turned caching off for these alone), the
// model a
// DISABLE_PROMPT_CACHING_<FAMILY> switch names when ANTHROPIC_DEFAULT_<FAMILY>_MODEL
// is unset.
var cacheFamilies = []struct{ env, defaultEnv, defaultModel string }{
	{"DISABLE_PROMPT_CACHING_HAIKU", "ANTHROPIC_DEFAULT_HAIKU_MODEL", claudemodel.FamilyModel("haiku")},
	{"DISABLE_PROMPT_CACHING_SONNET", "ANTHROPIC_DEFAULT_SONNET_MODEL", claudemodel.FamilyModel("sonnet")},
	{"DISABLE_PROMPT_CACHING_OPUS", "ANTHROPIC_DEFAULT_OPUS_MODEL", claudemodel.FamilyModel("opus")},
	{"DISABLE_PROMPT_CACHING_FABLE", "ANTHROPIC_DEFAULT_FABLE_MODEL", claudemodel.FamilyModel("fable")},
}

// disabledFor is Claude Code's test: DISABLE_PROMPT_CACHING; a family
// switch whose family model (ANTHROPIC_DEFAULT_<FAMILY>_MODEL, else
// Claude Code's default of the family) is the request's model, dates
// aside; any claude-fable- model under _FABLE and any claude-mythos-
// model under _MYTHOS; under _HAIKU also ANTHROPIC_SMALL_FAST_MODEL when
// it is not the session's main model.
func (e CacheEnv) disabledFor(model, mainModel string) bool {
	if e.truthy("DISABLE_PROMPT_CACHING") {
		return true
	}
	for _, f := range cacheFamilies {
		if !e.truthy(f.env) {
			continue
		}
		fm := f.defaultModel
		if v, ok := e.get(f.defaultEnv); ok && v != "" {
			fm = v
		}
		if sameModel(model, fm) {
			return true
		}
		if f.env == "DISABLE_PROMPT_CACHING_FABLE" && strings.Contains(model, "claude-fable-") {
			return true
		}
		if f.env == "DISABLE_PROMPT_CACHING_HAIKU" {
			if small, ok := e.get("ANTHROPIC_SMALL_FAST_MODEL"); ok && small != "" &&
				sameModel(model, small) && !sameModel(small, mainModel) {
				return true
			}
		}
	}
	return e.truthy("DISABLE_PROMPT_CACHING_MYTHOS") && strings.Contains(model, "claude-mythos-")
}

var modelDate = regexp.MustCompile(`-(\d{8})$`)

// sameModel compares model ids the way Claude Code does: case aside, and
// a date suffix matches when either side has none.
func sameModel(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	an, ad := splitDate(a)
	bn, bd := splitDate(b)
	return an == bn && (ad == "" || bd == "" || ad == bd)
}

func splitDate(m string) (name, date string) {
	if s := modelDate.FindStringSubmatchIndex(m); s != nil {
		return m[:s[0]], m[s[2]:s[3]]
	}
	return m, ""
}

// validTTL keeps the two lifetimes Claude Code accepts ("5m", "1h").
func validTTL(v string) bool { return v == CacheTTL5m || v == CacheTTL1h }

func (e CacheEnv) ttl(q CacheQuery) string {
	if e.truthy("FORCE_PROMPT_CACHING_5M") {
		return CacheTTL5m
	}
	name, setting := "CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL", e.SubagentSettingTTL
	if q.Main {
		name, setting = "CLAUDE_CODE_PROMPT_CACHE_TTL", e.SettingTTL
	}
	if v, _ := e.get(name); validTTL(v) {
		return v
	}
	if validTTL(setting) {
		return setting
	}
	if validTTL(q.AgentTTL) {
		return q.AgentTTL
	}
	if e.truthy("ENABLE_PROMPT_CACHING_1H") {
		return CacheTTL1h
	}
	return CacheTTL5m
}

// CacheBreakpointer is implemented by adapters that send explicit cache
// breakpoints (the Anthropic Messages API). A caller that cuts its
// prompt into blocks only for the breakpoints' sake asks it first:
// other adapters join text blocks with newlines.
type CacheBreakpointer interface {
	CacheBreakpoints() bool
}

// ModelCacheBreakpointer is implemented by adapters that send explicit
// cache breakpoints for some models only (the OpenAI-compatible adapter
// under providers.<name>.cacheControl).
type ModelCacheBreakpointer interface {
	CacheBreakpointsFor(model string) bool
}

// SendsCacheBreakpoints reports whether p (the primary of a fallback
// pair) sends explicit cache breakpoints for model ("" = the adapter's
// default model).
func SendsCacheBreakpoints(p Provider, model string) bool {
	if w, ok := p.(*WithFallback); ok {
		p = w.Primary
	}
	if mb, ok := p.(ModelCacheBreakpointer); ok {
		return mb.CacheBreakpointsFor(model)
	}
	cb, ok := p.(CacheBreakpointer)
	return ok && cb.CacheBreakpoints()
}
