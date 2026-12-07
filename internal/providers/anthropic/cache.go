package anthropic

import (
	"net/http"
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
//   - message breakpoints, each on the last block of its message: the
//     last message that can take one, and the one before it that can
//     take one. A forked request nobody continues from
//     (PromptCache.SkipWrite) has one, on the message before the last.
//     Under CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS only the first.
//   - a caller that marks blocks itself (TextBlock.CacheBreakpoint) gets
//     exactly those message breakpoints.
//   - a breakpoint is {"type":"ephemeral"}; a one-hour one adds
//     "ttl":"1h", and the request the extended-cache-ttl beta header.
//   - with caching off nothing carries a breakpoint.

// cacheControl is one breakpoint.
type cacheControl struct {
	Type string `json:"type"` // ephemeral
	TTL  string `json:"ttl,omitempty"`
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
// system prompt).
func systemBlocks(req providers.Request) []systemBlock {
	if req.System == "" {
		return nil
	}
	parts := req.SystemBlocks
	if len(parts) == 0 || providers.JoinSystem(parts) != req.System {
		parts = []providers.SystemBlock{{Text: req.System, Cache: true}}
	}
	out := make([]systemBlock, 0, len(parts))
	for _, p := range parts {
		if p.Text == "" {
			continue
		}
		b := systemBlock{Type: "text", Text: p.Text}
		if p.Cache && req.Cache.On {
			b.CacheControl = breakpoint(req.Cache.SystemTTL())
		}
		out = append(out, b)
	}
	return out
}

// stampable reports whether message m can carry a breakpoint: every user
// message can; an assistant message can when its last block can.
func stampable(m anthropicMessage) bool {
	if m.Role != "assistant" {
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
// carries a breakpoint, highest first: the last message that can take
// one (under skipWrite the one before it), then, when pin is set and
// not under skipWrite, the message before that which can take one.
func cacheMarkers(msgs []anthropicMessage, skipWrite, pin bool) []int {
	back := func(i int) int {
		for i >= 0 && !stampable(msgs[i]) {
			i--
		}
		return i
	}
	last := back(len(msgs) - 1)
	if skipWrite {
		last = back(last - 1)
	}
	if last < 0 {
		return nil
	}
	out := []int{last}
	if pin && !skipWrite {
		if prev := back(last - 1); prev >= 0 {
			out = append(out, prev)
		}
	}
	return out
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
	for _, i := range cacheMarkers(msgs, cache.SkipWrite, !cache.NoBetas) {
		content := msgs[i].Content
		content[len(content)-1].CacheControl = breakpoint(ttl)
	}
}

// applyPromptCache sets the system blocks and the breakpoints of body.
func applyPromptCache(body *anthropicRequest, req providers.Request, marked [][2]int) {
	body.System = systemBlocks(req)
	stampMessages(body.Messages, req.Cache, marked)
}

// cacheBetas adds the beta header one-hour breakpoints need. A
// configured anthropic-beta header (ApplyHeaders ran before) keeps its
// values.
func cacheBetas(h http.Header, cache providers.PromptCache) {
	if !cache.On || cache.NoBetas || cache.SystemTTL() != providers.CacheTTL1h {
		return
	}
	cur := h.Get("anthropic-beta")
	for _, v := range strings.Split(cur, ",") {
		if strings.TrimSpace(v) == providers.BetaExtendedCacheTTL {
			return
		}
	}
	if cur != "" {
		cur += ","
	}
	h.Set("anthropic-beta", cur+providers.BetaExtendedCacheTTL)
}

// CacheBreakpoints implements providers.CacheBreakpointer.
func (a *Adapter) CacheBreakpoints() bool { return true }
