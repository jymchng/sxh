package application

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// A SendMessage that resumes a finished subagent answers at once, and the
// agent reports by a notification: also when its first run was in the
// foreground, in the terminal and in print mode. Only in a session whose
// background tasks are off does it wait for the resumed run and return
// the report (Claude Code 2.1.354 with
// CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1, live, capture
// cc-2.1.354/send-message-resume).

// metaAwaited marks the turn of a resumed subagent that such a call waits
// for: its run is a foreground run and notifies nobody.
const metaAwaited = "awaited"

// resumedText is the message of the JSON line above the report.
const resumedText = "Resumed agent. Its final report follows this JSON, framed by the harness."

// awaited reports whether turnID was started for a call that waits.
func (m *AgentsModule) awaited(ctx context.Context, turnID string) bool {
	tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), turnID)
	return err == nil && tr.Metadata[metaAwaited] != ""
}

// boundTo reports whether run is about turnID, or about the turn that
// followed it, and not still about the run before a resumed one.
func (m *AgentsModule) boundTo(ctx context.Context, run *sqlite.SubagentRun, turnID string) bool {
	return run.ChildTurnID == turnID || !m.awaited(ctx, turnID)
}

// awaitResumed waits for the run res resumed and answers with its report.
// to is the recipient as the model named it.
func (m *AgentsModule) awaitResumed(ctx context.Context, to string, res *SendResult) (tools.Result, error) {
	data := map[string]any{}
	raw, _ := json.Marshal(res)
	_ = json.Unmarshal(raw, &data)
	data["child_session_id"] = res.ToSessionID
	return m.waitForeground(ctx, res.ToSessionID, res.TurnID, data, func(ctx context.Context, childID string, tr *turn.Turn, data map[string]any) tools.Result {
		out := m.childResult(ctx, childID, tr, data, true)
		if out.IsError && runStatusOf(tr.Status) != agents.StatusCompleted {
			// Claude Code's result is no error: the message was sent.
			out.IsError = false
			out.Output = teamsJSON(struct {
				Success  bool   `json:"success"`
				Message  string `json:"message"`
				Delivery string `json:"delivery"`
			}{false, `Agent "` + to + `" was resumed but failed while running: ` + out.Output, "unconfirmed"})
			return out
		}
		out.Output = teamsJSON(struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}{true, resumedText}) + "\n" + out.Output
		return out
	})
}
