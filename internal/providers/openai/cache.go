package openai

import (
	"net/http"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// Prompt caching over OpenAI-compatible endpoints (beyond Claude Code;
// docs/cc-parity/prompt-caching.md "Beyond Claude Code").
//
// Claude models behind a gateway (LiteLLM, OpenRouter) cache only what
// cache_control marks. For the models providers.<name>.cacheControl
// selects (Options.CacheControl), a request that caches carries the
// breakpoints the Anthropic adapter places, at the same positions
// (providers.SystemBreakpoints, providers.RequestBreakpoints), in the
// form both gateways take:
//
//   - the system message is an array of text parts, the parts that end
//     a breakpoint with "cache_control";
//   - a message breakpoint goes on the last content part of the last
//     chat message its message became: a text part of a user, assistant
//     or tool message (a string content becomes one text part), an
//     image or file part, or, when the assistant message ends with tool
//     calls, its last tool call (LiteLLM's tool_calls[i].cache_control);
//   - a user message of several text blocks is sent as one text part per
//     block, marked or not, so its form does not change when the
//     breakpoint moves on (the cached prefix stays the same bytes);
//   - a breakpoint is {"type":"ephemeral"}; one hour adds "ttl":"1h"
//     and the anthropic-beta header extended-cache-ttl-2025-04-11;
//   - tool definitions carry none (the first system breakpoint covers
//     them, as on the Anthropic API).
//
// Without caching (one-prompt helpers, DISABLE_PROMPT_CACHING) or for
// other models the request is the plain chat request, strings only.
//
// prompt_cache_key (Request.Cache.Key, the conversation's id) routes a
// conversation's requests to the same OpenAI prompt cache; it is sent
// where providers.<name>.promptCacheKey allows (sendsPromptCacheKey),
// with prompt_cache_retention when promptCacheRetention is set.

// cacheControl is one breakpoint.
type cacheControl struct {
	Type string `json:"type"` // ephemeral
	TTL  string `json:"ttl,omitempty"`
}

func breakpoint(ttl string) *cacheControl { return &cacheControl{Type: "ephemeral", TTL: ttl} }

// textPart is a text content part.
type textPart struct {
	Type         string        `json:"type"` // text
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

func newTextPart(text string) *textPart { return &textPart{Type: "text", Text: text} }

// sendsPromptCacheKey applies providers.<name>.promptCacheKey to the
// request's base URL.
func (a *Adapter) sendsPromptCacheKey(baseURL string) bool {
	if a.promptCacheKey != nil {
		return *a.promptCacheKey
	}
	return providers.AcceptsPromptCacheKey(baseURL)
}

// cacheBeta adds the one-hour beta header, as the Anthropic adapter does
// (a gateway forwards it to Anthropic or drops it).
func cacheBeta(h http.Header, cache providers.PromptCache) {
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

// group is the span of chat messages one neutral message became.
type group struct {
	first, last int // chat message indexes; last < first when none
	slot        providers.CacheSlot
	toolUseLast bool // an assistant message ending with a tool call
}

// chatMessages converts the request's system prompt and messages;
// markers places the breakpoints (see above).
func chatMessages(req providers.Request, markers bool) []chatMessage {
	var out []chatMessage
	if req.System != "" {
		if markers {
			out = append(out, chatMessage{Role: "system", Content: systemParts(req)})
		} else {
			out = append(out, chatMessage{Role: "system", Content: providers.WithoutDynamicBoundary(req.System)})
		}
	}
	toolNames := providers.ToolNames(req.Messages)
	var groups []group
	var marked [][2]int // the caller's own breakpoints: chat message, part
	// Mid-conversation system messages go as system reminders in the
	// user messages, as Claude Code gives them to a model that does not
	// take system messages inside the conversation: OpenAI-compatible
	// servers differ (many chat templates refuse a system message after
	// the first), and the reminder keeps the request prefix stable.
	for _, m := range providers.SystemAsReminders(req.Messages) {
		g := group{first: len(out)}
		switch m.Role {
		case providers.RoleUser, providers.RoleSystem:
			g.slot.Stampable = true
			if !markers && !hasImage(m) {
				out = append(out, chatMessage{Role: string(m.Role), Content: plainText(m)})
				break
			}
			var parts []any
			for _, b := range m.Blocks {
				switch tb := b.(type) {
				case providers.TextBlock:
					if tb.CacheBreakpoint && markers {
						marked = append(marked, [2]int{len(out), len(parts)})
					}
					parts = append(parts, newTextPart(tb.Text))
				case providers.ImageBlock:
					// A pasted image: an image_url part with a data URL.
					parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{
						"url": "data:" + tb.MediaType + ";base64," + tb.Data,
					}})
				}
			}
			out = append(out, chatMessage{Role: string(m.Role), Content: parts})
		case providers.RoleAssistant:
			cm := chatMessage{Role: "assistant"}
			if txt := m.Text(); txt != "" {
				cm.Content = txt
			}
			for _, tu := range m.ToolUses() {
				tc := openToolCall{ID: tu.CallID, Type: "function"}
				tc.Function.Name, tc.Function.Arguments = tu.Name, string(tu.Input)
				cm.ToolCalls = append(cm.ToolCalls, tc)
			}
			if n := len(m.Blocks); n > 0 {
				switch lb := m.Blocks[n-1].(type) {
				case providers.TextBlock:
					g.slot.Stampable = strings.TrimSpace(lb.Text) != "" && cm.Content != nil
				case providers.ToolUseBlock:
					g.slot.Stampable, g.toolUseLast = true, true
				}
			}
			out = append(out, cm)
		case providers.RoleTool:
			g.slot.Stampable = true
			var media, texts []any
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok && tb.Text != "" {
					// Text that joined the results (a prompt after an
					// interrupted turn, a fork's directive) follows them.
					texts = append(texts, newTextPart(tb.Text))
					continue
				}
				tr, ok := b.(providers.ToolResultBlock)
				if !ok {
					continue
				}
				// Never an empty result (a tool message has no error
				// flag: the text alone says that the call failed).
				// The texts among its parts take the place of its text.
				text := tr.PartsText()
				if text == "" {
					text = tr.ModelText(toolNames[tr.CallID])
				}
				out = append(out, chatMessage{Role: "tool", ToolCallID: tr.CallID, Content: text})
				if tr.HasMedia() {
					media = append(media, mediaParts(tr)...)
				}
			}
			if len(media) > 0 || len(texts) > 0 {
				// A tool message holds text only: the images and
				// documents of the results follow in one user message,
				// after every result of the response, with the text that
				// joined the results.
				out = append(out, chatMessage{Role: "user", Content: append(media, texts...)})
			}
		}
		g.last = len(out) - 1
		if g.last < g.first {
			g.slot.Stampable = false
		}
		groups = append(groups, g)
	}
	if markers {
		stampChat(out, groups, marked, req.Cache)
	}
	return out
}

