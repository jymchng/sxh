package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SubagentRun is one row of subagent_runs (migration 0011): the durable
// link between a parent's `task` tool call and its child session.
type SubagentRun struct {
	ChildSessionID  string
	ParentSessionID string
	ParentTurnID    string
	ParentCallID    string
	ChildTurnID     string
	Description     string
	SubagentType    string
	Model           string
	Background      bool
	Status          string // running | completed | failed | cancelled | interrupted
	ResultPreview   string
	Error           string
	StoppedBy       string
	Runs            int
	StartedAt       time.Time
	CompletedAt     *time.Time
}

// Subagent run statuses.
const (
	RunRunning     = "running"
	RunCompleted   = "completed"
	RunFailed      = "failed"
	RunCancelled   = "cancelled"
	RunInterrupted = "interrupted"
)

// AgentRepo persists subagent runs and serves the cross-session
// aggregates of session.tree and session.overview. It is not part of
// Repos (repos.go is a shared file); construct it directly:
// sqlite.AgentRepo{}.
type AgentRepo struct{}

const runColumns = `child_session_id, parent_session_id, parent_turn_id, parent_call_id, child_turn_id,
	description, subagent_type, model, background, status, result_preview, error, stopped_by, runs,
	started_at, completed_at`

// InsertRunTx stores a new run.
func (AgentRepo) InsertRunTx(ctx context.Context, r Runner, run *SubagentRun) error {
	if run.Status == "" {
		run.Status = RunRunning
	}
	if run.Runs <= 0 {
		run.Runs = 1
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}
	_, err := r.ExecContext(ctx, `INSERT INTO subagent_runs (`+runColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		run.ChildSessionID, run.ParentSessionID, run.ParentTurnID, run.ParentCallID, run.ChildTurnID,
		run.Description, run.SubagentType, run.Model, boolInt(run.Background), run.Status, run.ResultPreview,
		run.Error, run.StoppedBy, run.Runs, nano(run.StartedAt), nullNano(run.CompletedAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert subagent run %s: %w", run.ChildSessionID, err)
	}
	return nil
}

// GetRunTx loads the run of a child session.
func (AgentRepo) GetRunTx(ctx context.Context, r Runner, childSessionID string) (*SubagentRun, error) {
	return scanRun(r.QueryRowContext(ctx, `SELECT `+runColumns+` FROM subagent_runs WHERE child_session_id=?`, childSessionID))
}

// RunsByParentTx lists the runs started by a parent session, oldest first.
func (AgentRepo) RunsByParentTx(ctx context.Context, r Runner, parentSessionID string) ([]*SubagentRun, error) {
	return queryRuns(ctx, r, `SELECT `+runColumns+` FROM subagent_runs WHERE parent_session_id=? ORDER BY started_at, child_session_id`, parentSessionID)
}

// RunsByStatusTx lists every run in a status, oldest first.
func (AgentRepo) RunsByStatusTx(ctx context.Context, r Runner, status string) ([]*SubagentRun, error) {
	return queryRuns(ctx, r, `SELECT `+runColumns+` FROM subagent_runs WHERE status=? ORDER BY started_at, child_session_id`, status)
}

// AllRunsTx lists every run (overview and tree decoration).
func (AgentRepo) AllRunsTx(ctx context.Context, r Runner) ([]*SubagentRun, error) {
	return queryRuns(ctx, r, `SELECT `+runColumns+` FROM subagent_runs ORDER BY started_at, child_session_id`)
}

// FinishRunTx moves a running run to a final status. It returns false
// (and changes nothing) when the run is not running or belongs to a
// different child turn, so exactly one caller reports a completion.
func (AgentRepo) FinishRunTx(ctx context.Context, r Runner, childSessionID, childTurnID, status, preview, errText string, at time.Time) (bool, error) {
	res, err := r.ExecContext(ctx, `UPDATE subagent_runs
		SET status=?, result_preview=?, error=?, completed_at=?
		WHERE child_session_id=? AND status='running' AND (child_turn_id=? OR ?='')`,
		status, preview, errText, nano(at), childSessionID, childTurnID, childTurnID)
	if err != nil {
		return false, fmt.Errorf("sqlite: finish subagent run %s: %w", childSessionID, err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// RestartRunTx marks a finished run as running again for a new child
// turn (a finished subagent resumed by a message or by user input).
// background is false when a tool call waits for it. It returns false
// when the run is already running.
func (AgentRepo) RestartRunTx(ctx context.Context, r Runner, childSessionID, childTurnID string, at time.Time, background bool) (bool, error) {
	res, err := r.ExecContext(ctx, `UPDATE subagent_runs
		SET status='running', child_turn_id=?, result_preview='', error='', stopped_by='', runs=runs+1,
		    background=?, started_at=?, completed_at=NULL
		WHERE child_session_id=? AND status<>'running'`, childTurnID, boolInt(background), nano(at), childSessionID)
	if err != nil {
		return false, fmt.Errorf("sqlite: restart subagent run %s: %w", childSessionID, err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetRunTurnTx records the child turn of a running run.
func (AgentRepo) SetRunTurnTx(ctx context.Context, r Runner, childSessionID, childTurnID string) error {
	_, err := r.ExecContext(ctx, `UPDATE subagent_runs SET child_turn_id=? WHERE child_session_id=?`, childTurnID, childSessionID)
	return err
}

// HandOverRunTx makes parentSessionID the parent of a running run; ok is
// false when the run has ended.
func (AgentRepo) HandOverRunTx(ctx context.Context, r Runner, childSessionID, parentSessionID string) (ok bool, err error) {
	res, err := r.ExecContext(ctx, `UPDATE subagent_runs SET parent_session_id = ? WHERE child_session_id = ? AND status = ?`,
		parentSessionID, childSessionID, RunRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetRunBackgroundTx changes the background flag of a running run
// (agent.background); ok is false when the run is not running or already
// has that flag.
func (AgentRepo) SetRunBackgroundTx(ctx context.Context, r Runner, childSessionID string, background bool) (bool, error) {
	v := 0
	if background {
		v = 1
	}
	res, err := r.ExecContext(ctx, `UPDATE subagent_runs SET background=? WHERE child_session_id=? AND status='running' AND background<>?`,
		v, childSessionID, v)
	if err != nil {
		return false, fmt.Errorf("sqlite: set run background: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetRunStoppedByTx records who asked a child to stop ("client" for a
// human client, "agent" for a parent agent, "" to clear).
func (AgentRepo) SetRunStoppedByTx(ctx context.Context, r Runner, childSessionID, by string) error {
	_, err := r.ExecContext(ctx, `UPDATE subagent_runs SET stopped_by=? WHERE child_session_id=?`, by, childSessionID)
	return err
}

// RunningCountTx counts running children of a parent ("" = all parents).
func (AgentRepo) RunningCountTx(ctx context.Context, r Runner, parentSessionID string) (int, error) {
	q, args := `SELECT COUNT(*) FROM subagent_runs WHERE status='running'`, []any{}
	if parentSessionID != "" {
		q += ` AND parent_session_id=?`
		args = append(args, parentSessionID)
	}
	var n int
	if err := r.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("sqlite: count subagent runs: %w", err)
	}
	return n, nil
}

// RunUsage is the sum of the durable usage.recorded events of a session
// or turn. Cost covers the calls the usage module priced
// (payload priced=true, cost_micro_usd); UnpricedCalls counts the rest.
type RunUsage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ModelCalls       int64
	CostMicroUSD     int64
	UnpricedCalls    int64
	// ToolCalls counts the tool_call conversation items (AGENT-04/09).
	ToolCalls int64
}

// runUsageSums are the aggregate columns scanned by scanRunUsage.
const runUsageSums = `COALESCE(SUM(json_extract(payload,'$.input_tokens')),0),
		COALESCE(SUM(json_extract(payload,'$.output_tokens')),0),
		COALESCE(SUM(json_extract(payload,'$.cache_read_tokens')),0),
		COALESCE(SUM(json_extract(payload,'$.cache_write_tokens')),0),
		COUNT(*),
		COALESCE(SUM(CASE WHEN json_extract(payload,'$.priced') THEN json_extract(payload,'$.cost_micro_usd') ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN json_extract(payload,'$.priced') THEN 0 ELSE 1 END),0)`

func (u *RunUsage) dest() []any {
	return []any{&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.ModelCalls,
		&u.CostMicroUSD, &u.UnpricedCalls}
}

// UsageBySessionTx sums the durable usage.recorded events per session.
// Sessions without any such event are absent from the map (usage is
// never reported as zero when unknown). An empty ids slice means every
// session.
func (AgentRepo) UsageBySessionTx(ctx context.Context, r Runner, ids []string) (map[string]RunUsage, error) {
	q := `SELECT session_id, ` + runUsageSums + `
		FROM events WHERE type='usage.recorded'`
	var args []any
	if len(ids) > 0 {
		q += ` AND session_id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	q += ` GROUP BY session_id`
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: usage by session: %w", err)
	}
	defer rows.Close()
	out := map[string]RunUsage{}
	for rows.Next() {
		var id string
		var u RunUsage
		if err := rows.Scan(append([]any{&id}, u.dest()...)...); err != nil {
			return nil, err
		}
		out[id] = u
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, addToolCalls(ctx, r, ids, out)
}

// addToolCalls adds the tool_call item count of every session already in
// out (sessions without usage stay absent).
func addToolCalls(ctx context.Context, r Runner, ids []string, out map[string]RunUsage) error {
	q := `SELECT session_id, COUNT(*) FROM conversation_items WHERE type='tool_call'`
	var args []any
	if len(ids) > 0 {
		q += ` AND session_id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, err := r.QueryContext(ctx, q+` GROUP BY session_id`, args...)
	if err != nil {
		return fmt.Errorf("sqlite: tool calls by session: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		if u, ok := out[id]; ok {
			u.ToolCalls = n
			out[id] = u
		}
	}
	return rows.Err()
}

// UsageByTurnTx sums the usage.recorded events of one turn (ok=false
// when there are none).
func (AgentRepo) UsageByTurnTx(ctx context.Context, r Runner, sessionID, turnID string) (RunUsage, bool, error) {
	var u RunUsage
	err := r.QueryRowContext(ctx, `SELECT `+runUsageSums+`
		FROM events WHERE session_id=? AND type='usage.recorded' AND json_extract(payload,'$.turn_id')=?`,
		sessionID, turnID).Scan(u.dest()...)
	if err != nil {
		return u, false, fmt.Errorf("sqlite: usage by turn: %w", err)
	}
	if err := r.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversation_items WHERE session_id=? AND turn_id=? AND type='tool_call'`,
		sessionID, turnID).Scan(&u.ToolCalls); err != nil {
		return u, false, fmt.Errorf("sqlite: tool calls by turn: %w", err)
	}
	return u, u.ModelCalls > 0, nil
}

// OwnItems leaves out the items a fork took over from its parent
// (internal/history: their turns name the one they were copied from).
const OwnItems = ` AND turn_id NOT IN (SELECT id FROM turns WHERE session_id = conversation_items.session_id AND metadata LIKE '%"forked_from_turn"%')`

// ToolCallsTx counts the tool calls of a session, over all its own turns.
func (AgentRepo) ToolCallsTx(ctx context.Context, r Runner, sessionID string) (int64, error) {
	var n int64
	err := r.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversation_items WHERE session_id=? AND type='tool_call'`+OwnItems, sessionID).Scan(&n)
	return n, err
}

// LastEventTimesTx returns the time of every session's newest durable
// event.
func (AgentRepo) LastEventTimesTx(ctx context.Context, r Runner) (map[string]time.Time, error) {
	rows, err := r.QueryContext(ctx, `SELECT e.session_id, e.occurred_at FROM events e
		JOIN (SELECT session_id, MAX(sequence) AS s FROM events
		      WHERE type NOT IN ('session.stalled','session.unstalled','session.job_state') GROUP BY session_id) m
		  ON m.session_id = e.session_id AND m.s = e.sequence`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: last events: %w", err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = fromNano(at)
	}
	return out, rows.Err()
}

// PendingInteractionCountsTx counts pending interactions (questions,
// plan approvals; table of migration 0004) per session.
func (AgentRepo) PendingInteractionCountsTx(ctx context.Context, r Runner) (map[string]int, error) {
	out, err := countBy(ctx, r, `SELECT session_id, COUNT(*) FROM interactions WHERE state='PENDING' GROUP BY session_id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: pending interactions: %w", err)
	}
	return out, nil
}

// AttachedClientsTx lists the distinct clients with an active attachment
// on each session (session.overview attached_clients).
func (AgentRepo) AttachedClientsTx(ctx context.Context, r Runner) (map[string][]string, error) {
	rows, err := r.QueryContext(ctx, `SELECT DISTINCT session_id, client_id FROM attachments WHERE detached_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: attached clients: %w", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var sid, cid string
		if err := rows.Scan(&sid, &cid); err != nil {
			return nil, fmt.Errorf("sqlite: attached clients: %w", err)
		}
		out[sid] = append(out[sid], cid)
	}
	return out, rows.Err()
}

// countBy runs a `SELECT key, COUNT(*) ... GROUP BY key` query.
func countBy(ctx context.Context, r Runner, q string, args ...any) (map[string]int, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// PendingApprovalCountsTx counts PENDING approvals per session.
func (AgentRepo) PendingApprovalCountsTx(ctx context.Context, r Runner) (map[string]int, error) {
	out, err := countBy(ctx, r, `SELECT session_id, COUNT(*) FROM approvals WHERE state='PENDING' GROUP BY session_id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: pending approvals: %w", err)
	}
	return out, nil
}

// QueuedTurnCountsTx counts QUEUED turns per session.
func (AgentRepo) QueuedTurnCountsTx(ctx context.Context, r Runner) (map[string]int, error) {
	out, err := countBy(ctx, r, `SELECT session_id, COUNT(*) FROM turns WHERE status='QUEUED' GROUP BY session_id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: queued turns: %w", err)
	}
	return out, nil
}

// TurnBrief is the latest non-queued turn of a session.
type TurnBrief struct {
	SessionID string
	TurnID    string
	Status    string
	Error     string
	Source    string // metadata.source ("" when absent)
	// ErrorCode and Retryable classify a FAILED turn (metadata
	// error_code / error_retryable; "" for older turns).
	ErrorCode string
	Retryable bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// LatestTurnsTx returns, per session, the most recently created turn
// that is not QUEUED. Sessions without turns are absent.
func (AgentRepo) LatestTurnsTx(ctx context.Context, r Runner) (map[string]TurnBrief, error) {
	rows, err := r.QueryContext(ctx, `SELECT t.session_id, t.id, t.status, t.error,
			COALESCE(json_extract(t.metadata,'$.source'),''),
			COALESCE(json_extract(t.metadata,'$.error_code'),''),
			COALESCE(json_extract(t.metadata,'$.error_retryable'),''), t.created_at, t.updated_at
		FROM turns t
		JOIN (SELECT session_id, MAX(created_at) AS mc FROM turns WHERE status<>'QUEUED' GROUP BY session_id) m
		  ON m.session_id = t.session_id AND m.mc = t.created_at
		WHERE t.status<>'QUEUED'`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: latest turns: %w", err)
	}
	defer rows.Close()
	out := map[string]TurnBrief{}
	for rows.Next() {
		var b TurnBrief
		var created, updated int64
		var retryable string
		if err := rows.Scan(&b.SessionID, &b.TurnID, &b.Status, &b.Error, &b.Source, &b.ErrorCode, &retryable, &created, &updated); err != nil {
			return nil, err
		}
		b.Retryable = retryable == "true"
		b.CreatedAt, b.UpdatedAt = fromNano(created), fromNano(updated)
		out[b.SessionID] = b
	}
	return out, rows.Err()
}

// LastEventTimeTx returns the time of the session's newest durable event
// (ok=false when it has none).
func (AgentRepo) LastEventTimeTx(ctx context.Context, r Runner, sessionID string) (time.Time, bool, error) {
	var at int64
	err := r.QueryRowContext(ctx, `SELECT occurred_at FROM events WHERE session_id=?
		AND type NOT IN ('session.stalled','session.unstalled','session.job_state') ORDER BY sequence DESC LIMIT 1`, sessionID).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("sqlite: last event: %w", err)
	}
	return fromNano(at), true, nil
}

func queryRuns(ctx context.Context, r Runner, q string, args ...any) ([]*SubagentRun, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list subagent runs: %w", err)
	}
	defer rows.Close()
	var out []*SubagentRun
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

func scanRun(row interface{ Scan(...any) error }) (*SubagentRun, error) {
	var run SubagentRun
	var bg int
	var started int64
	var completed sql.NullInt64
	err := row.Scan(&run.ChildSessionID, &run.ParentSessionID, &run.ParentTurnID, &run.ParentCallID, &run.ChildTurnID,
		&run.Description, &run.SubagentType, &run.Model, &bg, &run.Status, &run.ResultPreview, &run.Error,
		&run.StoppedBy, &run.Runs, &started, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan subagent run: %w", err)
	}
	run.Background = bg != 0
	run.StartedAt = fromNano(started)
	if completed.Valid {
		t := fromNano(completed.Int64)
		run.CompletedAt = &t
	}
	return &run, nil
}
