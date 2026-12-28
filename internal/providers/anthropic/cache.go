package anthropic

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/providers"
)

// Prompt caching, as Claude Code 2.1.337 sends it
// (docs/cc-parity/prompt-caching.md has the captured requests this file
// reproduces):
//
//   - system is always an array of text blocks (Request.SystemBlocks, or
//     the whole prompt as one block); with caching on, each block the
//     caller marks ends a breakpoint. Tool definitions carry none: they
//     come first in the cached prefix, so the first system breakpoint
//     covers them.
//   - on a first-party base URL (api.anthropic.com, or
//     _CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL), unless
//     CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS: a system prompt with a
//     static part goes as the identity line (no breakpoint), the static
//     part with a global-scope breakpoint, shared by every session, and
//     the session's part; the request carries the prompt-caching-scope
//     and cache-diagnosis betas. Elsewhere the static part joins the
//     session's part after the identity line.
//   - a first-party request that sends MCP tools inline goes as the
//     identity line and the rest, without the global scope (Claude
//     Code's skipGlobalCacheForSystemPrompt): the API refuses a
//     global-scope block after them. When the API refuses the scope all
//     the same (an HTTP 400 naming cache_control.scope or the
//     prompt-caching-scope beta), the adapter retries the request once
//     without it and leaves it off from then on (Claude Code's
//     scopeRefused).
//   - one message breakpoint, on the last block of the last message
//     that can take one (2.1.339 no longer pins the one before it). A
//     trailing mid-conversation system message takes it in its place. A
//     forked request nobody continues from (PromptCache.SkipWrite) has
//     it on the message before the last. Under
//     CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS never on a system message.
//   - a caller that marks blocks itself (TextBlock.CacheBreakpoint) gets
//     exactly those message breakpoints.
//   - a breakpoint is {"type":"ephemeral"}; a one-hour one adds
//     "ttl":"1h", and the request the extended-cache-ttl beta header.
//   - with caching off nothing carries a breakpoint.

// cacheControl is one breakpoint.
type cacheControl struct {
	Type  string `json:"type"` // ephemeral
	TTL   string `json:"ttl,omitempty"`
	Scope string `json:"scope,omitempty"` // global: shared by every session
}

// breakpoint builds the breakpoint of lifetime ttl ("" = five minutes).
func breakpoint(ttl string) *cacheControl {
	return &cacheControl{Type: "ephemeral", TTL: ttl}
}

