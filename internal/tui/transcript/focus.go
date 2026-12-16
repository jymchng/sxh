package transcript

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Focus view (/focus, TERM-10): only the current turn: its prompt, one
// line summarising the tool calls (with diff stats and sub-agents), and
// the final response, plus the summary row and the live stream.

// focusBlocks filters the block list for the focus view.
func (m *Model) focusBlocks(in []block) []block {
	u := -1
	for i := len(in) - 1; i >= 0; i-- {
		if in[i].kind == blockItem && in[i].item.Type == state.ItemUser {
			u = i
			break
		}
	}
	if u < 0 {
		return in
	}
	var tools []*state.Item
	lastTool := u
	for i := u + 1; i < len(in); i++ {
		b := &in[i]
		switch b.kind {
		case blockGroup:
			for j := range b.members {
				if mb := &b.members[j]; mb.kind == blockItem && mb.item.Type == state.ItemToolCall {
					tools = append(tools, mb.item)
				}
			}
			lastTool = i
		case blockItem:
			if b.item.Type == state.ItemToolCall {
				tools = append(tools, b.item)
				lastTool = i
			}
		}
	}
	out := []block{in[u]}
	if len(tools) > 0 {
		out = append(out, block{key: "focus:" + in[u].key, kind: blockFocus, turnID: in[u].turnID, focus: tools, trev: in[u].trev, tn: in[u].tn})
	}
	for i := lastTool + 1; i < len(in); i++ {
		b := in[i]
		switch {
		case b.kind == blockSummary, b.kind == blockStream:
			out = append(out, b)
		case b.kind == blockItem && (b.item.Type == state.ItemAssistant || b.item.Type == state.ItemSystem):
			out = append(out, b)
		}
	}
	return out
}

// renderFocus renders "  ⎿  4 tool calls · Read ×2 · Update ×1 (+4 −1) ·
// Bash ×1".
func (m *Model) renderFocus(b *block, c RenderCtx) []string {
	type tally struct {
		n, add, del int
	}
	var order []string
	counts := map[string]*tally{}
	agents := 0
	for _, it := range b.focus {
		_, name, args := toolCall(it)
		title, _ := toolTitle(name, args)
		title = term.Sanitize(title, term.Inline)
		if name == "Agent" || name == "task" || name == "spawn_agent" || name == "agent" {
			agents++
		}
		t := counts[title]
		if t == nil {
			t = &tally{}
			counts[title] = t
			order = append(order, title)
		}
		t.n++
		switch name {
		case "Edit":
			for _, op := range lineDiff(splitLines(argString(args, "old_string")), splitLines(argString(args, "new_string"))) {
				switch op.kind {
				case '+':
					t.add++
				case '-':
					t.del++
				}
			}
		case "Write":
			t.add += len(splitLines(argString(args, "content")))
		}
	}
	g := c.O.Glyphs
	parts := []string{plural(len(b.focus), "tool call")}
	if agents > 0 {
		parts = append(parts, plural(agents, "agent")+" launched")
	}
	for _, title := range order {
		t := counts[title]
		p := title + " ×" + itoa(t.n)
		if t.add > 0 || t.del > 0 {
			p += " (+" + itoa(t.add) + " −" + itoa(t.del) + ")"
		}
		parts = append(parts, p)
	}
	txt := strings.Join(parts, " "+g.Sep+" ")
	rows := wrapSpans([]span{{text: txt, sp: c.O.Theme.Spec(theme.Subtle)}}, c.W-ResultIndent, c.W-ResultIndent)
	return fitLines(resultBlock(rows, c), c.W)
}
