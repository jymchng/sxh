package anthropic

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// LocateMedia implements providers.MediaLocator: it walks the messages
// as CreateResponse sends them (system messages placed, empty messages
// left out, input taken at a tool round joined to the message of the
// results) and returns the ordinal of the picture or document at the
// refusal's indexes.
func (a *Adapter) LocateMedia(ctx context.Context, req providers.Request, r providers.MediaRefusal) (int, bool) {
	if !r.Located {
		return 0, false
	}
	model := req.Model
	if model == "" {
		model = a.model
	}
	msgs := req.Messages
	if !providers.AcceptsMidConversationSystem(model, netx.LookupFor(ctx)) {
		msgs = providers.LegacyReminders(msgs)
	} else {
		msgs = providers.PlaceSystemMessages(msgs)
	}
	// wire: per sent message, per content block, the ordinals of its
	// media (one for an image block, one per sent part of a result; -1
	// for a part that is not media).
	var wire [][][]int
	results := []bool{} // the sent message holds a tool result
	ordinal := 0
	for _, m := range msgs {
		if m.Role == providers.RoleSystem {
			if strings.TrimSpace(m.Text()) != "" {
				wire, results = append(wire, [][]int{nil}), append(results, false)
			}
			continue
		}
		var content [][]int
		user, holds := m.Role != providers.RoleAssistant, false
		for _, b := range m.Blocks {
			switch tb := b.(type) {
			case providers.TextBlock, providers.ToolUseBlock:
				content = append(content, nil)
			case providers.ImageBlock:
				content = append(content, []int{ordinal})
				ordinal++
			case providers.ToolResultBlock:
				user, holds = true, true
				var parts []int
				if tb.HasMedia() {
					for _, p := range tb.Parts {
						switch {
						case p.Type == "image" || p.Type == "document":
							parts = append(parts, ordinal)
							ordinal++
						case strings.TrimSpace(p.Text) != "":
							parts = append(parts, -1)
						}
					}
				}
				content = append(content, parts)
			}
		}
		if len(content) == 0 {
			continue
		}
		if n := len(wire); user && n > 0 && results[n-1] {
			wire[n-1] = append(wire[n-1], content...)
			continue
		}
		wire, results = append(wire, content), append(results, holds)
	}
	if r.MessageIdx >= len(wire) || r.ContentIdx >= len(wire[r.MessageIdx]) {
		return 0, false
	}
	at := wire[r.MessageIdx][r.ContentIdx]
	idx := 0
	if r.Nested {
		idx = r.NestedIdx
	}
	if idx >= len(at) || at[idx] < 0 {
		return 0, false
	}
	return at[idx], true
}
