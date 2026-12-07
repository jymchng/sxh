package anthropic

import (
	"net/http"
	"net/url"
	"strings"
	"unicode"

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
//   - message breakpoints, each on the last block of its message: the
//     last message that can take one, and the one before it that can
//     take one. A trailing mid-conversation system message takes the
//     last breakpoint in place of the message before it. A forked
//     request nobody continues from (PromptCache.SkipWrite) has one, on
//     the message before the last. Under
//     CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS only the first, never on a
//     system message.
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
// system prompt). scope: the global-scope layout applies
// (providers.SystemBreakpoints).
func systemBlocks(req providers.Request, scope bool) []systemBlock {
	parts := providers.SystemBreakpoints(req, scope)
	if parts == nil {
		return nil
	}
	out := make([]systemBlock, 0, len(parts))
	for _, p := range parts {
		b := systemBlock{Type: "text", Text: p.Text}
		if p.Mark {
			b.CacheControl = breakpoint(p.TTL)
			if p.Global {
				b.CacheControl.Scope = "global"
			}
		}
		out = append(out, b)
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
	for _, i := range providers.RequestBreakpoints(cacheSlots(msgs), cache) {
		content := msgs[i].Content
		content[len(content)-1].CacheControl = breakpoint(ttl)
	}
}

// applyPromptCache sets the system blocks and the breakpoints of body.
func applyPromptCache(body *anthropicRequest, req providers.Request, marked [][2]int, scope bool) {
	body.System = systemBlocks(req, scope)
	stampMessages(body.Messages, req.Cache, marked)
}

// cacheBetas adds the beta headers of the cache: extended-cache-ttl for
// one-hour breakpoints; prompt-caching-scope and cache-diagnosis on a
// first-party base URL (scope), as Claude Code sends them on every
// request there. A configured anthropic-beta header (ApplyHeaders ran
// before) keeps its values.
func cacheBetas(h http.Header, cache providers.PromptCache, scope bool) {
	if cache.On && !cache.NoBetas && cache.SystemTTL() == providers.CacheTTL1h {
		addBeta(h, providers.BetaExtendedCacheTTL)
	}
	if scope {
		addBeta(h, betaPromptCachingScope)
		addBeta(h, betaCacheDiagnosis)
	}
}

func addBeta(h http.Header, beta string) {
	cur := h.Get("anthropic-beta")
	for _, v := range strings.Split(cur, ",") {
		if strings.TrimSpace(v) == beta {
			return
		}
	}
	if cur != "" {
		cur += ","
	}
	h.Set("anthropic-beta", cur+beta)
}

// CacheBreakpoints implements providers.CacheBreakpointer.
func (a *Adapter) CacheBreakpoints() bool { return true }
