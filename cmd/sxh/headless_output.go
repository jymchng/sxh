package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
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

// headlessResult is Claude Code's result object (`type: "result"`) with
// its key names (owner decision 2026-12-03): snake_case at the top and
// in usage, camelCase inside modelUsage. A success carries result; an
// error carries errors. Cost, API time and modelUsage cover this run
// only (the session.usage difference across the run, children
// included); usage and num_turns are the main loop's turn.
//
// sxh differences: total_cost_usd and costUSD are left out when the run
// used an unpriced model (ARCH-04: no invented cost); the subtypes
// error_interrupted and error_approval_needed, and the keys turn_id,
// pending_approvals, costBasis and requests, are sxh's own.
type headlessResult struct {
	Type              string                     `json:"type"`
	Subtype           string                     `json:"subtype"`
	IsError           bool                       `json:"is_error"`
	DurationMS        int64                      `json:"duration_ms"`
	DurationAPIMS     int64                      `json:"duration_api_ms"`
	NumTurns          int64                      `json:"num_turns"`
	Result            *string                    `json:"result,omitempty"`
	StopReason        *string                    `json:"stop_reason"`
	SessionID         string                     `json:"session_id"`
	UUID              string                     `json:"uuid"`
	TotalCostUSD      *float64                   `json:"total_cost_usd,omitempty"`
	Usage             headlessUsage              `json:"usage"`
	ModelUsage        map[string]headlessModelUs `json:"modelUsage"`
	PermissionDenials []headlessDenial           `json:"permission_denials"`
	Errors            []string                   `json:"errors,omitempty"`
	TurnID            string                     `json:"turn_id,omitempty"`
	// PendingApprovals: calls this run left waiting for a human (sxh
	// leaves them pending for another client instead of denying them).
	PendingApprovals []headlessApproval `json:"pending_approvals,omitempty"`
}

// headlessUsage is the API usage block (snake_case, as in CC).
type headlessUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

// headlessModelUs is one modelUsage entry (camelCase, as in CC).
type headlessModelUs struct {
	InputTokens              int64    `json:"inputTokens"`
	OutputTokens             int64    `json:"outputTokens"`
	CacheReadInputTokens     int64    `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64    `json:"cacheCreationInputTokens"`
	WebSearchRequests        int64    `json:"webSearchRequests"`
	CostUSD                  *float64 `json:"costUSD,omitempty"`
	ContextWindow            int      `json:"contextWindow"`
	MaxOutputTokens          int      `json:"maxOutputTokens"`
	CostBasis                string   `json:"costBasis"` // priced | partly_priced | unpriced
	Requests                 int64    `json:"requests"`
}

// headlessDenial is one permission_denials entry: a call denied during
// the run.
type headlessDenial struct {
	ToolName  string          `json:"tool_name"`
	ToolUseID string          `json:"tool_use_id"`
	ToolInput json.RawMessage `json:"tool_input"`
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

// streamEvents writes one line per event.
func (r headlessRun) streamEvents(evs []state.Event) {
	for _, e := range evs {
		r.writeLine(map[string]any{"type": "event", "event": e.Envelope})
	}
}

// result builds the result object at the end of the run.
func (r headlessRun) result(ctx context.Context, s *state.Session, turnID, subtype string, start time.Time, before *client.SessionUsage) headlessResult {
	res := headlessResult{
		Type: "result", Subtype: subtype, IsError: subtype != "success",
		SessionID: r.sid, UUID: resultUUID(), TurnID: turnID,
		DurationMS: time.Since(start).Milliseconds(), ModelUsage: map[string]headlessModelUs{},
		PermissionDenials: deniedCalls(s, turnID),
	}
	if subtype == "success" {
		text := replyText(s, turnID)
		res.Result = &text
	} else if t := s.Turn(turnID); t != nil && t.Error != "" {
		res.Errors = []string{t.Error}
	}
	if res.Errors == nil && res.IsError {
		res.Errors = []string{}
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
	// session); cost and modelUsage include the child sessions.
	for _, bt := range after.ByTurn {
		if bt.TurnID == turnID && bt.SessionID == r.sid {
			res.NumTurns = bt.Requests
			res.Usage = usageOf(bt.UsageTotals)
		}
	}
	windows, outputs := r.contextWindows(ctx)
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
		key := m.Provider + "/" + m.Model
		mu := headlessModelUs{InputTokens: d.Input, OutputTokens: d.Output, CacheReadInputTokens: d.CacheRead,
			CacheCreationInputTokens: d.CacheWrite, Requests: d.Requests, ContextWindow: windows[key], MaxOutputTokens: outputs[key]}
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

// contextWindows maps provider/model to its context window and its
// output limit.
func (r headlessRun) contextWindows(ctx context.Context) (windows, outputs map[string]int) {
	windows, outputs = map[string]int{}, map[string]int{}
	var l client.ModelList
	if r.link.Call(ctx, "model.list", map[string]any{"session_id": r.sid}, &l) != nil {
		return
	}
	for _, m := range l.Models {
		if m.ContextWindow > 0 {
			windows[m.Provider+"/"+m.Model] = m.ContextWindow
		}
		if m.MaxOutput > 0 {
			outputs[m.Provider+"/"+m.Model] = m.MaxOutput
		}
	}
	if s := l.Session; s != nil {
		if s.ContextWindow > 0 {
			windows[s.Provider+"/"+s.Model] = s.ContextWindow
		}
		if s.MaxOutput > 0 {
			outputs[s.Provider+"/"+s.Model] = s.MaxOutput
		}
	}
	return
}

// deniedCalls lists the calls of the turn whose approval was denied.
func deniedCalls(s *state.Session, turnID string) []headlessDenial {
	out := []headlessDenial{}
	for _, it := range s.Items() {
		if it.TurnID != turnID || it.Type != state.ItemToolCall {
			continue
		}
		callID, name, args := it.ToolCall()
		ts := s.Tool(callID)
		if ts == nil || ts.ApprovalID == "" {
			continue
		}
		if a := s.Approval(ts.ApprovalID); a != nil && a.State == state.ApprovalDenied {
			in := json.RawMessage(args)
			if len(in) == 0 {
				in = json.RawMessage("{}")
			}
			out = append(out, headlessDenial{ToolName: name, ToolUseID: callID, ToolInput: in})
		}
	}
	return out
}

// resultUUID is a random RFC 4122 version 4 id for the result line.
func resultUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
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
