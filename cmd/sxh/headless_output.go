package main

import (
	"context"
	"encoding/json"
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

type headlessUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

type headlessApproval struct {
	ApprovalID string `json:"approval_id"`
	Tool       string `json:"tool"`
	Subject    string `json:"subject,omitempty"`
}

// usageSnap reads session.usage with children; nil when unavailable.
func (r headlessRun) usageSnap(ctx context.Context) *client.SessionUsage {
	var u client.SessionUsage
	if err := r.link.Call(ctx, "session.usage", map[string]any{"session_id": r.sid, "include_children": true}, &u); err != nil {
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
		Denials: []ccDenial{}, UUID: ccUUID(r.sid, turnID, "result"),
	}
	if r.cc != nil {
		if len(r.cc.denials) > 0 {
			res.Denials = r.cc.denials
		}
		if r.cc.stopReason != "" {
			stop := r.cc.stopReason
			res.StopReason = &stop
		}
	}
	res.StructuredOutput = structuredOutput(s, turnID)
	if r.schema && subtype == "success" && res.StructuredOutput == nil {
		// The model never gave a valid structured output (Claude Code
		// stops after the retries with this subtype).
		res.Subtype = "error_max_structured_output_retries"
	}
	res.IsError = res.Subtype != "success"
	res.Terminal = terminalReasons[res.Subtype]
	if res.Subtype == "error_interrupted" {
		// Claude Code 2.1.339's interrupted print run (captured with
		// SIGINT): error_during_execution, aborted_streaming, and its
		// diagnostic of the last message, the interruption.
		res.Subtype = "error_during_execution"
		res.Errors = []string{"[ede_diagnostic] result_type=user last_content_type=n/a stop_reason=null"}
	}
	if !res.IsError {
		text := replyText(s, turnID)
		if res.StructuredOutput != nil {
			text = string(res.StructuredOutput) // Claude Code: the structured output as text
		}
		res.Result = &text
	} else if t := s.Turn(turnID); t != nil && res.Subtype == "error_during_execution" && t.ErrorMessage != "" {
		// A provider failure: Claude Code 2.1.339 ends the run with
		// subtype success, is_error true, terminal_reason api_error, the
		// API error text as the result and the HTTP status.
		res.Subtype, res.Terminal = "success", "api_error"
		msg := t.ErrorMessage
		res.Result = &msg
		res.APIErrorKind = t.Metadata["error_api"]
		res.APIErrorType = t.Metadata["error_type"]
		if st, err := strconv.Atoi(t.Metadata["error_status"]); err == nil && st > 0 {
			res.APIError = &st
		}
	} else if t != nil && t.Error != "" {
		res.Errors = []string{t.Error}
	}
	res.WrittenAt = ccTime(time.Now())
	after := r.usageSnap(ctx)
	if after == nil {
		return res
	}
	var base client.SessionUsage
	if before != nil {
		base = *before
	}
	tot := diffTotals(after.Totals, base.Totals)
	res.DurationAPIMS = tot.APIMS
	if usd, ok := tot.CostUSD(); ok && tot.Priced {
		res.TotalCostUSD = &usd
	}
	// usage and num_turns are the main loop's (this turn of this
	// session); cost and modelUsage include the child sessions.
	for _, bt := range after.ByTurn {
		if bt.TurnID == turnID && bt.SessionID == r.sid {
			res.NumTurns = bt.Requests
			res.Usage = usageOf(bt.UsageTotals)
		}
	}
	windows := r.contextWindows(ctx)
	for _, m := range after.ByModel {
		var prev client.UsageTotals
		for _, b := range base.ByModel {
			if b.Provider == m.Provider && b.Model == m.Model {
				prev = b.UsageTotals
			}
		}
		d := diffTotals(m.UsageTotals, prev)
		if d.Requests == 0 && d.Input == 0 && d.Output == 0 {
			continue
		}
		mu := ccModelUsage{InputTokens: d.Input, OutputTokens: d.Output, CacheReadInputTokens: d.CacheRead,
			CacheCreationInputTokens: d.CacheWrite, ContextWindow: windows[m.Provider+"/"+m.Model], Provider: m.Provider}
		switch usd, ok := d.CostUSD(); {
		case ok && d.Priced:
			mu.CostUSD, mu.CostBasis = &usd, "priced"
		case ok:
			mu.CostUSD, mu.CostBasis = &usd, "partly_priced"
		default:
			mu.CostBasis = "unpriced"
		}
		res.ModelUsage[m.Model] = mu
	}
	return res
}

// contextWindows maps provider/model to its context window.
func (r headlessRun) contextWindows(ctx context.Context) map[string]int {
	out := map[string]int{}
	var l client.ModelList
	if r.link.Call(ctx, "model.list", map[string]any{"session_id": r.sid}, &l) != nil {
		return out
	}
	for _, m := range l.Models {
		if m.ContextWindow > 0 {
			out[m.Provider+"/"+m.Model] = m.ContextWindow
		}
	}
	if s := l.Session; s != nil && s.ContextWindow > 0 {
		out[s.Provider+"/"+s.Model] = s.ContextWindow
	}
	return out
}

func usageOf(t client.UsageTotals) headlessUsage {
	return headlessUsage{InputTokens: t.Input, OutputTokens: t.Output, CacheReadInputTokens: t.CacheRead, CacheCreationInputTokens: t.CacheWrite}
}

// diffTotals is a − b. Cost: a run is priced when every request it made
// was (no new unpriced requests).
func diffTotals(a, b client.UsageTotals) client.UsageTotals {
	d := client.UsageTotals{
		Input: a.Input - b.Input, Output: a.Output - b.Output, CacheRead: a.CacheRead - b.CacheRead,
		CacheWrite: a.CacheWrite - b.CacheWrite, APIMS: a.APIMS - b.APIMS, Requests: a.Requests - b.Requests,
		UnpricedRequests: a.UnpricedRequests - b.UnpricedRequests,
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
		case state.ItemAssistant:
			if t := strings.TrimSpace(it.Text()); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, "\n\n")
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
