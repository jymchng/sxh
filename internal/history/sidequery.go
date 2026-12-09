package history

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
)

// Side questions (/btw): answered from the session's current context with
// the session model, never stored in the conversation and without durable
// events. The answer streams as ephemeral side_query.delta.

// sideQuerySystem is appended to the session's system prompt.
// It travels in the question's user message, as Claude Code's /btw
// sends its instructions: the system prompt stays the conversation's, so
// the request reads the conversation's prompt cache.
const sideQuerySystem = "<system-reminder>\nThe user is asking a side question while the main task continues. " +
	"Answer it directly and briefly from the conversation so far. Do not call tools and do not " +
	"continue the main task; this answer is not part of the conversation.\n</system-reminder>"

// sideQueryPrefix marks the question in the request.
const sideQueryPrefix = "Side question (answer only this; it is not part of the task): "

// ErrSideQueryCancelled is returned for a cancelled side query.
var ErrSideQueryCancelled = errors.New("side query cancelled")

type sideQuery struct {
	id, sessionID, clientID string
	cancel                  context.CancelFunc
}

// SideQueryOptions is one session.side_query request.
type SideQueryOptions struct {
	SessionID string
	Question  string
	QueryID   string
	ClientID  string
	// Purpose is a side_query_purpose: "" or side_question (/btw),
	// prompt_suggestion or away_summary (the daemon's own prompts; no
	// question).
	Purpose string
}

// SideQueryResult is the answer to a side question.
type SideQueryResult struct {
	QueryID  string          `json:"query_id"`
	Answer   string          `json:"answer"`
	Provider string          `json:"provider"`
	Model    string          `json:"model"`
	Usage    *SideQueryUsage `json:"usage,omitempty"`
}

// SideQueryUsage is the provider-reported usage of a side query.
type SideQueryUsage struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64 `json:"cache_write_tokens,omitempty"`
}

