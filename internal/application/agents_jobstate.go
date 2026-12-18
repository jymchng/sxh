package application

import (
	"context"
	"errors"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
)

// IsBackgroundSession reports a background session (Claude Code's bg
// job: `sxh --bg`, or a session the agents view dispatched).
func IsBackgroundSession(sess *session.Session) bool {
	return sess != nil && sess.Config[ConfigBackground] == "true"
}

// errJobStateDetailOff refuses the classifier request when
// agents.job_state_detail is false: the writer then keeps its heuristic.
var errJobStateDetailOff = errors.New("agents.job_state_detail is off")

// JobStateComplete makes the request of Claude Code's background-session
// state classifier ("agent_classifier") for a session. Claude Code
// 2.1.351 asks the session's own model (parity probe 2026-12-18,
// docs/cc-parity/captures/cc-2.1.351/hubstate): the request carries the
// model, max_tokens, the system blocks (each a cache breakpoint), one
// user message and the metadata, with no thinking and no effort. system
// holds the system blocks; the answer's text is returned. The
// state.json writer (internal/homestore) calls it for background
// sessions (owner decision OWN-036).
func (s *Services) JobStateComplete(ctx context.Context, sessionID string, system []string, prompt string, maxTokens int) (string, error) {
	if !s.cfg.Agents.JobStateDetailOn() {
		return "", errJobStateDetailOff
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return "", err
	}
	ms, err := s.modelSettingsNoCache(sess)
	if err != nil {
		return "", err
	}
	ctx = s.WithSessionEnv(ctx, sess)
	blocks := make([]providers.SystemBlock, 0, len(system))
	for _, t := range system {
		blocks = append(blocks, providers.SystemBlock{Text: t, Cache: true})
	}
	req := providers.Request{
		Model:        ms.Model,
		System:       strings.Join(system, ""),
		SystemBlocks: blocks,
		Cache:        providers.PromptCache{On: true, SkipWrite: true}, // breakpoints on the system blocks only
		Messages:     []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: prompt}}}},
		Thinking:     providers.ThinkingDisabled,
		MaxTokens:    maxTokens,
		Interactive:  !ms.Headless,
		Metadata:     s.RequestMetadata(sess),
	}
	return completeText(ctx, ms.Provider, req)
}
