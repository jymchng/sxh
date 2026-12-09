package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/providers"
)

// HookEffort is the effort level hooks receive (effort.level and
// CLAUDE_EFFORT) as Claude Code 2.1.337 computes it: the session's
// effective effort, "high" when none is set, and nothing for a model
// that takes no effort.
func (s *Services) HookEffort(ctx context.Context, sessionID string) string {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return ""
	}
	provider, model := s.ModelSelection(sess)
	if model == "" {
		return ""
	}
	if effort, _, _ := providers.GuessCapabilities(s.ProviderType(provider), model); !effort {
		return ""
	}
	if e := s.settingsEffort(sess, model); e != "" {
		return e
	}
	return "high"
}

// DeliverHookNotice hands a hook's <task-notification> (an asyncRewake
// hook that exited with code 2) to its session: a turn starts when the
// session is idle, else it waits for the next one.
func (s *Services) DeliverHookNotice(ctx context.Context, sessionID, text string) error {
	_, err := s.deliverNotice(ctx, sessionID, text, "hook", nil)
	return err
}

// RunningBackgroundAgents counts the session's running background
// subagents (an idle_prompt notification waits for them).
func (s *Services) RunningBackgroundAgents(ctx context.Context, sessionID string) int {
	return s.runningBackgroundAgents(ctx, sessionID)
}
