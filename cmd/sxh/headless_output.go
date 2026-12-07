package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

// Headless output formats (HEAD-01): text prints the answer only; json
// prints one result object at the end; stream-json prints one JSON
// object per line: an init line, every session event as it arrives,
// then the same result object.

const (
	formatText       = "text"
	formatJSON       = "json"
	formatStreamJSON = "stream-json"
)

func validOutputFormat(f string) bool {
	return f == formatText || f == formatJSON || f == formatStreamJSON
}

// headlessResult is Claude Code's result object (`type: "result"`), with
// sxh's snake_case model_usage. Cost, API time and model_usage cover
// this run only (the session.usage difference across the run, children
// included); usage and num_turns are the main loop's turn.
type headlessResult struct {
	Type          string                     `json:"type"`
	Subtype       string                     `json:"subtype"`
	IsError       bool                       `json:"is_error"`
	Result        string                     `json:"result"`
	SessionID     string                     `json:"session_id"`
	TurnID        string                     `json:"turn_id,omitempty"`
	NumTurns      int64                      `json:"num_turns"`
	DurationMS    int64                      `json:"duration_ms"`
	DurationAPIMS int64                      `json:"duration_api_ms"`
	TotalCostUSD  *float64                   `json:"total_cost_usd,omitempty"`
	Usage         headlessUsage              `json:"usage"`
	ModelUsage    map[string]headlessModelUs `json:"model_usage"`
	Error         string                     `json:"error,omitempty"`
	// StructuredOutput is the input of the turn's successful
	// StructuredOutput call (--json-schema).
	StructuredOutput json.RawMessage `json:"structured_output,omitempty"`
	// PendingApprovals: calls this run left waiting for a human (sxh
	// leaves them pending for another client instead of denying them).
	PendingApprovals []headlessApproval `json:"pending_approvals,omitempty"`
}

type headlessUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

type headlessModelUs struct {
	headlessUsage
	CostUSD       *float64 `json:"cost_usd,omitempty"`
	CostBasis     string   `json:"cost_basis"` // priced | partly_priced | unpriced
	ContextWindow int      `json:"context_window,omitempty"`
	Requests      int64    `json:"requests"`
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

// streamInit is the first stream-json line.
func (r headlessRun) streamInit(turnID string) {
	r.writeLine(map[string]any{"type": "system", "subtype": "init", "session_id": r.sid, "turn_id": turnID})
}

// streamEvents writes one line per event. Partial message chunks
// (message.delta) need --include-partial-messages and hook events
// (hook.*) --include-hook-events, as in Claude Code.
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

// result builds the result object at the end of the run.
func (r headlessRun) result(ctx context.Context, s *state.Session, turnID, subtype string, start time.Time, before *client.SessionUsage) headlessResult {
	res := headlessResult{
		Type: "result", Subtype: subtype, IsError: subtype != "success",
		Result: replyText(s, turnID), SessionID: r.sid, TurnID: turnID,
		DurationMS: time.Since(start).Milliseconds(), ModelUsage: map[string]headlessModelUs{},
	}
	if t := s.Turn(turnID); t != nil && t.Error != "" {
		res.Error = t.Error
	}
	res.StructuredOutput = structuredOutput(s, turnID)
	if r.schema && subtype == "success" && res.StructuredOutput == nil {
		// The model never gave a valid structured output (Claude Code
		// stops after the retries with this subtype).
		res.Subtype, res.IsError = "error_max_structured_output_retries", true
	}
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
	// session); cost and model_usage include the child sessions.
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
		mu := headlessModelUs{headlessUsage: usageOf(d), Requests: d.Requests, ContextWindow: windows[m.Provider+"/"+m.Model]}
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

// replyText is the turn's assistant messages joined by blank lines.
func replyText(s *state.Session, turnID string) string {
	var parts []string
	for _, it := range s.Items() {
		if it.TurnID == turnID && it.Type == state.ItemAssistant {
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