// SideQuery answers a side question. It blocks for the model call; cancel
// it through ctx or CancelSideQuery.
func (m *Module) SideQuery(ctx context.Context, opts SideQueryOptions) (*SideQueryResult, error) {
	q := strings.TrimSpace(opts.Question)
	if !ValidPurpose(opts.Purpose) {
		return nil, fmt.Errorf("%w: unknown purpose %q", errInvalid, opts.Purpose)
	}
	helper := opts.Purpose == PurposePromptSuggestion || opts.Purpose == PurposeAwaySummary
	if q == "" && !helper {
		return nil, fmt.Errorf("%w: question is required", errInvalid)
	}
	if opts.QueryID == "" {
		opts.QueryID = domain.NewID("sq")
	}
	p, err := m.svc.PreviewRequest(ctx, opts.SessionID)
	if err != nil {
		return nil, err
	}
	qctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.mu.Lock()
	if _, dup := m.queries[opts.QueryID]; dup {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: query_id %s is already running", errInvalid, opts.QueryID)
	}
	m.queries[opts.QueryID] = &sideQuery{id: opts.QueryID, sessionID: opts.SessionID, clientID: opts.ClientID, cancel: cancel}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.queries, opts.QueryID)
		m.mu.Unlock()
	}()

	msgs := closedToolRounds(p.Messages)
	question := []providers.ContentBlock{providers.TextBlock{Text: sideQuerySystem}, providers.TextBlock{Text: sideQueryPrefix + q}}
	switch opts.Purpose {
	case PurposePromptSuggestion:
		question = []providers.ContentBlock{providers.TextBlock{Text: promptSuggestionPrompt}}
	case PurposeAwaySummary:
		question = []providers.ContentBlock{providers.TextBlock{Text: awaySummaryPrompt}}
	}
	if n := len(msgs); n > 0 && msgs[n-1].Role == providers.RoleUser {
		last := msgs[n-1]
		last.Blocks = append(append([]providers.ContentBlock(nil), last.Blocks...), question...)
		msgs[n-1] = last
	} else {
		msgs = append(msgs, providers.Message{Role: providers.RoleUser, Blocks: question})
	}
	// The conversation's system, tools and messages, then the question:
	// a fork of the conversation that nobody continues from, so it reads
	// the conversation's cache and writes none (Claude Code's /btw).
	cache := p.Cache
	cache.SkipWrite = true
	req := providers.Request{
		Model: p.Model, System: p.System, SystemBlocks: p.SystemBlocks, Messages: msgs, Tools: p.Tools, Effort: p.Effort,
		Cache: cache,
	}
	ev := m.svc.Events()
	// A retryable failure before any text streamed is sent again on the
	// provider's retry schedule, each retry announced (Claude Code's /btw
	// "retrying in Ns · attempt N/M").
	policy := providers.DefaultRetryPolicy()
	if pol, ok := providers.PolicyOf(p.Provider); ok {
		policy = pol
	}
	var (
		answer   string
		usage    *providers.Usage
		streamed bool
	)
	for attempt := 0; ; attempt++ {
		answer, usage, err = Complete(qctx, p.Provider, req, func(d string) {
			streamed = true
			ev.Ephemeral(ctx, opts.SessionID, event.SideQueryDelta, map[string]any{
				"session_id": opts.SessionID, "query_id": opts.QueryID, "client_id": opts.ClientID, "delta": d,
			})
		})
		pe, ok := providers.AsError(err)
		if err == nil || streamed || qctx.Err() != nil || !ok || !pe.Retryable || attempt >= policy.MaxRetries {
			break
		}
		delay, ok := policy.Delay(attempt+1, err)
		if !ok {
			break
		}
		retrying := map[string]any{
			"session_id": opts.SessionID, "query_id": opts.QueryID, "client_id": opts.ClientID,
			"attempt": attempt + 1, "max_retries": policy.MaxRetries, "retry_delay_ms": delay.Milliseconds(),
			"kind": string(pe.Kind), "error": pe.Msg,
		}
		if pe.StatusCode > 0 {
			retrying["error_status"] = pe.StatusCode
		}
		ev.Ephemeral(ctx, opts.SessionID, event.SideQueryRetrying, retrying)
		select {
		case <-qctx.Done():
		case <-time.After(delay):
		}
	}
	if err != nil {
		if qctx.Err() != nil {
			return nil, ErrSideQueryCancelled
		}
		return nil, err
	}
	text := strings.TrimSpace(answer)
	switch opts.Purpose {
	case PurposePromptSuggestion:
		text = cleanSuggestion(text)
	case PurposeAwaySummary:
		text = capRecap(text)
	}
	// Claude Code runs a side question as an agent of its own, whose end
	// runs the SubagentStop hooks.
	if h := m.svc.SideAgentHooks(); h != nil {
		h.RunSideAgentStop(context.WithoutCancel(ctx), opts.SessionID, opts.QueryID, strings.TrimSpace(answer))
	}
	out := &SideQueryResult{QueryID: opts.QueryID, Answer: text, Provider: p.ProviderName, Model: p.Model}
	if usage != nil && !usage.IsZero() {
		// The tokens count in the session's usage and cost, as every
		// request of Claude Code's does (purpose: the side query's).
		purpose := opts.Purpose
		if purpose == "" {
			purpose = PurposeSideQuestion
		}
		_ = ev.Durable(context.WithoutCancel(ctx), opts.SessionID, event.UsageRecorded, map[string]any{
			"turn_id": "", "iteration": 0, "provider": p.ProviderName, "model": p.Model,
			"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens,
			"cache_read_tokens": usage.CacheReadTokens, "cache_write_tokens": usage.CacheWriteTokens, "cache_write_1h_tokens": usage.CacheWrite1hTokens,
			"stop_reason": "", "purpose": purpose, "query_id": opts.QueryID,
		})
	}
	if usage != nil {
		out.Usage = &SideQueryUsage{
			InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
			CacheReadTokens: usage.CacheReadTokens, CacheWriteTokens: usage.CacheWriteTokens,
		}
	}
	return out, nil
}

// CancelSideQuery cancels a running side query of a session.
func (m *Module) CancelSideQuery(sessionID, queryID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	q, ok := m.queries[queryID]
	if !ok || q.sessionID != sessionID {
		return false
	}
	q.cancel()
	return true
}

// closedToolRounds drops tool calls that have no result yet (a turn in
// the middle of a tool round) and the tool results without their call, so
// the request is valid for every provider.
func closedToolRounds(msgs []providers.Message) []providers.Message {
	results := map[string]bool{}
	calls := map[string]bool{}
	for _, m := range msgs {
		for _, b := range m.Blocks {
			switch v := b.(type) {
			case providers.ToolResultBlock:
				results[v.CallID] = true
			case providers.ToolUseBlock:
				calls[v.CallID] = true
			}
		}
	}
	out := make([]providers.Message, 0, len(msgs))
	for _, m := range msgs {
		var blocks []providers.ContentBlock
		for _, b := range m.Blocks {
			switch v := b.(type) {
			case providers.ToolUseBlock:
				if !results[v.CallID] {
					continue
				}
			case providers.ToolResultBlock:
				if !calls[v.CallID] {
					continue
				}
			}
			blocks = append(blocks, b)
		}
		if len(blocks) == 0 {
			continue
		}
		m.Blocks = blocks
		out = append(out, m)
	}
	return out
}
