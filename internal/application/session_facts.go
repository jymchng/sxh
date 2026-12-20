package application

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// firstPromptLimit bounds SessionFirstPrompt: a picker row shows one
// line.
const firstPromptLimit = 400

// SessionFirstPrompt returns the session's first user message, cut to a
// few hundred characters (false when it has none: nothing was ever asked
// in it). Claude Code's /resume picker reads the same from a
// transcript's head: it titles a session nobody named with it and leaves
// out a session without one (session.list {facts}).
func (s *Services) SessionFirstPrompt(ctx context.Context, sessionID string) (string, bool) {
	var raw string
	err := s.db.SQL().QueryRowContext(ctx, `SELECT content FROM conversation_items
		WHERE session_id = ? AND type = ? AND rewound_at IS NULL ORDER BY seq LIMIT 1`,
		sessionID, string(conversation.UserMessage)).Scan(&raw)
	if err != nil {
		return "", false
	}
	var c struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal([]byte(raw), &c)
	text := strings.TrimSpace(c.Text)
	if r := []rune(text); len(r) > firstPromptLimit {
		text = string(r[:firstPromptLimit])
	}
	return text, true
}
