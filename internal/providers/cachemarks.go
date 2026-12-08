package providers

import (
	"net/url"
	"strings"
)

// Breakpoint placement shared by the adapters that send explicit cache
// breakpoints: the Anthropic Messages API (internal/providers/anthropic)
// and, for the models that need them, OpenAI-compatible gateways
// (internal/providers/openai, providers.<name>.cacheControl). Both place
// the same breakpoints, as Claude Code 2.1.337 places its own
// (docs/cc-parity/prompt-caching.md).

// CacheSlot describes one wire message of a request for MessageBreakpoints.
type CacheSlot struct {
	// System marks a mid-conversation system message; SystemText says it
	// has non-blank text.
	System     bool
	SystemText bool
	// Stampable: the message can carry a breakpoint (every user message;
	// an assistant message whose last block is not thinking and not
	// blank text).
	Stampable bool
}

// MessageBreakpoints returns the indexes of the messages whose last
// block carries a breakpoint (Claude Code's bundle tUo): the last message
// that can take one (under skipWrite the one before it), or in its place
// a trailing system message with text when canMarkSystem; then, when pin
// is set and not under skipWrite, the message that can take one before
// the former.
func MessageBreakpoints(slots []CacheSlot, skipWrite, pin, canMarkSystem bool) []int {
	back := func(i int) int {
		for i >= 0 && (slots[i].System || !slots[i].Stampable) {
			i--
		}
		return i
	}
	last := back(len(slots) - 1)
	if skipWrite {
		last = back(last - 1)
	}
	if last < 0 {
		return nil
	}
	tail := last
	if n := len(slots) - 1; canMarkSystem && !skipWrite && slots[n].System && slots[n].SystemText {
		tail = n
	}
	out := []int{tail}
	if pin && !skipWrite {
		if prev := back(last - 1); prev >= 0 {
			out = append(out, prev)
		}
	}
	return out
}

// RequestBreakpoints is MessageBreakpoints as a request's prompt cache
// use asks for it: none with caching off; under NoBetas one, never on a
// system message.
func RequestBreakpoints(slots []CacheSlot, cache PromptCache) []int {
	if !cache.On {
		return nil
	}
	return MessageBreakpoints(slots, cache.SkipWrite, !cache.NoBetas, !cache.NoBetas)
}

// CachedSystemBlock is one block of the system prompt as an adapter with
// explicit breakpoints sends it.
type CachedSystemBlock struct {
	Text string
	// Mark ends a breakpoint with this block; TTL is its lifetime ("" or
	// "1h"); Global gives it the global scope (first party only).
	Mark   bool
	TTL    string
	Global bool
}

// SystemLayout selects how SystemBreakpoints cuts and scopes a system
// prompt with a static part (Claude Code's BRa and KUi).
type SystemLayout int

const (
	// LayoutPlain: the identity line, then the rest, each with a plain
	// breakpoint. Off the first party, and on the first party when the
	// request sends MCP tools inline (Claude Code's
	// skipGlobalCacheForSystemPrompt, its "tool_based" layout).
	LayoutPlain SystemLayout = iota
	// LayoutGlobal: the first-party layout; the identity line without a
	// breakpoint, the static part with a global-scope one, the session's
	// part with a plain one.
	LayoutGlobal
	// LayoutUnscoped: LayoutGlobal's blocks without the global scope,
	// once the API refused it (Claude Code's scopeRefused).
	LayoutUnscoped
)

// InlineMCPTools reports whether a request sends MCP tools inline:
// Claude Code's skipGlobalCacheForSystemPrompt test (bundle: Hu =
// firstParty && tools.some(t => t.isMcp && !deferred)). A tool marked
// Deferred is sent with defer_loading (the Anthropic adapter clears the
// mark when it sends the tool inline), so it does not count. The API
// refuses a global-scope system block after inline MCP tools.
func InlineMCPTools(tools []ToolDef) bool {
	for _, t := range tools {
		if strings.HasPrefix(t.Name, MCPToolPrefix) && !t.Deferred {
			return true
		}
	}
	return false
}

// MCPToolPrefix starts the name of every MCP tool (mcp__<server>__<tool>).
const MCPToolPrefix = "mcp__"

