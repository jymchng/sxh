package main

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

// Headless output formats (HEAD-01): text prints the answer only; json
// prints one result object at the end (with --verbose, every message as
// one array); stream-json prints one JSON object per line: Claude Code's
// messages (headless_cc.go), ending with the same result object.

const (
	formatText       = "text"
	formatJSON       = "json"
	formatStreamJSON = "stream-json"
)

func validOutputFormat(f string) bool {
	return f == formatText || f == formatJSON || f == formatStreamJSON
}

// headlessUsage is the result's usage, with Claude Code 2.1.339's keys
// (the details sxh does not count are Claude Code's values for a
// standard request: no thinking count, no server tools, the standard
// tier and speed).
type headlessUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	OutputTokensDetails      struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
	ServerToolUse struct {
		WebSearchRequests int64 `json:"web_search_requests"`
		WebFetchRequests  int64 `json:"web_fetch_requests"`
	} `json:"server_tool_use"`
	ServiceTier   string `json:"service_tier"`
	CacheCreation struct {
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
	} `json:"cache_creation"`
	InferenceGeo   string `json:"inference_geo"`
	Iterations     []any  `json:"iterations"`
	Speed          string `json:"speed"`
	FallbackCredit any    `json:"fallback_credit"`
}

type headlessApproval struct {
	ApprovalID string `json:"approval_id"`
	Tool       string `json:"tool"`
	Subject    string `json:"subject,omitempty"`
	// Reason is the daemon's reason for asking.
	Reason string `json:"-"`
}

// sandboxOverrideReason is the daemon's reason for asking about a Bash
// call that sets dangerouslyDisableSandbox (Claude Code's decision
// reason of type "sandboxOverride"), and sandboxNetworkTool the tool
// name under which the sandbox's proxy asks about a host.
const (
	sandboxOverrideReason = "Run outside of the sandbox"
	sandboxNetworkTool    = "SandboxNetworkAccess"
)

// usageSnap reads session.usage with children; nil when unavailable.
func (r headlessRun) usageSnap(ctx context.Context) *client.SessionUsage {
	return r.usageSnapUntil(ctx, "")
}

// usageSnapUntil is the session's usage as of the end of a turn
// (session.usage until_turn, feature usage_until_turn): a turn the
// daemon started since (a background agent's notification turn) is not
// counted. An older daemon ignores the parameter.
func (r headlessRun) usageSnapUntil(ctx context.Context, turnID string) *client.SessionUsage {
	params := map[string]any{"session_id": r.sid, "include_children": true}
	if turnID != "" {
		params["until_turn"] = turnID
	}
	var u client.SessionUsage
	if err := r.link.Call(ctx, "session.usage", params, &u); err != nil {
		return nil
	}
	return &u
}

func (r headlessRun) writeLine(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = r.out.Write(append(b, '\n'))
}

// streamEvents writes sxh-daemon's own events, one line each
// (--include-sxh-events). Partial message chunks (message.delta) need
// --include-partial-messages and hook events (hook.*)
// --include-hook-events.
func (r headlessRun) streamEvents(evs []state.Event) {
	for _, e := range evs {
		if e.Type == "message.delta" && !r.partial {
			continue
		}
		if strings.HasPrefix(e.Type, "hook.") && !r.hookEvents {
			continue
		}
		r.writeLine(map[string]any{"type": "event", "event": e.Envelope})
	}
}

