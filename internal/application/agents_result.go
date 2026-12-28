package application

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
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
	use := handback.Usage{Tokens: tokens, ToolUses: m.toolUses(ctx, childID, u.ToolCalls)}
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
	return m.savedWhenLong(ctx, m.childResult(ctx, childID, tr, data, false))
}

const (
	// agentResultMax is the longest Agent result the conversation gets
	// whole, in characters (Claude Code 2.1.358, live,
	// captures/cc-2.1.358/automation: a result of 50,121 characters was
	// saved, one of 49,361 was not).
	agentResultMax = 50000
	// noticeMax and noticeKeep: a task notification longer than
	// noticeMax characters keeps its first and last noticeKeep (same
	// capture: a 216,000-character report).
	noticeMax  = 100000
	noticeKeep = 50000
)

// savedWhenLong saves an Agent result of more than agentResultMax
// characters in the session's tool-results folder, as the JSON of its
// content blocks, and answers with Claude Code's <persisted-output>
// block: the size of the file, its path and its first 2,000 characters.
func (m *AgentsModule) savedWhenLong(ctx context.Context, res tools.Result) tools.Result {
	if res.IsError || utf16Len(res.Output) <= agentResultMax {
		return res
	}
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" || cc.CallID == "" {
		return res
	}
	return savedAgentResult(m.s.ToolResultsDir(cc.SessionID), cc.CallID, res)
}

// savedAgentResult is savedWhenLong for the call callID of a session
// whose tool results are kept in dir.
func savedAgentResult(dir, callID string, res tools.Result) tools.Result {
	if dir == "" || res.IsError || utf16Len(res.Output) <= agentResultMax {
		return res
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode([]struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{{"text", res.Output}}); err != nil {
		return res
	}
	body := bytes.TrimRight(buf.Bytes(), "\n")
	path := filepath.Join(dir, safeFileName(callID)+".json")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return res
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return res
	}
	preview, more := persistPreview(string(body))
	res.Output = persistedOutputText(shellContent{Stdout: preview, PreviewMore: more, OutputFile: path, OutputSize: int64(len(body))})
	return res
}

// safeFileName keeps a call id a file name.
func safeFileName(id string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 || r == ':' {
			return '_'
		}
		return r
	}, id)
}

// cutLongNotice is a task notification as the conversation gets it: past
// noticeMax characters, its first and last noticeKeep around Claude
// Code's marker.
func cutLongNotice(s string) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= noticeMax {
		return s
	}
	head, tail := u[:noticeKeep], u[len(u)-noticeKeep:]
	if utf16.IsSurrogate(rune(head[len(head)-1])) && head[len(head)-1] < 0xDC00 {
		head = head[:len(head)-1]
	}
	if tail[0] >= 0xDC00 && tail[0] <= 0xDFFF {
		tail = tail[1:]
	}
	return string(utf16.Decode(head)) + fmt.Sprintf("\n\n... [%d characters truncated] ...\n\n", len(u)-len(head)-len(tail)) + string(utf16.Decode(tail))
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
	unnamed := used
	if child, err := m.s.SessionGet(ctx, childID); err == nil && child.ParentSessionID != "" {
		unnamed = m.toolsUnnamed(ctx, child.ParentSessionID, childID, time.Time{})
	}
	res := handback.Result{}
	if !resumed {
		res.Trailer = m.resultTrailer(ctx, childID, tr.ID)
	}
	bound := func(text string) string {
		text, cut := agents.TruncateResult(text, agents.MaxResultBytes, childID)
		data["truncated"] = cut
		return text
	}
	if cut := outputLimitFailure(tr); cut != "" {
		data["status"], data["truncated"] = agents.StatusFailed, false
		return tools.Result{Output: cut + agentContinueHint(childID), IsError: true, Data: data}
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
			res.Tools, res.Report, res.Framed = unnamed, bound(report), true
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
		res.Tools = unnamed // not named beside an empty report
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
	return m.calledTools(ctx, "turn_id", turnID, time.Time{})
}

