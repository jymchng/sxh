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

// sideQuerySystem is the instruction block of a side question, Claude
// Code's text to the letter (2.1.353, live capture
// docs/cc-parity/captures/cc-2.1.353/btw/cc-btw-request.json; the same
// in 2.1.351 and 2.1.352). It travels in the question's user message,
// before the question as typed: the system prompt stays the
// conversation's, so the request reads the conversation's prompt cache.
// The tools are sent too (the cached prefix), but a tool call is not run
// (sideToolCallAnswer).
const sideQuerySystem = `<system-reminder>This is a side question from the user. You must answer this question directly in a single response.

IMPORTANT CONTEXT:
- You are a separate, lightweight agent spawned to answer this one question
- The main agent is NOT interrupted - it continues working independently in the background
- You share the conversation context but are a completely separate instance
- Do NOT reference being interrupted or what you were "previously doing" - that framing is incorrect

CRITICAL CONSTRAINTS:
- You have NO tools available - you cannot read files, run commands, search, or take any actions
- Do NOT write tool calls or tool output as text (for example invoke or function_calls XML blocks) - nothing you write here is executed; if answering would need reading files, running commands, or searching, say that can't be checked from a side question and suggest asking in the main conversation
- This is a one-off response - there will be no follow-up turns
- You can ONLY provide information based on what you already know from the conversation context
- NEVER say things like "Let me try...", "I'll now...", "Let me check...", or promise to take any action
- If you don't know the answer, say so - do not offer to look it up or investigate

Simply answer the question with the information you have.</system-reminder>

`

// SideToolCallAnswer is what a side question answers when the model
// called a tool and wrote no text (Claude Code 2.1.352 and 2.1.353,
// live; 2.1.351 said "(The model tried to call <tool> instead of
// answering directly. Try rephrasing or ask in the main
// conversation.)").
func SideToolCallAnswer(tool string) string {
	return "(Side questions can't run tools. Claude tried to call " + tool + " instead of answering directly. Try rephrasing or ask in the main conversation.)"
}

// SideErrorAnswer is what a side question answers when its request
// failed: Claude Code's API error message in brackets ("(API error: 400
// <message>)" for the main conversation's "API Error: 400 <message>";
// 2.1.353, live).
func SideErrorAnswer(err error) string {
	text := ""
	if m, ok := providers.DescribeAPIError(err); ok {
		text = m.Text
	} else if pe, ok := providers.AsError(err); ok {
		text = pe.Msg
	} else {
		text = err.Error()
	}
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), providers.APIErrorPrefix+":"))
	return "(API error: " + text + ")"
}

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
	// Synthetic: the answer is the daemon's text in place of the model's
	// (the request failed, or the model called a tool instead of
	// answering; feature side_query_synthetic). Claude Code shows such
	// an answer but neither forks from it nor keeps it in the side
	// questions' history.
	Synthetic bool `json:"synthetic,omitempty"`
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
	question := []providers.ContentBlock{providers.TextBlock{Text: sideQuerySystem}, providers.TextBlock{Text: q}}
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
	if !helper {
		// A side question carries what the conversation's own requests
		// carry (thinking, output_config, context_management, the betas,
		// metadata and, in auto mode, the safeguards), as Claude Code's
		// does (2.1.353, live).
		m.shapeFork(ctx, opts.SessionID, p.ProviderName, &req)
		req.Compaction, req.Fork = false, true
		m.svc.ShapeSideRequest(ctx, opts.SessionID, &req)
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
		called   []providers.ToolUseBlock
	)
	for attempt := 0; ; attempt++ {
		answer, called, usage, err = completeCalls(qctx, p.Provider, req, func(d string) {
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
		if helper {
			return nil, err
		}
		// Claude Code answers a failed side question with the error in
		// brackets.
		return &SideQueryResult{QueryID: opts.QueryID, Answer: SideErrorAnswer(err), Provider: p.ProviderName, Model: p.Model, Synthetic: true}, nil
	}
	text := strings.TrimSpace(answer)
	synthetic := false
	if text == "" && len(called) > 0 && !helper {
		// The tools are in the request for the cache's sake only.
		text, synthetic = SideToolCallAnswer(called[0].Name), true
	}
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
	out := &SideQueryResult{QueryID: opts.QueryID, Answer: text, Provider: p.ProviderName, Model: p.Model, Synthetic: synthetic}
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

// completeCalls is Complete that also returns the tool calls of the
// response (none of them is run).
func completeCalls(ctx context.Context, prov providers.Provider, req providers.Request, onDelta func(string)) (string, []providers.ToolUseBlock, *providers.Usage, error) {
	stream, err := prov.CreateResponse(ctx, req)
	if err != nil {
		return "", nil, nil, fmt.Errorf("history: provider %s: %w", prov.Name(), err)
	}
	defer stream.Close()
	var (
		streamed strings.Builder
		final    string
		calls    []providers.ToolUseBlock
		usage    *providers.Usage
	)
	for {
		ev, err := stream.Next(ctx)
		if err != nil {
			if errors.Is(err, providers.ErrStreamClosed) {
				break
			}
			return "", nil, usage, fmt.Errorf("history: stream: %w", err)
		}
		switch ev.Kind {
		case providers.EventDelta:
			streamed.WriteString(ev.Delta)
			if onDelta != nil && ev.Delta != "" {
				onDelta(ev.Delta)
			}
		case providers.EventMessageComplete:
			if ev.Message != nil {
				final, calls = ev.Message.Text(), ev.Message.ToolUses()
			}
			if ev.Usage != nil {
				usage = ev.Usage
			}
		case providers.EventError:
			if ev.Err != nil {
				return "", nil, usage, fmt.Errorf("history: stream: %w", ev.Err)
			}
			return "", nil, usage, errors.New("history: stream failed")
		}
	}
	if final != "" {
		return final, calls, usage, nil
	}
	return streamed.String(), calls, usage, nil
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