// result builds the result message at the end of the run.
func (r headlessRun) result(ctx context.Context, s *state.Session, turnID, subtype string, start time.Time, before *client.SessionUsage) ccResult {
	res := ccResult{
		Type: "result", Subtype: subtype, SessionID: r.sid, TurnID: turnID,
		DurationMS: time.Since(start).Milliseconds(), ModelUsage: map[string]ccModelUsage{},
		Denials: []ccDenial{}, UUID: ccUUID(r.sid, turnID, "result"), Usage: usageOf(client.UsageTotals{}),
		APIError: json.RawMessage("null"),
	}
	if r.cc != nil {
		if len(r.cc.denials) > 0 || len(r.cc.subDenials) > 0 {
			res.Denials = append(append([]ccDenial{}, r.cc.denials...), r.cc.subDenials...)
		}
		r.cc.subAdded = len(r.cc.subDenials)
		r.cc.subDenials = nil
		res.ToolCalls = r.cc.toolCallCounts()
		if r.cc.stopReason != "" {
			stop := r.cc.stopReason
			res.StopReason = &stop
		}
	}
	ref := refusalOf(s.Turn(turnID))
	if ref == nil {
		res.StructuredOutput = structuredOutput(s, turnID)
	}
	if res.StructuredOutput != nil && r.cc != nil {
		r.cc.structured = res.StructuredOutput
	}
	// A run that never called StructuredOutput ends with its text
	// (Claude Code 2.1.354); one whose calls never matched the schema
	// with an error of its own.
	if t := s.Turn(turnID); t != nil && res.Subtype == "error_during_execution" && t.Metadata["error_code"] == "structured_output" {
		res.Subtype = "error_max_structured_output_retries"
	}
	res.IsError = res.Subtype != "success"
	if res.Subtype == "error_max_structured_output_retries" {
		res.APIError = nil // absent (captures cc-2.1.354/print/structured-exhausted.txt)
	}
	res.Terminal = terminalReasons[res.Subtype]
	if r.cc != nil && r.cc.hookStopped != "" && res.Subtype == "success" {
		res.Terminal = r.cc.hookStopped // a hook's continue: false
	}
	if r.cc != nil && r.cc.hookDeferred != nil && res.Subtype == "success" {
		deferred := "tool_deferred"
		res.Deferred, res.StopReason, res.Terminal, res.APIError = r.cc.hookDeferred, &deferred, deferred, nil
	}
	hookDeferred := res.Terminal == "tool_deferred"
	if res.Subtype == "error_interrupted" {
		// Claude Code 2.1.339's interrupted print run (captured with
		// SIGINT): error_during_execution, aborted_streaming, and its
		// diagnostic of the last message, the interruption.
		res.Subtype = "error_during_execution"
		// stop_reason: the turn's last response's (a tool call's
		// "tool_use" when the turn was stopped after one; parity
		// scenarios sdk/foldint and sdk/requeue), null without one.
		stop := "null"
		if res.StopReason != nil && *res.StopReason != "" {
			stop = *res.StopReason
		}
		res.Errors = []string{"[ede_diagnostic] result_type=user last_content_type=n/a stop_reason=" + stop}
		if r.sdk != nil {
			// The SDK host's interrupt (live, captures/cc-2.1.351/
			// sdkctl/probe3.txt): the result has no api_error_status
			// (and one more turn, below).
			res.APIError = nil
		}
	}
	if !res.IsError {
		text := replyText(s, turnID)
		if r.cc != nil && r.cc.stopOverridden {
			// The run ended on the Stop hooks' last feedback, not on an
			// answer (Claude Code 2.1.358, live, oddhooks/stop-forever).
			text = ""
		}
		if res.StructuredOutput != nil {
			text = string(res.StructuredOutput) // Claude Code: the structured output as text
		}
		res.Result = &text
	} else if t := s.Turn(turnID); t != nil && res.Subtype == "error_during_execution" && t.ErrorMessage != "" {
		// A provider failure: Claude Code 2.1.339 ends the run with
		// subtype success, is_error true, terminal_reason api_error, the
		// API error text as the result and the HTTP status.
		res.Subtype, res.Terminal = "success", "api_error"
		msg := printModeErrorText(t.ErrorMessage)
		res.Result = &msg
		if res.APIErrorKind = t.Metadata["error_api"]; res.APIErrorKind == "request_too_large" {
			res.Terminal, res.Errors = "image_error", nil
		}
		res.APIErrorType = t.Metadata["error_type"]
		if st, err := strconv.Atoi(t.Metadata["error_status"]); err == nil && st > 0 {
			res.APIError = json.RawMessage(strconv.Itoa(st))
		}
		stop := "stop_sequence" // Claude Code 2.1.339's api_error result (captured)
		res.StopReason = &stop
		if res.APIErrorKind == "conversation_ended" {
			// The model ended this conversation with EndConversation:
			// Claude Code 2.1.358 (live, captures/cc-2.1.358/flags/
			// end-conversation.txt) sends no request and exits 1.
			res.Terminal, res.Errors = "conversation_ended", nil
		}
		if res.APIErrorKind == "blocking_limit" {
			// The request was not sent: the context is at the blocking
			// limit and no compaction made room (Claude Code 2.1.358,
			// live: terminal_reason blocking_limit).
			res.Terminal, res.APIErrorKind, res.Errors = "blocking_limit", "", nil
			res.TTFTMS, res.TTFTStreamMS, res.TimeToRequestMS, res.FirstContentFrameMS = nil, nil, nil, nil
		}
		if res.APIErrorKind == "prompt_too_long" {
			// Claude Code 2.1.353 (capture cc-2.1.353/long-message):
			// terminal_reason prompt_too_long; api_error is on the
			// assistant message, not the result.
			res.Terminal, res.APIErrorKind = "prompt_too_long", ""
		}
		if ref != nil {
			res.Errors = nil
			// The model's safeguards stopped the response.
			stop, res.APIErrorKind = "refusal", ""
			if ref.Structured {
				res.Terminal = "completed"
			}
			if r.structured() {
				r.ccRefusalNoFallback(s, t, ref)
			}
		}
		if r.structured() {
			r.ccAPIErrorMessage(t, msg, res.APIError, res.APIErrorType)
		}
	} else if t != nil && t.Error != "" && len(res.Errors) == 0 {
		res.Errors = []string{t.Error}
	}
	res.WrittenAt = ccTime(time.Now())
	r.ccResultExtras(&res, s)
	if r.sdk != nil && subtype == "error_interrupted" && res.Usage.OutputTokens == 0 {
		// Interrupted before any content arrived: no timing (probe3).
		res.TTFTMS, res.TTFTStreamMS, res.TimeToRequestMS, res.FirstContentFrameMS = nil, nil, nil, nil
	}
	if res.Subtype == "error_max_turns" || res.Subtype == "error_max_budget_usd" {
		// A run stopped at a limit: no api_error_status and no timing
		// (Claude Code 2.1.358, live, parity runs oddcli/max-turns-1
		// and budget-tiny).
		res.APIError = nil
		res.TTFTMS, res.TTFTStreamMS, res.TimeToRequestMS, res.FirstContentFrameMS = nil, nil, nil, nil
	}
	if hookDeferred {
		// A call a PreToolUse hook deferred ends the run: Claude Code
		// 2.1.358 writes no timing (live, parity run oddhooks/pre-defer).
		res.TTFTMS, res.TTFTStreamMS, res.TimeToRequestMS, res.FirstContentFrameMS = nil, nil, nil, nil
	}
	if res.Terminal == "blocking_limit" {
		// A request that was not sent (Claude Code 2.1.358, live): no
		// errors list beside the message, no timing.
		res.Errors = nil
		res.TTFTMS, res.TTFTStreamMS, res.TimeToRequestMS, res.FirstContentFrameMS = nil, nil, nil, nil
	}
	if res.Terminal == "api_error" || res.Terminal == "conversation_ended" || ref != nil {
		// No content arrived: Claude Code writes no timing.
		res.TTFTMS, res.TTFTStreamMS, res.TimeToRequestMS, res.FirstContentFrameMS = nil, nil, nil, nil
	}
	// As of this turn's end: Claude Code 2.1.351 writes a result before
	// its next turn starts, so the result counts no call of that turn
	// (parity harness agent.stream-json: 300 input tokens in the first
	// result, the notification turn's 100 in the second one's
	// model_usage_since_last_result).
	after := r.usageSnapUntil(ctx, turnID)
	if after == nil {
		return res
	}
	// Cost, API time and modelUsage cover the whole print run (every
	// turn of --input-format stream-json), as Claude Code's process
	// totals; model_usage_since_last_result the part since the previous
	// result.
	runBase, lastBase := before, before
	if r.cc != nil {
		if r.cc.runBefore != nil {
			runBase = r.cc.runBefore
		}
		// The first result's model_usage_since_last_result starts at
		// the run's own start, also when the run's totals start with
		// the session's restored ones (a resumed session; captured on
		// Claude Code 2.1.351).
		if r.cc.lastAfter != nil {
			lastBase = r.cc.lastAfter
		}
		r.cc.lastAfter = after
	}
	var base client.SessionUsage
	if runBase != nil {
		base = *runBase
	}
	tot := diffTotals(after.Totals, base.Totals)
	res.DurationAPIMS = tot.APIMS
	res.SafetyStops = int(tot.SafetyStops)
	if usd, ok := tot.CostUSD(); ok && tot.Priced {
		res.TotalCostUSD = &usd
	}
	// usage and num_turns are the main loop's (this turn of this
	// session); cost and modelUsage include the child sessions.
	// A turn a Stop hook or a goal continued is several daemon turns
	// and one turn of Claude Code's, whose usage adds up the requests of
	// them all (2.1.358, live, parity runs oddhooks/stop-block: 600/60
	// for six requests, and stop-forever).
	var chain []string
	if r.cc != nil {
		chain = r.cc.chain
	}
	res.NumTurns, res.Usage = turnsUsage(after.ByTurn, r.sid, append(append([]string(nil), chain...), turnID))
	// Claude Code counts one turn and one more per tool result, whether
	// or not a request succeeded.
	if r.cc != nil {
		res.Usage = usageLess(res.Usage, r.cc.compactUsage)
		res.NumTurns = 1 + r.cc.toolResults + r.cc.goalTurns + r.cc.compactions
		if r.sdk != nil && subtype == "error_interrupted" {
			res.NumTurns++ // the SDK host's interrupt counts as a turn (probe3)
		}
	}
	facts := r.modelFacts(ctx)
	res.ModelUsage = modelUsageSince(after, runBase, facts)
	since := modelUsageSince(after, lastBase, facts)
	res.ModelUsageSinceLast = &since
	return res
}

