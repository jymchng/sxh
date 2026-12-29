package application

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// The data of a finished subagent's result that Claude Code 2.1.346
// writes in the Agent tool_use_result (knowledge 06:146; capture
// cc-2.1.346/maxturns): the totals, the model, the tools it used and
// its toolStats. The stream-json printer maps the keys onto Claude
// Code's names (totalTokens, totalToolUseCount, totalDurationMs,
// resolvedModel, toolsUsed, toolStats).

// agentToolStats is Claude Code's toolStats of one run (2.1.337 `fia`):
// Read counts as a read, Glob and Grep as searches, Bash as a command,
// the file-editing tools as edits with the lines they added and removed,
// every other tool as "other". The tools a subagent of the run used are
// added in.
type agentToolStats struct {
	ReadCount      int `json:"readCount"`
	SearchCount    int `json:"searchCount"`
	BashCount      int `json:"bashCount"`
	EditFileCount  int `json:"editFileCount"`
	LinesAdded     int `json:"linesAdded"`
	LinesRemoved   int `json:"linesRemoved"`
	OtherToolCount int `json:"otherToolCount"`
}

// statsIgnoredTools are not counted (Claude Code leaves out the tools
// that only manage the run itself). TodoWrite is counted: 2.1.358, live,
// parity run oddagent/fg (otherToolCount 1 for a run whose only other tool
// was one TodoWrite).
var statsIgnoredTools = map[string]bool{
	"TaskCreate": true, "TaskUpdate": true, "TaskList": true, "TaskGet": true,
	"ToolSearch": true, "SubagentHandback": true, "Agent": true, "Task": true,
}

// count adds one tool call.
func (s *agentToolStats) count(name string, args json.RawMessage) {
	switch name {
	case "Read":
		s.ReadCount++
	case "Glob", "Grep":
		s.SearchCount++
	case "Bash":
		s.BashCount++
	case "Edit", "Write", "NotebookEdit", "MultiEdit":
		s.EditFileCount++
		var in struct {
			Old     string `json:"old_string"`
			New     string `json:"new_string"`
			Content string `json:"content"`
			Source  string `json:"new_source"`
		}
		_ = json.Unmarshal(args, &in)
		added, removed := changedLines(in.Old, in.New+in.Content+in.Source)
		s.LinesAdded += added
		s.LinesRemoved += removed
	default:
		if !statsIgnoredTools[name] {
			s.OtherToolCount++
		}
	}
}

// changedLines counts the lines a replacement of old by new adds and
// removes: the lines of each that are not in their common start or end.
func changedLines(old, new string) (added, removed int) {
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	a, b := split(old), split(new)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return len(b), len(a)
}

// toolStatsOf reads the tool calls of a turn, and of the turns of the
// subagents it started, into stats; used lists the tools by name.
func (m *AgentsModule) toolStatsOf(ctx context.Context, turnID string) (stats agentToolStats, used []string) {
	seen := map[string]bool{}
	names := map[string]bool{}
	var walk func(turnID string, depth int)
	walk = func(turnID string, depth int) {
		if turnID == "" || seen[turnID] || depth > 8 {
			return
		}
		seen[turnID] = true
		rows, err := m.s.db.SQL().QueryContext(ctx,
			`SELECT content FROM conversation_items WHERE turn_id = ? AND type = ? ORDER BY seq`, turnID, string(conversation.ToolCall))
		if err != nil {
			return
		}
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil {
				break
			}
			var c struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal([]byte(raw), &c) != nil || c.Name == "" {
				continue
			}
			if depth == 0 {
				names[c.Name] = true
			}
			stats.count(c.Name, c.Arguments)
		}
		rows.Close()
		kids, err := m.s.db.SQL().QueryContext(ctx, `SELECT child_turn_id FROM subagent_runs WHERE parent_turn_id = ?`, turnID)
		if err != nil {
			return
		}
		var next []string
		for kids.Next() {
			var id string
			if kids.Scan(&id) == nil {
				next = append(next, id)
			}
		}
		kids.Close()
		for _, id := range next {
			walk(id, depth+1)
		}
	}
	walk(turnID, 0)
	for n := range names {
		used = append(used, n)
	}
	sort.Strings(used)
	return stats, used
}

// resultTotals adds the totals of a finished run to the data of its
// Agent result.
func (m *AgentsModule) resultTotals(ctx context.Context, childID string, tr *turn.Turn, u sqlite.RunUsage, known bool, data map[string]any) {
	ctx = context.WithoutCancel(ctx)
	if known {
		_, data["total_tokens"] = m.requestTokens(ctx, childID) // the last request's, as Claude Code
		data["total_tool_use_count"] = u.ToolCalls
	}
	end := time.Now().UTC()
	if tr.CompletedAt != nil {
		end = *tr.CompletedAt
	}
	if run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), childID); err == nil {
		data["total_duration_ms"] = end.Sub(run.StartedAt).Milliseconds()
		if run.Model != "" {
			data["resolved_model"] = run.Model
		}
	}
	stats, used := m.toolStatsOf(ctx, tr.ID)
	if len(used) > 0 {
		data["tools_used"] = used
	}
	data["tool_stats"] = stats // Claude Code writes it with zeros too
}