// calledTools names the tools called in a turn or a session (column
// turn_id or session_id), sorted; a call that still ran at the moment before (zero: now) is not
// counted.
func (m *AgentsModule) calledTools(ctx context.Context, column, id string, before time.Time) []string {
	rows, err := m.s.db.SQL().QueryContext(ctx,
		`SELECT created_at, content FROM conversation_items WHERE `+column+` = ? AND rewound_at IS NULL AND type IN (?, ?)`+sqlite.OwnItems+` ORDER BY seq`,
		id, string(conversation.ToolCall), string(conversation.ToolResult))
	if err != nil {
		return nil
	}
	defer rows.Close()
	names, done := map[string]string{}, map[string]bool{}
	for rows.Next() {
		var at int64
		var raw string
		if rows.Scan(&at, &raw) != nil {
			break
		}
		if !before.IsZero() && at > before.UnixNano() {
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
			done[c.CallID] = true
			if strings.Contains(out[:min(len(out), 80)], "No such tool available") {
				delete(names, c.CallID)
			}
		} else if c.Name != "" && c.Name != "SubagentHandback" {
			names[c.CallID] = c.Name
		}
	}
	seen := map[string]bool{}
	var out []string
	for id, n := range names {
		if done[id] && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// toolsUnnamed names the tools the agent childID used that the requests
// of the conversation that reads of it did not name yet, by a call of
// its own or by an earlier line of this kind (Claude Code 2.1.354: "the
// tools the sub-agent called that this conversation's requests did not
// yet name"; live, captures cc-2.1.354/told/agent-messages).
func (m *AgentsModule) toolsUnnamed(ctx context.Context, readerID, childID string, before time.Time) []string {
	used := m.calledTools(ctx, "session_id", childID, before)
	if len(used) == 0 {
		return nil
	}
	named := m.namedTools(ctx, readerID)
	var out []string
	for _, n := range used {
		if !named[n] {
			out = append(out, n)
		}
	}
	return out
}

// namedTools are the tool names in the requests a session has sent: the
// calls of its latest response, and what came after them, are in none
// yet.
func (m *AgentsModule) namedTools(ctx context.Context, sessionID string) map[string]bool {
	named := map[string]bool{}
	rows, err := m.s.db.SQL().QueryContext(ctx,
		`SELECT created_at, type, content FROM conversation_items WHERE session_id = ? AND rewound_at IS NULL
		 AND (type IN (?, ?) OR content LIKE '%tools-used-before-summary%' OR content LIKE '%"tools_used"%') ORDER BY seq`,
		sessionID, string(conversation.ToolCall), string(conversation.AssistantMessage))
	if err != nil {
		return named
	}
	defer rows.Close()
	latest, pending := "", []string(nil)
	flush := func() {
		for _, n := range pending {
			named[n] = true
		}
		pending = nil
	}
	// What was stored when the request in flight went out is in it, though
	// no response follows yet.
	asked := m.s.askedAt(sessionID)
	inFlight := func() {
		flush()
		asked = math.MaxInt64
	}
	if asked == 0 {
		asked = math.MaxInt64
	}
	for rows.Next() {
		var at int64
		var typ, raw string
		if rows.Scan(&at, &typ, &raw) != nil {
			break
		}
		if at > asked {
			inFlight()
		}
		var c struct {
			Name       string   `json:"name"`
			ResponseID string   `json:"response_id"`
			Text       string   `json:"text"`
			Output     any      `json:"output"`
			Blocks     []string `json:"blocks"`
			ToolsUsed  []string `json:"tools_used"`
		}
		if json.Unmarshal([]byte(raw), &c) != nil {
			continue
		}
		switch conversation.ItemType(typ) {
		case conversation.ToolCall:
			if c.ResponseID != latest {
				flush()
				latest = c.ResponseID
			}
			pending = append(pending, c.Name)
		case conversation.AssistantMessage:
			flush()
		case conversation.ToolResult:
			if out, ok := c.Output.(string); ok {
				if p, ok := handback.Parse(out); ok {
					pending = append(pending, p.Tools...)
				} else {
					// A forked skill's result starts with the line.
					first, _, _ := strings.Cut(out, "\n")
					pending = append(pending, handback.NotedTools(first)...)
				}
			}
		default:
			names := c.ToolsUsed
			for _, b := range append(c.Blocks, c.Text) {
				names = append(names, handback.NotedTools(b)...)
			}
			pending = append(pending, names...)
		}
	}
	if asked != math.MaxInt64 { // nothing came after the request
		flush()
	}
	return named
}

// noticeBlocks are the text blocks of a background subagent's notice to
// parentID: the tools it used that the parent has not been told of, when
// the notice carries text of it (withText), then the notice.
func (m *AgentsModule) noticeBlocks(ctx context.Context, parentID, childID, notice string, withText bool) []string {
	notice = cutLongNotice(notice)
	if withText {
		if used := m.toolsUnnamed(ctx, parentID, childID, time.Time{}); len(used) > 0 {
			return []string{toolsNotice(used), agent.TaskNotificationText(notice)}
		}
	}
	return []string{notice}
}

// toolUses counts a subagent's tool calls since its launch, as Claude
// Code's usage does (2.1.354, live, zsend, zfgmonc); turn is the count
// of the turn that ended.
func (m *AgentsModule) toolUses(ctx context.Context, childID string, turn int64) int64 {
	if n, err := m.runs.ToolCallsTx(ctx, m.s.db.SQL(), childID); err == nil && n > turn {
		return n
	}
	return turn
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
