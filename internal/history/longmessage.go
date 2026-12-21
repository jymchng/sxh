package history

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// One very long user message (Claude Code 2.1.353, D352-21; capture
// docs/cc-parity/captures/cc-2.1.353/long-message). Each request the
// provider refuses as too long is counted against the user's message
// that is most of the conversation; from the second refusal on, the
// requests that follow send that message cut (agent.ContentLongCut): a
// reminder, its first and last 2000 characters around a marker. Claude
// Code's turn 1 and turn 2 send it whole, turn 3 cut.

// contentTooLongRefusals is the user_message content field counting the
// refused requests that held the message.
const contentTooLongRefusals = "too_long_refusals"

// longCutAfter is the refusal that makes the message go cut.
const longCutAfter = 2

// noteTooLongMessage counts the refusal against the conversation's
// longest user message and marks it to be cut at longCutAfter.
func (m *Module) noteTooLongMessage(ctx context.Context, view []conversation.Item) {
	it := longUserMessage(m, view)
	if it == nil {
		return
	}
	var c map[string]json.RawMessage
	if json.Unmarshal(it.Content, &c) != nil {
		return
	}
	var n int
	_ = json.Unmarshal(c[contentTooLongRefusals], &n)
	n++
	c[contentTooLongRefusals], _ = json.Marshal(n)
	if n >= longCutAfter {
		c[agent.ContentLongCut] = json.RawMessage("true")
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return
	}
	if err := (sqlite.InteractionRepo{}).SetItemContentTx(ctx, m.svc.DB().SQL(), it.ID, raw); err != nil {
		m.svc.Logger().Warn("history: note a too long message", "item", it.ID, "err", err)
	}
}

// longUserMessage is the user's prompt that is most of the conversation
// and long enough to cut (nil when there is none, or it goes cut already).
func longUserMessage(m *Module, view []conversation.Item) *conversation.Item {
	var best *conversation.Item
	bestLen := 0
	for i := range view {
		it := &view[i]
		if it.Type != conversation.UserMessage {
			continue
		}
		var c struct {
			Text    string          `json:"text"`
			Source  string          `json:"source"`
			Command json.RawMessage `json:"slash_command"`
			LongCut bool            `json:"long_cut"`
		}
		if it.Decode(&c) != nil || c.Source != "" && c.Source != "user" || len(c.Command) > 0 && string(c.Command) != "null" {
			continue
		}
		if n := agent.LongTextUnits(c.Text); n > bestLen {
			if c.LongCut {
				best, bestLen = nil, n
				continue
			}
			best, bestLen = it, n
		}
	}
	if best == nil || bestLen <= 2*agent.LongCutKeep {
		return nil
	}
	var c struct {
		Text string `json:"text"`
	}
	_ = best.Decode(&c)
	if EstimateText(c.Text)*2 < EstimateMessages(m.svc.HistoryMessages(view)) {
		return nil // not most of the conversation
	}
	return best
}

// userPrompts counts the prompts of a view (user messages that are not
// a command's record).
func userPrompts(view []conversation.Item) int {
	n := 0
	for _, it := range view {
		if it.Type == conversation.UserMessage {
			n++
		}
	}
	return n
}

// lastPromptPlan plans the compaction of a conversation the model has
// not answered: every prompt but the last is summarized.
func lastPromptPlan(view []conversation.Item) compactPlan {
	last := -1
	for i, it := range view {
		if it.Type == conversation.UserMessage {
			last = i
		}
	}
	if last <= 0 {
		return compactPlan{}
	}
	return compactPlan{from: 1, through: lastSeq(view[:last]), items: append([]conversation.Item(nil), view[:last]...)}
}

// Compaction error codes of Claude Code's stream-json status message
// (compact_error), carried by the failed phase of session.compacting.
const (
	// CompactErrorTooFewGroups: too little to summarize (two prompts,
	// no answer).
	CompactErrorTooFewGroups = "too_few_groups"
	// CompactErrorExhausted: the summary request itself was refused.
	CompactErrorExhausted = "exhausted"
)

// tooLongView is the session's current view.
func (m *Module) tooLongView(ctx context.Context, sessionID string) []conversation.Item {
	visible, err := m.hist.VisibleTx(ctx, m.svc.DB().SQL(), sessionID)
	if err != nil {
		return nil
	}
	return View(visible)
}