// SystemBreakpoints cuts a request's system prompt into the blocks an
// adapter with explicit breakpoints sends (nil without a system prompt):
// Request.SystemBlocks when they add up to System, else one block. layout
// selects the first-party layouts (LayoutGlobal, LayoutUnscoped: the
// identity line without a breakpoint, the static part, the session's
// part); with LayoutPlain a prompt with a static part goes as the identity
// line and the rest. Breakpoints are placed only when the request caches.
func SystemBreakpoints(req Request, layout SystemLayout) []CachedSystemBlock {
	if req.System == "" {
		return nil
	}
	parts := req.SystemBlocks
	if len(parts) == 0 || JoinSystem(parts) != req.System {
		parts = []SystemBlock{{Text: req.System, Cache: true}}
	}
	static := false
	for _, p := range parts {
		static = static || p.Kind == SystemStatic
	}
	if static && layout == LayoutPlain {
		// No shared prefix: the identity line, then the rest.
		parts, static = IdentityBlocks(req.System), false
	}
	ttl := req.Cache.SystemTTL()
	out := make([]CachedSystemBlock, 0, len(parts))
	for _, p := range parts {
		if p.Text == "" || p.Kind == SystemGap {
			// The blank line between the static part and the session's
			// part is dropped between blocks, as Claude Code does.
			continue
		}
		b := CachedSystemBlock{Text: p.Text}
		switch {
		case !p.Cache || !req.Cache.On:
		case static && p.Kind == SystemIdentity:
			// The identity line before a shared static part has none.
		case static && p.Kind == SystemStatic:
			b.Mark, b.TTL, b.Global = true, ttl, layout == LayoutGlobal
		default:
			b.Mark, b.TTL = true, ttl
		}
		out = append(out, b)
	}
	return out
}

// Beyond Claude Code: prompt caching over OpenAI-compatible endpoints
// (docs/cc-parity/prompt-caching.md "Beyond Claude Code").

// CacheControlPolicy decides which models of an OpenAI-compatible
// provider get cache_control breakpoints (providers.<name>.cacheControl
// and the cacheControl of its models).
type CacheControlPolicy struct {
	// Force is the provider's setting: nil for "auto", else true or false.
	Force *bool
	// Models holds the models' own forced settings, by id and alias.
	Models map[string]bool
}

// For reports whether requests for model carry breakpoints: the model's
// own setting, else the provider's, else NeedsCacheControl.
func (p CacheControlPolicy) For(model string) bool {
	if v, ok := p.Models[model]; ok {
		return v
	}
	if p.Force != nil {
		return *p.Force
	}
	return NeedsCacheControl(model)
}

// NeedsCacheControl reports whether a model id names a model that caches
// only what cache_control marks and whose gateways take the marks on
// OpenAI chat content parts: the Claude models, under any gateway prefix
// (claude-…, anthropic/claude-…, bedrock/…anthropic.claude…,
// vertex_ai/claude-…, us.anthropic.claude-…). Gemini models are left
// out: they cache implicitly, LiteLLM turns a mark into explicit
// (storage-billed) context caching of the first marked run only, and
// OpenRouter keeps only the last mark.
func NeedsCacheControl(model string) bool {
	return strings.Contains(strings.ToLower(model), "claude")
}

// PromptCacheKeyHosts are the endpoints documented to take OpenAI's
// prompt_cache_key on chat completions: OpenAI, Azure OpenAI, OpenRouter
// (sticky routing), xAI, Moonshot and Fireworks.
var PromptCacheKeyHosts = []string{
	"api.openai.com", ".openai.azure.com", ".cognitiveservices.azure.com",
	"openrouter.ai", "api.x.ai", "api.moonshot.ai", "api.moonshot.cn", "api.fireworks.ai",
}

// AcceptsPromptCacheKey reports whether the endpoint at baseURL is known
// to take prompt_cache_key ("auto"). A gateway such as LiteLLM refuses it
// for the models that do not take it, so it is not in the list.
func AcceptsPromptCacheKey(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range PromptCacheKeyHosts {
		if host == strings.TrimPrefix(h, ".") || strings.HasPrefix(h, ".") && strings.HasSuffix(host, h) {
			return true
		}
	}
	return false
}