// turnsUsage adds up the main loop's requests and usage of the given
// turns of session sid.
func turnsUsage(byTurn []client.TurnUsage, sid string, turns []string) (int64, headlessUsage) {
	var tot client.UsageTotals
	for _, bt := range byTurn {
		if bt.SessionID != sid || !slices.Contains(turns, bt.TurnID) {
			continue
		}
		tot.Input += bt.Input
		tot.Output += bt.Output
		tot.CacheRead += bt.CacheRead
		tot.CacheWrite += bt.CacheWrite
		tot.WebSearchRequests += bt.WebSearchRequests
		tot.Requests += bt.Requests
	}
	return tot.Requests, usageOf(tot)
}

// usageLess is u without what the turn's summary requests used.
func usageLess(u headlessUsage, less client.UsageTotals) headlessUsage {
	u.InputTokens = max(u.InputTokens-less.Input, 0)
	u.OutputTokens = max(u.OutputTokens-less.Output, 0)
	u.CacheReadInputTokens = max(u.CacheReadInputTokens-less.CacheRead, 0)
	u.CacheCreationInputTokens = max(u.CacheCreationInputTokens-less.CacheWrite, 0)
	return u
}

// fastModeState is Claude Code's fast_mode_state of a session and its
// fast_mode_disabled_reason, as sxh-daemon has them now (feature
// session_fast_mode_state). Print mode's fast mode needs an opt-in, so
// that is the answer when sxh-daemon has none.
func fastModeState(l interface {
	Call(ctx context.Context, method string, params, out any) error
}, sid string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var ml client.ModelList
	if l == nil || l.Call(ctx, "model.list", map[string]any{"session_id": sid}, &ml) != nil || ml.Session == nil || ml.Session.FastModeState == "" {
		return "off", "sdk_opt_in_required"
	}
	return ml.Session.FastModeState, ml.Session.FastModeDisabledReason
}

