package transcript

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Chat view (Claude Code's brief-only view: defaultView "chat", --brief).
// In brief mode the model writes to the user with the SendUserMessage
// tool. The chat view shows the conversation as messages: each prompt
// under a "You" label and each SendUserMessage under a "Claude" label,
// with the time they were sent. Other tool calls and reasoning are
// hidden, and so is a turn's plain text when the turn sent a message
// (Claude Code's filter: text shows only in turns that sent none). The
// detailed view (ctrl+o, Claude Code's transcript mode) shows everything.

// BriefTool is the tool the model sends its messages with in brief mode.
const BriefTool = "SendUserMessage"

// chatView reports whether a render uses the chat view's layout.
func chatView(c RenderCtx) bool { return c.O.Chat && !c.O.Detailed }

// chatBlocks filters the block list for the chat view.
func chatBlocks(in []block) []block {
	keep := chatKeep(in)
	out := in[:0:0]
	for i, b := range in {
		if keep[i] {
			out = append(out, b)
		}
	}
	return out
}

// chatKeep reports, per block, whether the chat view keeps it.
func chatKeep(in []block) []bool {
	sent := map[string]bool{}
	for _, b := range in {
		if b.kind == blockItem && b.item.Type == state.ItemToolCall {
			if _, n, _ := toolCall(b.item); n == BriefTool {
				sent[b.turnID] = true
			}
		}
	}
	keep := make([]bool, len(in))
	for i, b := range in {
		switch b.kind {
		case blockThought:
			continue
		case blockItem:
			switch it := b.item; it.Type {
			case state.ItemReasoning, state.ItemToolResult:
				continue
			case state.ItemToolCall:
				if _, n, _ := toolCall(it); n != BriefTool {
					continue
				}
			case state.ItemAssistant:
				if sent[b.turnID] {
					continue
				}
			}
		}
		keep[i] = true
	}
	return keep
}

// renderBrief renders a SendUserMessage call: nothing until it is sent,
// then its message, as an assistant message ("● text") or, in the chat
// view, under the "Claude" label. A failed call keeps the tool row
// (ok false).
func renderBrief(it *state.Item, c RenderCtx) ([]string, bool) {
	cid, name, args := toolCall(it)
	if name != BriefTool || it.Missing {
		return nil, false
	}
	var res *state.Item
	if c.S != nil && cid != "" {
		res = c.S.ToolResult(cid)
	}
	if res == nil {
		return nil, true
	}
	if _, _, failed := res.ToolResult(); failed {
		return nil, false
	}
	var in struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(args, &in)
	if strings.TrimSpace(in.Message) == "" {
		return nil, true
	}
	if !chatView(c) {
		return bulletMarkdown(in.Message, c), true
	}
	at := res.CreatedAt
	if at.IsZero() {
		at = it.CreatedAt
	}
	return chatMessage("Claude", theme.BriefLabelClaude, at, in.Message, c), true
}

// renderChatPrompt renders a user prompt in the chat view.
func renderChatPrompt(it *state.Item, c RenderCtx) []string {
	return chatMessage("You", theme.BriefLabelYou, it.CreatedAt, it.Text(), c)
}

// chatMessage is a labelled message: "  Claude Monday 3:04 PM", then
// the Markdown text, all two columns in.
func chatMessage(label string, tok theme.Token, at time.Time, text string, c RenderCtx) []string {
	th := c.O.Theme
	pad := plainSpan("  ")
	head := sline{pad, tokSpan(th, tok, label)}
	if !at.IsZero() {
		now := c.O.Now
		if now.IsZero() {
			now = time.Now()
		}
		head = append(head, tokSpan(th, theme.Subtle, " "+c.O.Clock.Stamp(at, now)))
	}
	out := []sline{head}
	md := renderMarkdown(term.Sanitize(strings.TrimRight(text, "\n "), term.Markdown), c.W-2, th, c.O.Glyphs, mdOpts{links: c.O.Hyperlinks, noSyntax: c.O.NoSyntax, prose: c.O.MaxProseWidth, wide: c.wide})
	for _, l := range md {
		if len(l) > 0 {
			l = l.prefixed(pad)
		}
		out = append(out, l)
	}
	return fitLines(out, c.W)
}