// systemParts is the system message as text parts, with the system
// breakpoints of the Anthropic adapter (no first-party global scope).
func systemParts(req providers.Request) []any {
	var parts []any
	for _, b := range providers.SystemBreakpoints(req, providers.LayoutPlain) {
		p := newTextPart(b.Text)
		if b.Mark {
			p.CacheControl = breakpoint(b.TTL)
		}
		parts = append(parts, p)
	}
	return parts
}

// stampChat places the message breakpoints and gives an unmarked user
// message of one text part its string form back.
func stampChat(out []chatMessage, groups []group, marked [][2]int, cache providers.PromptCache) {
	ttl := cache.MessageTTL()
	if len(marked) > 0 {
		for _, mk := range marked {
			out[mk[0]].Content.([]any)[mk[1]].(*textPart).CacheControl = breakpoint(ttl)
		}
	} else {
		slots := make([]providers.CacheSlot, len(groups))
		for i, g := range groups {
			slots[i] = g.slot
		}
		for _, i := range providers.RequestBreakpoints(slots, cache) {
			g := groups[i]
			stampLast(&out[g.last], g.toolUseLast, ttl)
		}
	}
	for i := range out {
		if out[i].Role != "user" {
			continue
		}
		if parts, ok := out[i].Content.([]any); ok && len(parts) == 1 {
			if p, ok := parts[0].(*textPart); ok && p.CacheControl == nil {
				out[i].Content = p.Text
			}
		}
	}
}

// stampLast puts a breakpoint on the last content of cm: its last tool
// call (toolCall), else its last content part, a string content becoming
// one text part.
func stampLast(cm *chatMessage, toolCall bool, ttl string) {
	if toolCall && len(cm.ToolCalls) > 0 {
		cm.ToolCalls[len(cm.ToolCalls)-1].CacheControl = breakpoint(ttl)
		return
	}
	switch c := cm.Content.(type) {
	case string:
		p := newTextPart(c)
		p.CacheControl = breakpoint(ttl)
		cm.Content = []any{p}
	case []any:
		if len(c) == 0 {
			return
		}
		switch p := c[len(c)-1].(type) {
		case *textPart:
			p.CacheControl = breakpoint(ttl)
		case map[string]any:
			p["cache_control"] = breakpoint(ttl)
		}
	}
}

// CacheBreakpointsFor implements providers.ModelCacheBreakpointer.
func (a *Adapter) CacheBreakpointsFor(model string) bool {
	if model == "" {
		model = a.model
	}
	return a.cacheControl.For(model)
}

// plainText is a user message's text without breakpoints: its blocks
// joined by newlines, or, for a prompt its caller cut into blocks for its
// own breakpoints (TextBlock.CacheBreakpoint, the auto mode classifier),
// the blocks put back together as they were cut.
// hasImage reports whether a message holds an image block.
func hasImage(m providers.Message) bool {
	for _, b := range m.Blocks {
		if _, ok := b.(providers.ImageBlock); ok {
			return true
		}
	}
	return false
}

func plainText(m providers.Message) string {
	var b strings.Builder
	for _, bl := range m.Blocks {
		if tb, ok := bl.(providers.TextBlock); ok && tb.CacheBreakpoint {
			for _, bl := range m.Blocks {
				if tb, ok := bl.(providers.TextBlock); ok {
					b.WriteString(tb.Text)
				}
			}
			return b.String()
		}
	}
	return m.Text()
}