// setFastMode writes them into an init message.
func setFastMode(msg map[string]any, state, reason string) {
	msg["fast_mode_state"] = state
	if delete(msg, "fast_mode_disabled_reason"); reason != "" {
		msg["fast_mode_disabled_reason"] = reason
	}
}

// ccResultExtras fills the result keys of Claude Code 2.1.339 that do
// not come from session.usage: fast mode, the subagent stats, the
// turn's timings and the result's index in the run.
func (r headlessRun) ccResultExtras(res *ccResult, s *state.Session) {
	res.FastModeState, res.FastModeDisabledReason = fastModeState(r.link, r.sid)
	if res.ModelUsageSinceLast == nil {
		res.ModelUsageSinceLast = &map[string]ccModelUsage{}
	}
	c := r.cc
	if c == nil {
		return
	}
	res.SubagentStats = c.stats.snapshot()
	if r.partial {
		begun := append([]string{}, c.begun...)
		res.BegunMessageIDs = &begun
	}
	res.Origin = c.origin
	res.ResultIndex = c.results
	c.results++
	ms := func(t time.Time) *int64 {
		if t.IsZero() || c.turnStart.IsZero() {
			return nil
		}
		v := max(t.Sub(c.turnStart).Milliseconds(), 0)
		return &v
	}
	res.TimeToRequestMS = ms(c.firstRequest)
	res.TTFTMS, res.TTFTStreamMS, res.FirstContentFrameMS = ms(c.firstContent), ms(c.firstContent), ms(c.firstContent)
	// Not for the turn of a notification either (2.1.358, live, parity
	// run oddagent/sdk: its result has none of the three).
	if r.sdk != nil && c.startNamed && !r.sdk.scheduledFire() && !r.idle && !c.lastInterrupted && c.firstUsage != nil && !c.firstRequest.IsZero() {
		// Not on a scheduled fire's result (Claude Code 2.1.351,
		// parity scenario sdk/cron), nor on an interrupted turn's
		// (sdk/foldint, sdk/requeue: a turn stopped after its first
		// response has none of the three), nor on that of a message
		// without a uuid, also when one with a uuid joined it mid-turn
		// (2.1.358, live 2026-12-30).
		in, read, sent := c.firstUsage[0], c.firstUsage[1], c.firstRequest.UnixMilli()
		res.FirstRequestInputTokens, res.FirstRequestCacheReadTokens, res.RequestSentWallMS = &in, &read, &sent
	}
}

