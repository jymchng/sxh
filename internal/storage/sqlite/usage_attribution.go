package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// AttributedUsage is one usage record with its attribution and, for a
// call in a scheduled turn, the schedule's prompt and timing (SESS-25).
type AttributedUsage struct {
	SessionID        string
	TurnID           string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	At               time.Time
	Attribution      UsageAttribution
	// Schedule fields: set when ScheduleID names a schedule that still
	// exists.
	SchedulePrompt   string
	ScheduleCron     string
	ScheduleInterval time.Duration
	// ScheduleDynamic: the schedule is a wake-up the model set
	// (ScheduleWakeup), Claude Code's dynamic loop.
	ScheduleDynamic bool
}

// AttributedSinceTx lists the usage records made at or after since,
// oldest first.
func (UsageRepo) AttributedSinceTx(ctx context.Context, r Runner, since time.Time) ([]AttributedUsage, error) {
	rows, err := r.QueryContext(ctx, `SELECT u.session_id, u.turn_id, u.model, u.input_tokens, u.output_tokens,
		u.cache_read_tokens, u.cache_write_tokens, u.created_at,
		u.agent_type, u.skill, u.plugin, u.mcp_server, u.schedule_id, u.effort, u.subagent, u.workflow,
		u.always_on_tokens, u.large_tool_result_tokens,
		COALESCE(s.prompt,''), COALESCE(s.cron,''), COALESCE(s.interval_ms,0), COALESCE(s.kind,''), COALESCE(s.created_by,'')
		FROM usage_records u LEFT JOIN schedules s ON s.id = u.schedule_id AND u.schedule_id <> ''
		WHERE u.created_at >= ? ORDER BY u.created_at, u.rowid`, nano(since))
	if err != nil {
		return nil, fmt.Errorf("sqlite: attributed usage: %w", err)
	}
	defer rows.Close()
	var out []AttributedUsage
	for rows.Next() {
		var (
			u                  AttributedUsage
			at, interval       int64
			sub, wf            int
			kind, createdBy    string
			prompt, cron       sql.NullString
			agent, skill, plug string
		)
		if err := rows.Scan(&u.SessionID, &u.TurnID, &u.Model, &u.InputTokens, &u.OutputTokens,
			&u.CacheReadTokens, &u.CacheWriteTokens, &at,
			&agent, &skill, &plug, &u.Attribution.MCPServer, &u.Attribution.ScheduleID, &u.Attribution.Effort, &sub, &wf,
			&u.Attribution.AlwaysOnTokens, &u.Attribution.LargeToolResultTokens,
			&prompt, &cron, &interval, &kind, &createdBy); err != nil {
			return nil, fmt.Errorf("sqlite: attributed usage: %w", err)
		}
		u.At = time.Unix(0, at)
		u.Attribution.AgentType, u.Attribution.Skill, u.Attribution.Plugin = agent, skill, plug
		u.Attribution.Subagent, u.Attribution.Workflow = sub != 0, wf != 0
		u.SchedulePrompt, u.ScheduleCron = prompt.String, cron.String
		u.ScheduleInterval = time.Duration(interval) * time.Millisecond
		u.ScheduleDynamic = kind == "once" && createdBy == "agent"
		out = append(out, u)
	}
	return out, rows.Err()
}

// SessionParentsTx maps every session that has a parent to that parent.
func (UsageRepo) SessionParentsTx(ctx context.Context, r Runner) (map[string]string, error) {
	rows, err := r.QueryContext(ctx, `SELECT id, parent_session_id FROM sessions WHERE parent_session_id <> ''`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: session parents: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, parent string
		if err := rows.Scan(&id, &parent); err != nil {
			return nil, fmt.Errorf("sqlite: session parents: %w", err)
		}
		out[id] = parent
	}
	return out, rows.Err()
}
