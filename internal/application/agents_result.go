package application

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// The text in which a session reads what a subagent it started came to:
// Claude Code 2.1.354's hand-back frame, notes and trailer
// (internal/handback; captures cc-2.1.354/subagent-results).

// oneShotAgents end with their report: Claude Code gives their results
// no trailer (no agentId to send a message to, no usage).
var oneShotAgents = map[string]bool{agents.Explore: true, agents.Plan: true}

// agentContinueHint ends the error of a subagent that had begun its work
// and can go on with it.
func agentContinueHint(id string) string {
	return "\n\nThis agent can go on from where it stopped: use SendMessage with to: '" + id + "', summary: '<5-10 word recap>'."
}

// requestTokens is the size of a subagent's last request with its
// answer: Claude Code's subagent_tokens and total_tokens (the sum over
// the run is its usage).
func (m *AgentsModule) requestTokens(ctx context.Context, childID string) (ResponseUsage, int64) {
	u, ok := m.s.LastResponseUsage(context.WithoutCancel(ctx), childID)
	if !ok {
		return ResponseUsage{}, 0
	}
	return u, u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheCreationTokens
}

// scannedReport scans a subagent's text (agents.ScanReport): the text,
// and the note for its reader when a reportable pattern matched.
func scannedReport(text string) (report string, notes []string) {
	out, _, reportable := agents.ScanReport(text)
	if len(reportable) > 0 {
		notes = []string{agents.ReportMarker(reportable) + "\n"}
	}
	return out, notes
}

// resultTrailer is the trailer of childID's result.
func (m *AgentsModule) resultTrailer(ctx context.Context, childID, turnID string) string {
	sess, err := m.s.SessionGet(ctx, childID)
	if err == nil && oneShotAgents[sess.Metadata["subagent_type"]] {
		return ""
	}
	path, branch := m.isolationOf(ctx, childID)
	u, known, _ := m.runs.UsageByTurnTx(context.WithoutCancel(ctx), m.s.db.SQL(), childID, turnID)
	_, tokens := m.requestTokens(ctx, childID)
	use := handback.Usage{Tokens: tokens, ToolUses: u.ToolCalls}
	if run, err := m.runs.GetRunTx(context.WithoutCancel(ctx), m.s.db.SQL(), childID); err == nil {
		end := time.Now().UTC()
		if tr, err := m.s.repos.Turns.GetTx(context.WithoutCancel(ctx), m.s.db.SQL(), turnID); err == nil && tr.CompletedAt != nil {
			end = *tr.CompletedAt
		}
		use.DurationMs = end.Sub(run.StartedAt).Milliseconds()
	}
	return handback.Trailer(childID, path, branch, use, known)
}

// foregroundResult renders the Agent tool result of a finished child
// turn.
func (m *AgentsModule) foregroundResult(ctx context.Context, childID string, tr *turn.Turn, data map[string]any) tools.Result {
	return m.childResult(ctx, childID, tr, data, false)
}