// modelFact is what model.list says of a provider's model.
type modelFact struct {
	window, maxOutput int
	providerType      string
}

// modelFacts maps provider/model (and the provider name alone, for its
// type) to what model.list knows.
func (r headlessRun) modelFacts(ctx context.Context) map[string]modelFact {
	out := map[string]modelFact{}
	var l client.ModelList
	if r.link.Call(ctx, "model.list", map[string]any{"session_id": r.sid}, &l) != nil {
		return out
	}
	types := map[string]string{}
	for _, p := range l.Providers {
		types[p.Name] = p.Type
		out[p.Name] = modelFact{providerType: p.Type}
	}
	for _, m := range l.Models {
		out[m.Provider+"/"+m.Model] = modelFact{window: m.ContextWindow, maxOutput: m.MaxOutput, providerType: types[m.Provider]}
	}
	if s := l.Session; s != nil {
		f := out[s.Provider+"/"+s.Model]
		if s.ContextWindow > 0 {
			f.window = s.ContextWindow
		}
		if s.MaxOutput > 0 {
			f.maxOutput = s.MaxOutput
		}
		f.providerType = types[s.Provider]
		out[s.Provider+"/"+s.Model] = f
	}
	// A model sxh has no figures for: the window the daemon assumes
	// for the session (session.context; Claude Code's 1m default).
	var c struct {
		ContextWindow int `json:"context_window"`
	}
	if r.link.Call(ctx, "session.context", map[string]any{"session_id": r.sid}, &c) == nil {
		out[""] = modelFact{window: c.ContextWindow}
	}
	return out
}

