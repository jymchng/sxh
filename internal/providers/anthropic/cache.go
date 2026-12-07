package anthropic

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/providers"
)

// Prompt caching, as Claude Code 2.1.337 sends it to a Messages endpoint
// that is not Anthropic's own host (docs/cc-parity/prompt-caching.md has
// the captured requests this file reproduces):
//
//   - system is always an array of text blocks. The identity line and
//     the rest of the prompt each end with a breakpoint; when the prompt
//     has both a static part and session sections, those two carry the
//     breakpoints and the identity line carries none. Tool definitions
//     carry no breakpoint: they come first in the cached prefix, so the
//     first system breakpoint covers them.
//   - at most two message breakpoints, each on the last block of its
//     message: the last message, and the message before it that can take
//     one. A request that is not continued from (PromptCache.SkipWrite)
//     has one, on the message before the last.
//   - a breakpoint is {"type":"ephemeral"}; a one-hour one adds
//     "ttl":"1h" and the extended-cache-ttl beta header.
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

// hasText reports whether s holds anything but white space (Claude
// Code's test for a system part worth a block of its own).
func hasText(s string) bool {
	for _, r := range s {
		if !unicode.IsSpace(r) && (r < 0x1c || r > 0x1f) && r != 0x85 {
			return true
		}
	}
	return false
}

// systemBlocks cuts the system prompt into its blocks and puts the
// system breakpoints (nil when the prompt is empty).
func systemBlocks(req providers.Request) []systemBlock {
	if req.System == "" {
		return nil
	}
	identity, static, dynamic := req.SystemLayout.Cut(req.System)
	var bp *cacheControl
	if !req.Cache.Off {
		bp = breakpoint(req.Cache.SystemTTL())
	}
	split := hasText(static) && hasText(dynamic)
	var out []systemBlock
	if identity != "" {
		b := systemBlock{Type: "text", Text: identity}
		if !split {
			b.CacheControl = bp
		}
		out = append(out, b)
	}
	rest := []string{static + dynamic}
	if split {
		rest = []string{static, dynamic}
	}
	for _, text := range rest {
		if text != "" {
			out = append(out, systemBlock{Type: "text", Text: text, CacheControl: bp})
		}
	}
	return out
}

// stampable reports whether the last block of m can carry a breakpoint.
// Every user message can; an assistant message can when it does not end
// with a thinking block or an empty text block.
func stampable(m anthropicMessage) bool {
	if m.Role != "assistant" {
		return true
	}
	if len(m.Content) == 0 {
		return false
	}
	return blockStampable(m.Content[len(m.Content)-1])
}

func blockStampable(b block) bool {
	if b.raw != nil { // replayed thinking, redacted_thinking
		return false
	}
	switch b.Type {
	case "thinking", "redacted_thinking":
		return false
	case "text":
		return strings.TrimSpace(b.Text) != ""
	}
	return true
}

// cacheMarkers returns the indexes of the messages whose last block
// carries a breakpoint, highest first: the last message that can take
// one (the one before it under skipWrite), then, unless skipWrite, the
// message before that which can take one. System-role messages and
// assistant messages ending with thinking are stepped over.
func cacheMarkers(msgs []anthropicMessage, skipWrite bool) []int {
	back := func(i int) int {
		for i >= 0 && (msgs[i].Role == "system" || !stampable(msgs[i])) {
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
	if !skipWrite {
		if prev := back(last - 1); prev >= 0 {
			out = append(out, prev)
		}
	}
	return out
}

// stampMessages puts the message breakpoints of the request.
func stampMessages(msgs []anthropicMessage, cache providers.PromptCache) {
	if cache.Off {
		return
	}
	for _, i := range cacheMarkers(msgs, cache.SkipWrite) {
		content := msgs[i].Content
		for j := len(content) - 1; j >= 0; j-- {
			if !blockStampable(content[j]) {
				if msgs[i].Role == "assistant" {
					break
				}
				continue // an empty text block of a user message
			}
			content[j].CacheControl = breakpoint(cache.MessageTTL())
			break
		}
	}
}

// applyPromptCache sets the system blocks and the breakpoints of body.
func applyPromptCache(body *anthropicRequest, req providers.Request) {
	body.System = systemBlocks(req)
	stampMessages(body.Messages, req.Cache)
}

// cacheBetas adds the beta header a one-hour system breakpoint needs. A
// configured anthropic-beta header (ApplyHeaders ran before) keeps its
// values.
func cacheBetas(h http.Header, cache providers.PromptCache) {
	if cache.Off || cache.NoBetas || cache.SystemTTL() != providers.CacheTTL1h {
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
