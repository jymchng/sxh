package application

import (
	"context"
	"errors"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// IsBackgroundSession reports a background session (Claude Code's bg
// job: `sxh --bg`, or a session the agents view dispatched).
func IsBackgroundSession(sess *session.Session) bool {
	return sess != nil && sess.Config[ConfigBackground] == "true"
}

// errJobStateDetailOff refuses the classifier request when
// agents.job_state_detail is false: the writer then keeps its heuristic.
var errJobStateDetailOff = errors.New("agents.job_state_detail is off")

// jobHelperModel is the model of a background session's status summary
// and name (Claude Code 2.1.354, probes of 2026-12-22, D354-135,
// captures/cc-2.1.354/job-names): the small, fast model where one is
// chosen or the provider is the Anthropic API itself, else the
// session's model (hookDefaultModel). A small model that takes no
// inference_geo gives way to the session's model while
// CLAUDE_CODE_EXTRA_BODY names one: the API would refuse the request.
func (s *Services) jobHelperModel(ctx context.Context, sess *session.Session, ms agent.ModelSettings) string {
	m := s.hookDefaultModel(ctx, sess, ms.Provider, ms.ProviderName, ms.Model)
	if m != ms.Model && providers.PredatesAdaptive(m) && providers.ExtraInferenceGeo(netx.LookupFor(ctx)) != "" {
		return ms.Model
	}
	return m
}

// jobHelperTokens is the answer limit of such a request: max, and
// Claude Code's reserve of 2048 for a model that may think first.
func jobHelperTokens(model string, max int) int {
	if providers.PredatesAdaptive(model) {
		return max
	}
	return max + 2048
}

// JobStateComplete makes the request of Claude Code's background-session
// state classifier ("agent_classifier") for a session. Claude Code
// 2.1.351 behind a base URL asks the session's own model (parity probe
// 2026-12-18, docs/cc-parity/captures/cc-2.1.351/hubstate;
// jobHelperModel): the request carries the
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
	model := s.jobHelperModel(ctx, sess, ms)
	req := providers.Request{
		Model:        model,
		System:       strings.Join(system, ""),
		SystemBlocks: blocks,
		Cache:        providers.PromptCache{On: true, SkipWrite: true}, // breakpoints on the system blocks only
		Messages:     []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: prompt}}}},
		Thinking:     providers.ThinkingDisabled,
		MaxTokens:    jobHelperTokens(model, maxTokens),
		ExtraGeoOnly: true,
		Interactive:  !ms.Headless,
		Metadata:     s.RequestMetadata(sess),
	}
	return completeText(ctx, ms.Provider, req)
}