// modelUsageSince is modelUsage: per model, the usage after less the
// usage at base.
func modelUsageSince(after, base *client.SessionUsage, facts map[string]modelFact) map[string]ccModelUsage {
	out := map[string]ccModelUsage{}
	if after == nil {
		return out
	}
	for _, m := range after.ByModel {
		var prev client.UsageTotals
		if base != nil {
			for _, b := range base.ByModel {
				if b.Provider == m.Provider && b.Model == m.Model {
					prev = b.UsageTotals
				}
			}
		}
		d := diffTotals(m.UsageTotals, prev)
		if d.Requests == 0 && d.Input == 0 && d.Output == 0 && d.WebSearchRequests == 0 {
			continue
		}
		f := facts[m.Provider+"/"+m.Model]
		if f.providerType == "" {
			f.providerType = facts[m.Provider].providerType
		}
		if f.window == 0 {
			f.window = facts[""].window
		}
		provider := m.Provider
		if f.providerType == "anthropic" {
			provider = "firstParty" // Claude Code's name of the Anthropic API
		}
		// Claude Code's maxOutputTokens is the model's default output
		// limit (CLAUDE_CODE_MAX_OUTPUT_TOKENS not applied), which the
		// daemon states per row (usage_default_max_tokens); an older
		// daemon: the limit model.list knows.
		if m.DefaultMaxTokens > 0 {
			f.maxOutput = m.DefaultMaxTokens
		}
		mu := ccModelUsage{InputTokens: d.Input, OutputTokens: d.Output, CacheReadInputTokens: d.CacheRead,
			CacheCreationInputTokens: d.CacheWrite, CacheCreation5m: d.CacheWrite, ContextWindow: f.window,
			MaxOutputTokens: f.maxOutput, CanonicalModel: canonicalUsageModel(m.Model), Provider: provider,
			WebSearchRequests: d.WebSearchRequests}
		// Claude Code's costBasis: "list" for list prices, "unknown"
		// for a model without a price.
		switch usd, ok := d.CostUSD(); {
		case ok && d.Priced:
			mu.CostUSD, mu.CostBasis = &usd, "list"
		case ok:
			mu.CostUSD, mu.CostBasis = &usd, "partly_priced"
		default:
			mu.CostBasis = "unknown"
		}
		out[m.Model] = mu
	}
	return out
}

func usageOf(t client.UsageTotals) headlessUsage {
	u := headlessUsage{InputTokens: t.Input, OutputTokens: t.Output, CacheReadInputTokens: t.CacheRead, CacheCreationInputTokens: t.CacheWrite,
		ServiceTier: "standard", Iterations: []any{}, Speed: "standard"}
	u.CacheCreation.Ephemeral5m = t.CacheWrite
	u.ServerToolUse.WebSearchRequests = t.WebSearchRequests // 15:7
	return u
}

// diffTotals is a − b. Cost: a run is priced when every request it made
// was (no new unpriced requests).
func diffTotals(a, b client.UsageTotals) client.UsageTotals {
	d := client.UsageTotals{
		Input: a.Input - b.Input, Output: a.Output - b.Output, CacheRead: a.CacheRead - b.CacheRead,
		CacheWrite: a.CacheWrite - b.CacheWrite, APIMS: a.APIMS - b.APIMS, Requests: a.Requests - b.Requests,
		UnpricedRequests: a.UnpricedRequests - b.UnpricedRequests, WebSearchRequests: a.WebSearchRequests - b.WebSearchRequests, SafetyStops: a.SafetyStops - b.SafetyStops,
	}
	if a.CostMicroUSD != nil {
		c := *a.CostMicroUSD
		if b.CostMicroUSD != nil {
			c -= *b.CostMicroUSD
		}
		d.CostMicroUSD = &c
	}
	d.Priced = d.CostMicroUSD != nil && d.UnpricedRequests == 0
	return d
}

