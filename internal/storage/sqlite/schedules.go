package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/scheduler"
)

// ScheduleRepo persists schedules (migration 0012).
type ScheduleRepo struct{}

const scheduleCols = `id, session_id, prompt, kind, cron, interval_ms, next_run_at, enabled, created_by, expires_at,
	max_runs, run_count, skipped_count, last_run_at, last_turn_id, end_reason, end_detail, version,
	created_at, updated_at, ended_at`

// InsertTx stores a new schedule.
func (ScheduleRepo) InsertTx(ctx context.Context, r Runner, s *scheduler.Schedule) error {
	if s.Version <= 0 {
		s.Version = 1
	}
	defer scheduleWrite(r)()
	_, err := r.ExecContext(ctx, `INSERT INTO schedules (`+scheduleCols+`)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.ID, s.SessionID, s.Prompt, s.Kind, s.Cron, s.IntervalMS, nullNano(s.NextRunAt), procBoolInt(s.Enabled), s.CreatedBy,
		nullNano(s.ExpiresAt), s.MaxRuns, s.RunCount, s.SkippedCount, nullNano(s.LastRunAt), s.LastTurnID,
		s.EndReason, s.EndDetail, s.Version, nano(s.CreatedAt), nano(s.UpdatedAt), nullNano(s.EndedAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert schedule %s: %w", s.ID, err)
	}
	return nil
}

// UpdateTx persists the mutable schedule fields as a compare-and-swap on
// s.Version: ErrConflict when the row changed since it was read,
// ErrNotFound when it is gone. On success s.Version is incremented.
func (ScheduleRepo) UpdateTx(ctx context.Context, r Runner, s *scheduler.Schedule) error {
	defer scheduleWrite(r)()
	res, err := r.ExecContext(ctx, `UPDATE schedules SET
		prompt=?, next_run_at=?, enabled=?, expires_at=?, max_runs=?, run_count=?, skipped_count=?, last_run_at=?,
		last_turn_id=?, end_reason=?, end_detail=?, version=version+1, updated_at=?, ended_at=?
		WHERE id=? AND version=?`,
		s.Prompt, nullNano(s.NextRunAt), procBoolInt(s.Enabled), nullNano(s.ExpiresAt), s.MaxRuns, s.RunCount, s.SkippedCount,
		nullNano(s.LastRunAt), s.LastTurnID, s.EndReason, s.EndDetail, nano(s.UpdatedAt), nullNano(s.EndedAt),
		s.ID, s.Version)
	if err != nil {
		return fmt.Errorf("sqlite: update schedule %s: %w", s.ID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var one int
		if err := r.QueryRowContext(ctx, `SELECT 1 FROM schedules WHERE id=?`, s.ID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return ErrConflict
	}
	s.Version++
	return nil
}

// DeleteTx removes a schedule; ErrNotFound when it does not exist.
func (ScheduleRepo) DeleteTx(ctx context.Context, r Runner, id string) error {
	defer scheduleWrite(r)()
	res, err := r.ExecContext(ctx, `DELETE FROM schedules WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("sqlite: delete schedule %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetTx loads one schedule.
func (ScheduleRepo) GetTx(ctx context.Context, r Runner, id string) (*scheduler.Schedule, error) {
	return scanSchedule(r.QueryRowContext(ctx, `SELECT `+scheduleCols+` FROM schedules WHERE id=?`, id))
}

// ListTx lists schedules oldest first; an empty sessionID lists every
// session.
func (ScheduleRepo) ListTx(ctx context.Context, r Runner, sessionID string) ([]*scheduler.Schedule, error) {
	q := `SELECT ` + scheduleCols + ` FROM schedules`
	var args []any
	if sessionID != "" {
		q += ` WHERE session_id=?`
		args = append(args, sessionID)
	}
	return scanSchedules(ctx, r, q+` ORDER BY created_at, rowid`, args...)
}

// DueTx lists the live schedules needing attention at now: enabled with
// next_run_at <= now, or past their expiry. Most overdue first.
//
// Through the pool (DB.SQL()) the earliest such time is kept in memory
// and dropped by every schedule write (rowcache.go), so the scheduler's
// tick, every second, reads nothing while no schedule is due
// (PERF-DMN-03: an idle daemon does not query its database).
func (ScheduleRepo) DueTx(ctx context.Context, r Runner, now time.Time) ([]*scheduler.Schedule, error) {
	n := nano(now)
	c, inTx := cachesOf(r)
	if c == nil || inTx {
		return dueSchedules(ctx, r, n)
	}
	c.mu.Lock()
	known, next, gen := c.schedKnown, c.schedNext, c.gen
	c.mu.Unlock()
	if known && n < next {
		return []*scheduler.Schedule{}, nil
	}
	var first, expiry sql.NullInt64
	if err := r.QueryRowContext(ctx, `SELECT MIN(CASE WHEN enabled=1 THEN next_run_at END), MIN(expires_at)
		FROM schedules WHERE end_reason=''`).Scan(&first, &expiry); err != nil {
		return nil, fmt.Errorf("sqlite: next schedule: %w", err)
	}
	next = math.MaxInt64
	if first.Valid {
		next = first.Int64
	}
	if expiry.Valid && expiry.Int64 < next {
		next = expiry.Int64
	}
	c.mu.Lock()
	if c.gen == gen && c.schedWriters == 0 {
		c.schedKnown, c.schedNext = true, next
	}
	c.mu.Unlock()
	if n < next {
		return []*scheduler.Schedule{}, nil
	}
	return dueSchedules(ctx, r, n)
}

func dueSchedules(ctx context.Context, r Runner, n int64) ([]*scheduler.Schedule, error) {
	return scanSchedules(ctx, r, `SELECT `+scheduleCols+` FROM schedules
		WHERE end_reason='' AND ((enabled=1 AND next_run_at IS NOT NULL AND next_run_at<=?) OR (expires_at IS NOT NULL AND expires_at<=?))
		ORDER BY COALESCE(next_run_at, expires_at), rowid LIMIT 500`, n, n)
}

// PruneEndedTx deletes ended schedules that ended before cutoff.
//
// It is not marked as a write of the cached rows (scheduleWrite): an
// ended schedule is in no cached value (the due cache, schedNext, covers
// live schedules only: no end_reason), and the mark changed RowsGen,
// which keys every session's request preview and context report
// (PERF-DMN-10), so the scheduler's first tick and its hourly prune
// made every session build them again for nothing.
func (ScheduleRepo) PruneEndedTx(ctx context.Context, r Runner, cutoff time.Time) (int, error) {
	res, err := r.ExecContext(ctx, `DELETE FROM schedules WHERE end_reason<>'' AND ended_at IS NOT NULL AND ended_at<?`, nano(cutoff))
	if err != nil {
		return 0, fmt.Errorf("sqlite: prune schedules: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func scanSchedule(row rowScanner) (*scheduler.Schedule, error) {
	var (
		s                         scheduler.Schedule
		enabled                   int
		next, expires, last, ende sql.NullInt64
		created, updated          int64
	)
	err := row.Scan(&s.ID, &s.SessionID, &s.Prompt, &s.Kind, &s.Cron, &s.IntervalMS, &next, &enabled, &s.CreatedBy, &expires,
		&s.MaxRuns, &s.RunCount, &s.SkippedCount, &last, &s.LastTurnID, &s.EndReason, &s.EndDetail, &s.Version,
		&created, &updated, &ende)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan schedule: %w", err)
	}
	s.Enabled = enabled != 0
	s.NextRunAt, s.ExpiresAt, s.LastRunAt, s.EndedAt = timeFromNullNano(next), timeFromNullNano(expires), timeFromNullNano(last), timeFromNullNano(ende)
	s.CreatedAt, s.UpdatedAt = fromNano(created), fromNano(updated)
	return &s, nil
}

func scanSchedules(ctx context.Context, r Runner, q string, args ...any) ([]*scheduler.Schedule, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: query schedules: %w", err)
	}
	defer rows.Close()
	out := []*scheduler.Schedule{}
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GoalRepo persists session goals (migration 0012).
type GoalRepo struct{}

// PutTx inserts or replaces the session's goal.
func (GoalRepo) PutTx(ctx context.Context, r Runner, g *goals.Goal) error {
	deferral := ""
	if g.State != nil {
		b, err := json.Marshal(g.State)
		if err != nil {
			return fmt.Errorf("sqlite: put goal %s: %w", g.SessionID, err)
		}
		deferral = string(b)
	}
	_, err := r.ExecContext(ctx, `INSERT INTO goals
		(session_id, condition, max_iterations, iterations, evaluations, set_by, last_reason, last_turn_id, set_at, updated_at,
		 paused_at, paused_reason, paused_by, deferral)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET
			condition=excluded.condition, max_iterations=excluded.max_iterations, iterations=excluded.iterations,
			evaluations=excluded.evaluations, set_by=excluded.set_by, last_reason=excluded.last_reason,
			last_turn_id=excluded.last_turn_id, set_at=excluded.set_at, updated_at=excluded.updated_at,
			paused_at=excluded.paused_at, paused_reason=excluded.paused_reason, paused_by=excluded.paused_by,
			deferral=excluded.deferral,
			version=goals.version+1`,
		g.SessionID, g.Condition, g.MaxIterations, g.Iterations, g.Evaluations, g.SetBy, g.LastReason, g.PendingTurnID,
		nano(g.SetAt), nano(g.UpdatedAt), pausedNano(g.PausedAt), g.PausedReason, g.PausedBy, deferral)
	if err != nil {
		return fmt.Errorf("sqlite: put goal %s: %w", g.SessionID, err)
	}
	return nil
}

// GetTx loads the session's goal.
func (GoalRepo) GetTx(ctx context.Context, r Runner, sessionID string) (*goals.Goal, error) {
	return scanGoal(r.QueryRowContext(ctx, `SELECT `+goalColumns+` FROM goals WHERE session_id=?`, sessionID))
}

const goalColumns = `session_id, condition, max_iterations, iterations, evaluations, set_by,
		last_reason, last_turn_id, set_at, updated_at, paused_at, paused_reason, paused_by, deferral`

func scanGoal(row interface{ Scan(...any) error }) (*goals.Goal, error) {
	var (
		g            goals.Goal
		set, updated int64
		paused       int64
		deferral     string
	)
	err := row.Scan(&g.SessionID, &g.Condition, &g.MaxIterations, &g.Iterations, &g.Evaluations, &g.SetBy,
		&g.LastReason, &g.PendingTurnID, &set, &updated, &paused, &g.PausedReason, &g.PausedBy, &deferral)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan goal: %w", err)
	}
	g.SetAt, g.UpdatedAt = fromNano(set), fromNano(updated)
	if paused != 0 {
		t := fromNano(paused)
		g.PausedAt = &t
	}
	if deferral != "" {
		var st goals.DeferralState
		if json.Unmarshal([]byte(deferral), &st) == nil {
			g.State = &st
		}
	}
	return &g, nil
}

// ListDeferredTx lists the goals that keep deferral state (the goals a
// started daemon arms check-ins for).
func (GoalRepo) ListDeferredTx(ctx context.Context, r Runner) ([]*goals.Goal, error) {
	rows, err := r.QueryContext(ctx, `SELECT `+goalColumns+` FROM goals WHERE deferral <> '' ORDER BY session_id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list deferred goals: %w", err)
	}
	defer rows.Close()
	var out []*goals.Goal
	for rows.Next() {
		g, err := scanGoal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// pausedNano stores a paused goal's time (0 = not paused).
func pausedNano(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return nano(*t)
}

// DeleteTx removes the session's goal (no error when absent).
func (GoalRepo) DeleteTx(ctx context.Context, r Runner, sessionID string) error {
	if _, err := r.ExecContext(ctx, `DELETE FROM goals WHERE session_id=?`, sessionID); err != nil {
		return fmt.Errorf("sqlite: delete goal %s: %w", sessionID, err)
	}
	return nil
}
