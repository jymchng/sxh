package application

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
)

// IsBackgroundSession reports a background session (Claude Code's bg
// job: `sxh --bg`, or a session the agents view dispatched).
func IsBackgroundSession(sess *session.Session) bool {
	return sess != nil && sess.Config[ConfigBackground] == "true"
}

// JobStateComplete makes the request of Claude Code's background-session
// state classifier ("agent_classifier") for a session: the session's
// provider, the small, fast model, no thinking, and at most maxTokens of
// answer. system holds the system blocks; the answer's text is returned.
// The state.json writer (internal/homestore) calls it for background
// sessions (owner decision OWN-036).
func (s *Services) JobStateComplete(ctx context.Context, sessionID string, system []string, prompt string, maxTokens int) (string, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return "", err
	}
	return s.helperComplete(ctx, sess, providers.Request{
		System:    strings.Join(system, "\n\n"),
		Messages:  []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: prompt}}}},
		Thinking:  providers.ThinkingDisabled,
		MaxTokens: maxTokens,
	})
}