// replyText is the turn's final answer, as Claude Code's result and
// text output hold it: the assistant text after the turn's last tool
// call or result (the texts written before a tool call are left out).
func replyText(s *state.Session, turnID string) string {
	var parts []string
	for _, it := range s.Items() {
		if it.TurnID != turnID {
			continue
		}
		switch it.Type {
		case state.ItemToolCall, state.ItemToolResult:
			parts = nil
		case "context":
			if startsOver(it) {
				parts = nil
			}
		case state.ItemAssistant:
			// Claude Code keeps the text as the model wrote it
			// (a trailing space included).
			if t := it.Text(); strings.TrimSpace(t) != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// printModeErrorText is a turn's API error text as Claude Code's print
// mode words it: a model that cannot be used is changed with the
// --model flag there, not with /model ("There's an issue with the
// selected model (claude-opus-5). It may not exist or you may not have
// access to it. Run --model to pick a different model.", 2.1.353 -p,
// probe of 2026-12-20).
func printModeErrorText(text string) string {
	const session, flag = "Run /model to pick a different model.", "Run --model to pick a different model."
	if strings.HasPrefix(text, "There's an issue with the selected model (") && strings.HasSuffix(text, session) {
		return strings.TrimSuffix(text, session) + flag
	}
	// 2.1.354 -p, captures cc-2.1.354/print/api-errors.txt.
	if rest, ok := strings.CutPrefix(text, "Fix external API key · API Error: 40"); ok {
		return "Failed to authenticate. API Error: 40" + rest
	}
	if head, ok := strings.CutSuffix(text, "Run /compact, or double press esc to go back and remove attachments."); ok {
		return head + "Remove older images or compact the conversation."
	}
	return text
}

// structuredOutput is the input of the last StructuredOutput call of the
// turn whose result is not an error (nil when there is none).
func structuredOutput(s *state.Session, turnID string) json.RawMessage {
	calls := map[string]json.RawMessage{}
	var out json.RawMessage
	for _, it := range s.Items() {
		if it.TurnID != turnID {
			continue
		}
		switch it.Type {
		case state.ItemToolCall:
			if id, name, args := it.ToolCall(); name == "StructuredOutput" {
				calls[id] = args
			}
		case state.ItemToolResult:
			if id, _, isErr := it.ToolResult(); !isErr && calls[id] != nil {
				out = calls[id]
			}
		}
	}
	return out
}

// ccAPIErrorMessage writes Claude Code 2.1.339's synthetic assistant
// message for a provider failure (captured): the error text, the error
// category, the HTTP status and the API's error type.
func (r headlessRun) ccAPIErrorMessage(t *state.Turn, text string, status json.RawMessage, errType string) {
	r.emit(r.apiErrorMessage(t, text, status, errType))
}

// ccChildAPIError writes that message for a background subagent.
func (r headlessRun) ccChildAPIError(t *state.Turn, a *state.Subagent, parent string) {
	var status json.RawMessage
	if st, err := strconv.Atoi(t.Metadata["error_status"]); err == nil && st > 0 {
		status = json.RawMessage(strconv.Itoa(st))
	}
	m := r.apiErrorMessage(t, a.Failure.Message, status, t.Metadata["error_type"])
	m["parent_tool_use_id"], m["agent_id"] = parent, a.ChildID
	delete(m, "refused_message_id")
	delete(m, "api_error_status")
	if a.Type != "" {
		m["subagent_type"] = a.Type
	}
	if a.Description != "" {
		m["task_description"] = a.Description
	}
	r.emit(m)
}

func (r headlessRun) apiErrorMessage(t *state.Turn, text string, status json.RawMessage, errType string) map[string]any {
	st, _ := strconv.Atoi(string(status))
	msg := r.syntheticMessage(t.ID, text, "stop_sequence", "")
	msg["error"] = ccAPIErrorCategory(t.Metadata["error_api"], st, text)
	if class := t.Metadata["error_class"]; class != "" {
		msg["error"] = class // Claude Code's own class of the error
	}
	if kind := t.Metadata["error_api"]; kind == "request_forbidden" || kind == "request_too_large" || kind == "conversation_ended" {
		msg["api_error"] = kind
	}
	if p := serverMessage(st, text); p != nil {
		msg["api_error_params"] = p
	}
	// Claude Code 2.1.351 (parity harness errors/auth, errors/credit):
	// the failed response's request id.
	if id := t.Metadata["error_request_id"]; id != "" {
		msg["request_id"] = id
	}
	if st > 0 {
		msg["api_error_status"] = st
	}
	if errType != "" {
		msg["api_error_type"] = errType
	}
	if ref := refusalOf(t); ref != nil {
		ccRefusalMessage(msg, ref, text)
	}
	if t.Metadata["error_api"] == "blocking_limit" {
		// Claude Code 2.1.358 (live): a request not sent at the blocking
		// limit is api_error prompt_too_long; after a failed automatic
		// compaction it says which failure instead.
		if _, failure, ok := strings.Cut(text, " · automatic compaction failed: "); ok {
			msg["api_error_params"] = map[string]any{"context_full": "compaction_failed", "compaction_error": failure}
		} else {
			msg["api_error"] = "prompt_too_long"
		}
	}
	if _, failure, ok := strings.Cut(text, " · automatic compaction failed: "); ok && t.Metadata["error_api"] == "prompt_too_long" {
		// So does one the provider refused and whose compaction failed
		// (Claude Code 2.1.358, live, probe rf2 of 2026-12-30).
		msg["api_error_params"] = map[string]any{"context_full": "compaction_failed", "compaction_error": failure}
	} else if t.Metadata["error_api"] == "prompt_too_long" {
		// Claude Code 2.1.353 (capture cc-2.1.353/long-message): a
		// single exchange that cannot be compacted says so in
		// api_error_params; any other too long request in api_error.
		if strings.Contains(text, "single-exchange conversation") || strings.Contains(text, "single exchange") {
			msg["api_error_params"] = map[string]any{"context_full": "single_exchange"}
		} else {
			msg["api_error"] = "prompt_too_long"
		}
	}
	return msg
}

var serverSideHint = regexp.MustCompile(`\. This is a server-side issue, [\s\S]*$`)

// serverMessage is Claude Code 2.1.354's api_error_params of an API
// error whose text quotes the server (nil for one that does not;
// captures cc-2.1.354/print/api-errors.txt).
func serverMessage(status int, text string) map[string]any {
	if status == 0 {
		return nil
	}
	p := map[string]any{}
	own, rest, ok := strings.Cut(text, "API Error: ")
	if own = strings.TrimSpace(own); own != "" {
		p["own_words"] = own
	}
	said := strings.TrimPrefix(rest, strconv.Itoa(status)+" ")
	if s, rejected := strings.CutPrefix(rest, "Request rejected ("+strconv.Itoa(status)+") · "); rejected {
		said = s
	}
	if said = serverSideHint.ReplaceAllString(said, ""); !ok || said == rest || said == "" {
		return nil
	}
	p["server_message"] = said
	return p
}

// ccAPIErrorCategory is Claude Code's error of an API error message of a
// daemon that does not name it (error_class).
func ccAPIErrorCategory(kind string, status int, text string) string {
	switch {
	case strings.Contains(strings.ToLower(text), "credit balance"):
		return "billing_error"
	case status == 401 || status == 403 || kind == "auth":
		return "authentication_failed"
	case status == 429 || kind == "rate_limit":
		return "rate_limit"
	case status >= 500 || kind == "server" || kind == "overloaded":
		return "server_error"
	}
	return "unknown"
}

// canonicalUsageModel is Claude Code's canonicalModel of a modelUsage
// row: the model without the 1M tag ("claude-opus-4-6[1m]" is keyed as
// written, canonical "claude-opus-4-6") and, for a model id Claude Code
// knows, without its date ("claude-3-5-haiku-20241022" is keyed as
// written, canonical "claude-3-5-haiku": 2.1.358, live, parity run
// oddcli2/model-retired). An id it does not know stays as written.
func canonicalUsageModel(model string) string {
	if n := len(model) - len("[1m]"); n > 0 && strings.EqualFold(model[n:], "[1m]") {
		model = model[:n]
	}
	if claudemodel.Recognized(model) && !claudemodel.IsAlias(model) {
		return claudemodel.WithoutDate(model)
	}
	return model
}