// systemBlock is one text block of the system prompt.
type systemBlock struct {
	Type         string        `json:"type"` // text
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

// systemBlocks is the system array of a request (nil when it has no
// system prompt), cut by layout (providers.SystemBreakpoints).
func systemBlocks(req providers.Request, layout providers.SystemLayout) []systemBlock {
	parts := providers.SystemBreakpoints(req, layout)
	if parts == nil {
		return nil
	}
	out := make([]systemBlock, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p.Text) == "" {
			// The API refuses a text block of white space only (400
			// "text content blocks must contain non-whitespace text"),
			// which failed every turn of --system-prompt "   ": Claude
			// Code 2.1.353 leaves the block out (capture
			// cc-2.1.353/whitespace-system). Its breakpoint moves to
			// the block before it.
			if p.Mark && len(out) > 0 && out[len(out)-1].CacheControl == nil {
				out[len(out)-1].CacheControl = breakpoint(p.TTL)
				if p.Global {
					out[len(out)-1].CacheControl.Scope = "global"
				}
			}
			continue
		}
		b := systemBlock{Type: "text", Text: p.Text}
		if p.Mark {
			b.CacheControl = breakpoint(p.TTL)
			if p.Global {
				b.CacheControl.Scope = "global"
			}
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Betas of the first-party layout.
const (
	betaPromptCachingScope = "prompt-caching-scope-2026-01-05"
	betaCacheDiagnosis     = "cache-diagnosis-2026-04-07"
	firstPartyHost         = "api.anthropic.com"
)

// globalScope is Claude Code's first-party test (bundle Que, lb, Zi):
// experimental betas allowed and a first-party base URL.
func globalScope(baseURL string, lookup func(string) (string, bool)) bool {
	if providers.EnvTruthy(lookup, "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS") {
		return false
	}
	if providers.EnvTruthy(lookup, "_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL") {
		return true
	}
	u, err := url.Parse(baseURL)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), firstPartyHost)
}

// anthropicHost reports whether baseURL is Anthropic's own API host.
func anthropicHost(baseURL string) bool {
	u, err := url.Parse(baseURL)
	return err == nil && strings.EqualFold(u.Hostname(), firstPartyHost)
}

// systemLayout is the system prompt layout of a request: on a
// first-party base URL the global-scope one, unless the request sends MCP
// tools inline (Claude Code's tool_based layout) or the API refused the
// scope (scopeRefused).
func (a *Adapter) systemLayout(firstParty bool, tools []providers.ToolDef) providers.SystemLayout {
	switch {
	case !firstParty, providers.InlineMCPTools(tools):
		return providers.LayoutPlain
	case a.scopeRefused.Load():
		return providers.LayoutUnscoped
	}
	return providers.LayoutGlobal
}

// refuseScope reports whether a failed first-party request was refused
// for its cache scope and can be retried without it: an HTTP 400 that
// names cache_control.scope, or that names the prompt-caching-scope beta
// (Claude Code heals a rejected beta the same way: tengu_beta_400_healed,
// then the system blocks rebuilt with scopeRefused). It records the
// refusal, which holds for the adapter's later requests, and logs it.
func (a *Adapter) refuseScope(status int, body []byte, layout providers.SystemLayout) bool {
	if status != http.StatusBadRequest {
		return false
	}
	msg := string(body)
	scopeErr := layout == providers.LayoutGlobal && strings.Contains(msg, "cache_control.scope")
	betaErr := !a.betaRefused.Load() && strings.Contains(msg, betaPromptCachingScope)
	if !scopeErr && !betaErr {
		return false
	}
	a.scopeRefused.Store(true)
	if betaErr {
		a.betaRefused.Store(true)
	}
	slog.Warn("anthropic: the API refused the global prompt cache scope; retrying without it and leaving it off for this provider",
		"provider", a.name, "beta_rejected", betaErr, "error", truncate(msg, 300))
	return true
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// stampable reports whether message m can carry a breakpoint: every user
// message can; an assistant message can when its last block can; a
// mid-conversation system message is placed apart (cacheMarkers).
func stampable(m anthropicMessage) bool {
	switch m.Role {
	case "system":
		return false
	case "user":
		return true
	}
	return len(m.Content) > 0 && blockStampable(m.Content[len(m.Content)-1])
}

// blockStampable is Claude Code's test of an assistant message's last
// block: not thinking, not a text block that is empty or white space.
func blockStampable(b block) bool {
	if b.raw != nil { // replayed thinking, redacted_thinking
		return false
	}
	switch b.Type {
	case "thinking", "redacted_thinking":
		return false
	case "text":
		return strings.TrimFunc(b.Text, unicode.IsSpace) != ""
	}
	return true
}

// cacheMarkers returns the indexes of the messages whose last block
// carries a breakpoint (providers.MessageBreakpoints, bundle tUo).
func cacheMarkers(msgs []anthropicMessage, skipWrite, pin, canMarkSystem bool) []int {
	return providers.MessageBreakpoints(cacheSlots(msgs), skipWrite, pin, canMarkSystem)
}

// cacheSlots describes msgs for providers.MessageBreakpoints.
func cacheSlots(msgs []anthropicMessage) []providers.CacheSlot {
	slots := make([]providers.CacheSlot, len(msgs))
	for i, m := range msgs {
		slots[i] = providers.CacheSlot{
			System:     m.Role == "system",
			SystemText: m.Role == "system" && len(m.Content) > 0 && strings.TrimSpace(m.Content[0].Text) != "",
			Stampable:  stampable(m),
		}
	}
	return slots
}

// EnvCachePin turns on the second message breakpoint, on the message
// before the last (Claude Code: the server flag tengu_basalt_spur, off in
// the binary; docs/cc-parity/diff-2.1.355-2.1.358.md).
const EnvCachePin = "SXH_CACHE_PIN_PREVIOUS"

// stampMessages puts the message breakpoints of a request. marked holds
// the caller's own breakpoints (message index, block index); when it is
// not empty those are the only ones.
func stampMessages(msgs []anthropicMessage, cache providers.PromptCache, marked [][2]int) {
	if !cache.On {
		return
	}
	ttl := cache.MessageTTL()
	if len(marked) > 0 {
		for _, mb := range marked {
			msgs[mb[0]].Content[mb[1]].CacheControl = breakpoint(ttl)
		}
		return
	}
	// Claude Code 2.1.339 no longer pins the message before the last
	// (parity harness, 2026-12-09): one message breakpoint. Its server
	// flag tengu_basalt_spur brings the second one back (seen on 2.1.358
	// with the flag seeded, 2026-12-28: the last assistant message's last
	// block is marked too); EnvCachePin is that switch in sxh.
	for _, i := range providers.MessageBreakpoints(cacheSlots(msgs), cache.SkipWrite, envx.Truthy(EnvCachePin), !cache.NoBetas) {
		content := msgs[i].Content
		last := len(content) - 1
		for last > 0 && content[last].apart {
			last-- // a note of this request only is not cached
		}
		content[last].CacheControl = breakpoint(ttl)
	}
}

// applyPromptCache sets the system blocks and the breakpoints of body.
func applyPromptCache(body *anthropicRequest, req providers.Request, marked [][2]int, layout providers.SystemLayout) {
	body.System = systemBlocks(req, layout)
	stampMessages(body.Messages, req.Cache, marked)
}

// cacheBetas lists the betas of the cache, in Claude Code's order
// after the effort beta: extended-cache-ttl for one-hour breakpoints,
// then the first-party thinking-binding-controls (cache-diagnosis comes
// last: lastBetas)
// (prompt-caching-scope sits earlier in the list: requestBetas).
func cacheBetas(cache providers.PromptCache, f wireFacts) []string {
	var out []string
	if cache.On && !cache.NoBetas && cache.SystemTTL() == providers.CacheTTL1h {
		out = append(out, providers.BetaExtendedCacheTTL)
	}
	if f.firstParty {
		out = append(out, betaThinkingBindingControls)
	}
	return out
}

// lastBetas is what Claude Code 2.1.351 lists after everything else:
// cache-diagnosis on the first party, after thinking-display-updates
// (parity harness plain/api.stream-json, 2026-12-17).
func lastBetas(f wireFacts) []string {
	if f.firstParty {
		return []string{betaCacheDiagnosis}
	}
	return nil
}