// childResult is foregroundResult; resumed: the result of a SendMessage
// that waited for the agent it resumed, which has no trailer.
func (m *AgentsModule) childResult(ctx context.Context, childID string, tr *turn.Turn, data map[string]any, resumed bool) tools.Result {
	ctx = context.WithoutCancel(ctx)
	status := runStatusOf(tr.Status)
	data["status"] = status
	u, known, _ := m.runs.UsageByTurnTx(ctx, m.s.db.SQL(), childID, tr.ID)
	if known {
		data["usage"] = usageMap(u)
	}
	m.resultTotals(ctx, childID, tr, u, known, data) // 06:146
	webFetch := m.webFetchPages(ctx, childID, tr.ID)
	if webFetch != nil {
		data["web_fetch"] = webFetch
	}
	used := m.toolsUsed(ctx, tr.ID)
	res := handback.Result{}
	if !resumed {
		res.Trailer = m.resultTrailer(ctx, childID, tr.ID)
	}
	bound := func(text string) string {
		text, cut := agents.TruncateResult(text, agents.MaxResultBytes, childID)
		data["truncated"] = cut
		return text
	}
	if status != agents.StatusCompleted {
		data["truncated"] = false
		apiErr, partial := agentAPIError(tr)
		if apiErr == "" {
			msg := tr.Error
			if msg == "" {
				msg = status
			}
			out := "The subagent did not complete (" + status + "): " + msg
			if res.Trailer != "" {
				out += "\n" + res.Trailer
			}
			return tools.Result{Output: out, IsError: true, Data: data}
		}
		// Claude Code: the error itself, or, when the agent had written
		// something before a rate limit, an overload or a server error,
		// that text under the cut-off note.
		if text := m.partialText(ctx, tr.ID); partial && text != "" {
			report, notes := scannedReport(text)
			data["partial"] = true
			res.Notes = append([]string{apiErr + "\n\n" + AgentPartialNote}, notes...)
			res.Tools, res.Report, res.Framed = used, bound(report), true
			data["report"] = res.Report
			return tools.Result{Output: res.Text(), Data: data}
		}
		switch {
		case turnRefusal(tr) != nil:
			apiErr += "\n\n" + AgentRefusedNote
		case len(used) > 0:
			apiErr += agentContinueHint(childID)
		}
		return tools.Result{Output: apiErr, IsError: true, Data: data}
	}
	if note := m.modelSwitchNote(ctx, childID, tr.ID); note != "" {
		res.Notes = append(res.Notes, strings.TrimSuffix(note, "\n"))
	}
	written := strings.TrimSpace(tr.Result) != ""
	// Claude Code scans a subagent's report before its reader gets it.
	report, marks := scannedReport(m.rewriteReport(childID, tr.Result, true))
	report = m.s.modsForegroundReport(ctx, childID, report) // mods: agent.report
	framed := true
	if hb, note, ok := m.handbackReport(ctx, childID); ok {
		report, marks, written = hb, nil, hb != ""
		if note != "" {
			marks = []string{note + "\n"}
		}
		framed = written
	}
	if n := m.turnLimitOf(ctx, tr.ID); n > 0 {
		// The agent stopped at its maxTurns: Claude Code's note comes
		// first and the text under it is partial (D346-19).
		note := agent.TurnLimitNote(n, written)
		data["turn_limit"] = map[string]any{"turns": n, "note": note}
		res.Notes = append(res.Notes, note+"\n")
		framed = framed && written
	}
	res.Notes = append(res.Notes, marks...)
	if written || !framed {
		res.Tools = used // not named beside an empty report
	}
	data["truncated"] = false
	if framed {
		res.Framed, res.Report = true, bound(report)
		data["report"] = strings.TrimSpace(res.Report)
		if resumed && data["report"] == "" {
			res.Report = handback.NoOutputResumed
		}
	}
	if webFetch != nil {
		webFetch["bytes"] = len(strings.TrimSpace(report))
	}
	return tools.Result{Output: res.Text(), Data: data}
}

// toolsUsed names the tools a turn called, sorted: Claude Code's
// tools-used note leaves out a name that is no tool.
func (m *AgentsModule) toolsUsed(ctx context.Context, turnID string) []string {
	rows, err := m.s.db.SQL().QueryContext(ctx,
		`SELECT content FROM conversation_items WHERE turn_id = ? AND type IN (?, ?) ORDER BY seq`,
		turnID, string(conversation.ToolCall), string(conversation.ToolResult))
	if err != nil {
		return nil
	}
	defer rows.Close()
	names := map[string]string{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			break
		}
		var c struct {
			CallID string `json:"call_id"`
			Name   string `json:"name"`
			Output any    `json:"output"`
		}
		if json.Unmarshal([]byte(raw), &c) != nil {
			continue
		}
		if out, ok := c.Output.(string); ok {
			if strings.Contains(out[:min(len(out), 80)], "No such tool available") {
				delete(names, c.CallID)
			}
		} else if c.Name != "" && c.Name != "SubagentHandback" {
			names[c.CallID] = c.Name
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// toolsNotice is the reminder ahead of a background subagent's notice
// that names the tools it used ("" for none).
func toolsNotice(used []string) string {
	note := handback.ToolsNote(used)
	if note == "" {
		return ""
	}
	return systemReminder(note) + "\n"
}
