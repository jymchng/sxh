package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/procs"
)

// ProcessRepo persists managed process records (migration 0010).
type ProcessRepo struct{}

const processCols = `id, session_id, turn_id, call_id, name, command, cwd, started_by, pid, pgid, start_ticks,
	status, exit_code, signal, detail, notify_on_exit, promoted, log_path, output_bytes, started_at, ended_at`

// InsertTx stores a new process.
func (ProcessRepo) InsertTx(ctx context.Context, r Runner, p *procs.Process) error {
	_, err := r.ExecContext(ctx, `INSERT INTO processes (`+processCols+`)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.SessionID, p.TurnID, p.CallID, p.Name, p.Command, p.Cwd, p.StartedBy, p.PID, p.PGID, p.StartTicks,
		string(p.Status), procNullInt(p.ExitCode), p.Signal, p.Detail, procBoolInt(p.NotifyOnExit), procBoolInt(p.Promoted),
		p.LogPath, p.OutputBytes, nano(p.StartedAt), nullNano(p.EndedAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert process %s: %w", p.ID, err)
	}
	return nil
}

// UpdateTx persists the mutable process fields.
func (ProcessRepo) UpdateTx(ctx context.Context, r Runner, p *procs.Process) error {
	res, err := r.ExecContext(ctx, `UPDATE processes SET
		status=?, exit_code=?, signal=?, detail=?, notify_on_exit=?, output_bytes=?, ended_at=? WHERE id=?`,
		string(p.Status), procNullInt(p.ExitCode), p.Signal, p.Detail, procBoolInt(p.NotifyOnExit), p.OutputBytes, nullNano(p.EndedAt), p.ID)
	if err != nil {
		return fmt.Errorf("sqlite: update process %s: %w", p.ID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetTx loads one process.
func (ProcessRepo) GetTx(ctx context.Context, r Runner, id string) (*procs.Process, error) {
	return scanProcess(r.QueryRowContext(ctx, `SELECT `+processCols+` FROM processes WHERE id=?`, id))
}

// ListTx lists processes newest first; an empty sessionID lists every
// session. limit <= 0 means no limit.
func (ProcessRepo) ListTx(ctx context.Context, r Runner, sessionID string, limit int) ([]*procs.Process, error) {
	q := `SELECT ` + processCols + ` FROM processes`
	var args []any
	if sessionID != "" {
		q += ` WHERE session_id=?`
		args = append(args, sessionID)
	}
	q += ` ORDER BY started_at DESC, rowid DESC`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return scanProcesses(ctx, r, q, args...)
}

// RunningTx lists every process recorded as running (startup recovery).
func (ProcessRepo) RunningTx(ctx context.Context, r Runner) ([]*procs.Process, error) {
	return scanProcesses(ctx, r, `SELECT `+processCols+` FROM processes WHERE status='running' ORDER BY started_at, rowid`)
}

func scanProcess(row rowScanner) (*procs.Process, error) {
	var (
		p        procs.Process
		status   string
		exit     sql.NullInt64
		notify   int
		promoted int
		started  int64
		ended    sql.NullInt64
	)
	err := row.Scan(&p.ID, &p.SessionID, &p.TurnID, &p.CallID, &p.Name, &p.Command, &p.Cwd, &p.StartedBy,
		&p.PID, &p.PGID, &p.StartTicks, &status, &exit, &p.Signal, &p.Detail, &notify, &promoted,
		&p.LogPath, &p.OutputBytes, &started, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan process: %w", err)
	}
	p.Status = procs.Status(status)
	if exit.Valid {
		v := int(exit.Int64)
		p.ExitCode = &v
	}
	p.NotifyOnExit, p.Promoted = notify != 0, promoted != 0
	p.StartedAt, p.EndedAt = fromNano(started), timeFromNullNano(ended)
	return &p, nil
}

func scanProcesses(ctx context.Context, r Runner, q string, args ...any) ([]*procs.Process, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: query processes: %w", err)
	}
	defer rows.Close()
	out := []*procs.Process{}
	for rows.Next() {
		p, err := scanProcess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MonitorRepo persists monitor records (migration 0010).
type MonitorRepo struct{}

const monitorCols = `id, session_id, turn_id, process_id, command, description, pattern, deadline_at,
	state, end_reason, end_detail, fired_count, line_count, created_at, ended_at`

// InsertTx stores a new monitor.
func (MonitorRepo) InsertTx(ctx context.Context, r Runner, m *procs.Monitor) error {
	_, err := r.ExecContext(ctx, `INSERT INTO monitors (`+monitorCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.SessionID, m.TurnID, m.ProcessID, m.Command, m.Description, m.Pattern, nullNano(m.DeadlineAt),
		string(m.State), m.EndReason, m.EndDetail, m.FiredCount, m.LineCount, nano(m.CreatedAt), nullNano(m.EndedAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert monitor %s: %w", m.ID, err)
	}
	return nil
}

// UpdateTx persists the mutable monitor fields.
func (MonitorRepo) UpdateTx(ctx context.Context, r Runner, m *procs.Monitor) error {
	res, err := r.ExecContext(ctx, `UPDATE monitors SET
		state=?, end_reason=?, end_detail=?, fired_count=?, line_count=?, ended_at=? WHERE id=?`,
		string(m.State), m.EndReason, m.EndDetail, m.FiredCount, m.LineCount, nullNano(m.EndedAt), m.ID)
	if err != nil {
		return fmt.Errorf("sqlite: update monitor %s: %w", m.ID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetTx loads one monitor.
func (MonitorRepo) GetTx(ctx context.Context, r Runner, id string) (*procs.Monitor, error) {
	return scanMonitor(r.QueryRowContext(ctx, `SELECT `+monitorCols+` FROM monitors WHERE id=?`, id))
}

// ListTx lists monitors newest first; an empty sessionID lists every
// session.
func (MonitorRepo) ListTx(ctx context.Context, r Runner, sessionID string, limit int) ([]*procs.Monitor, error) {
	q := `SELECT ` + monitorCols + ` FROM monitors`
	var args []any
	if sessionID != "" {
		q += ` WHERE session_id=?`
		args = append(args, sessionID)
	}
	q += ` ORDER BY created_at DESC, rowid DESC`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return scanMonitors(ctx, r, q, args...)
}

// ActiveTx lists every monitor recorded as active (startup recovery).
func (MonitorRepo) ActiveTx(ctx context.Context, r Runner) ([]*procs.Monitor, error) {
	return scanMonitors(ctx, r, `SELECT `+monitorCols+` FROM monitors WHERE state='active' ORDER BY created_at, rowid`)
}

func scanMonitor(row rowScanner) (*procs.Monitor, error) {
	var (
		m        procs.Monitor
		state    string
		deadline sql.NullInt64
		created  int64
		ended    sql.NullInt64
	)
	err := row.Scan(&m.ID, &m.SessionID, &m.TurnID, &m.ProcessID, &m.Command, &m.Description, &m.Pattern, &deadline,
		&state, &m.EndReason, &m.EndDetail, &m.FiredCount, &m.LineCount, &created, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan monitor: %w", err)
	}
	m.State = procs.MonitorState(state)
	m.DeadlineAt, m.CreatedAt, m.EndedAt = timeFromNullNano(deadline), fromNano(created), timeFromNullNano(ended)
	return &m, nil
}

func scanMonitors(ctx context.Context, r Runner, q string, args ...any) ([]*procs.Monitor, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: query monitors: %w", err)
	}
	defer rows.Close()
	out := []*procs.Monitor{}
	for rows.Next() {
		m, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func procNullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func procBoolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// NoticeRepo persists notices held for a session's agent (migration
// 0010, table agent_notices).
type NoticeRepo struct{}

// AddTx holds a notice.
func (NoticeRepo) AddTx(ctx context.Context, r Runner, sessionID, kind, text string, at time.Time) error {
	if _, err := r.ExecContext(ctx, `INSERT INTO agent_notices (session_id, kind, text, created_at) VALUES(?,?,?,?)`,
		sessionID, kind, text, nano(at)); err != nil {
		return fmt.Errorf("sqlite: hold notice: %w", err)
	}
	return nil
}

// TakeTx returns the session's held notices oldest first and marks them
// delivered at at. Run it in a transaction so each notice is handed out
// once.
func (NoticeRepo) TakeTx(ctx context.Context, r Runner, sessionID string, at time.Time) ([]string, error) {
	rows, err := r.QueryContext(ctx, `SELECT id, text FROM agent_notices
		WHERE session_id=? AND delivered_at IS NULL ORDER BY id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: held notices: %w", err)
	}
	var (
		ids   []int64
		texts []string
	)
	for rows.Next() {
		var id int64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			rows.Close()
			return nil, fmt.Errorf("sqlite: scan notice: %w", err)
		}
		ids, texts = append(ids, id), append(texts, text)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, err := r.ExecContext(ctx, `UPDATE agent_notices SET delivered_at=? WHERE id=?`, nano(at), id); err != nil {
			return nil, fmt.Errorf("sqlite: deliver notice: %w", err)
		}
	}
	return texts, nil
}

// CountHeldTx counts the session's held (undelivered) notices.
func (NoticeRepo) CountHeldTx(ctx context.Context, r Runner, sessionID string) (int, error) {
	var n int
	err := r.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_notices WHERE session_id=? AND delivered_at IS NULL`, sessionID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: count notices: %w", err)
	}
	return n, nil
}

// MoveTx gives a process another session (/clear keeps background
// processes: procs.Manager.MoveSession).
func (ProcessRepo) MoveTx(ctx context.Context, r Runner, id, sessionID string) error {
	res, err := r.ExecContext(ctx, `UPDATE processes SET session_id=? WHERE id=?`, sessionID, id)
	if err != nil {
		return fmt.Errorf("sqlite: move process %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MoveTx gives a monitor another session (procs.Manager.MoveSession).
func (MonitorRepo) MoveTx(ctx context.Context, r Runner, id, sessionID string) error {
	res, err := r.ExecContext(ctx, `UPDATE monitors SET session_id=? WHERE id=?`, sessionID, id)
	if err != nil {
		return fmt.Errorf("sqlite: move monitor %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
