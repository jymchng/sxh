package application

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Stop reminders (Claude Code 2.1.353, D353-21; live, captures
// cc-2.1.353/stop-reminders). After the user stops a turn (Esc), the
// next turn must not take the stopped work up again by itself:
//
//   - a prompt the user had queued before the stop runs next, with a
//     reminder that it was written before the stop and does not answer
//     it (agent.StopReminderQueued);
//   - a turn nobody typed (a background task's report, a wake-up, an
//     active goal's next step) gets a reminder that the user stopped the
//     work and has not written since (agent.StopReminderNoUser; or
//     agent.StopReminderNoReply when the stopped turn had not answered
//     at all), for as long as the user has not written.
//
// A "No" at a permission prompt is not such a stop (live: no reminder),
// and neither is a message the user writes after the stop. The reminder
// is a field of the turn's user_message item (stop_reminder), which the
// history builder turns into the text block after the message, so
// clients show nothing for it.

// stopReminderWindow is how many of the session's newest items are read
// to find the stop: a stop further back than that has been followed by
// other work.
const stopReminderWindow = 40

// stopReminderFor decides the reminder of a starting turn ("" for none).
func (s *Services) stopReminderFor(ctx context.Context, sess *session.Session, tr *turn.Turn) string {
	if sess == nil || sess.Kind == session.KindSubagent || tr.Kind() != turn.KindAgent {
		return ""
	}
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT type, content, turn_id, created_at FROM conversation_items
		WHERE session_id = ? AND rewound_at IS NULL ORDER BY seq DESC LIMIT ?`, sess.ID, stopReminderWindow)
	if err != nil {
		return ""
	}
	defer rows.Close()
	stoppedTurn, stoppedAt, replied := "", int64(0), false
	for rows.Next() {
		var typ, raw, turnID string
		var at int64
		if rows.Scan(&typ, &raw, &turnID, &at) != nil {
			return ""
		}
		if stoppedTurn != "" {
			// Older items: did the stopped turn answer anything?
			if turnID == stoppedTurn && (typ == string(conversation.AssistantMessage) || typ == string(conversation.ToolCall)) {
				replied = true
			}
			continue
		}
		var c struct {
			Source string `json:"source"`
			Stop   bool   `json:"stop"`
		}
		_ = json.Unmarshal([]byte(raw), &c)
		switch conversation.ItemType(typ) {
		case conversation.Context:
			if c.Source == agent.ContextSourceInterrupt {
				if !c.Stop {
					return "" // a refusal ended the turn, not a stop
				}
				stoppedTurn, stoppedAt = turnID, at
			}
		case conversation.UserMessage:
			if c.Source == "" || c.Source == SourceUser {
				return "" // the user has written since any stop
			}
		}
	}
	if stoppedTurn == "" || stoppedTurn == tr.ID {
		return ""
	}
	if src := tr.Metadata[turn.MetaSource]; src == "" || src == SourceUser {
		if isCommandTurn(tr) || tr.CreatedAt.UnixNano() >= stoppedAt {
			return "" // written after the stop: it answers it
		}
		return agent.StopReminderQueued
	}
	if !replied {
		return agent.StopReminderNoReply
	}
	return agent.StopReminderNoUser
}

// withStopReminder records the reminder kind in a user_message item.
func withStopReminder(it *conversation.Item, kind string) {
	if it == nil || kind == "" || it.Type != conversation.UserMessage {
		return
	}
	var c map[string]json.RawMessage
	if json.Unmarshal(it.Content, &c) != nil {
		return
	}
	c["stop_reminder"], _ = json.Marshal(kind)
	if raw, err := json.Marshal(c); err == nil {
		it.Content = raw
	}
}
