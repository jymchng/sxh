package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/domain/worker"
)

// ErrLeaseHeld is returned when another live worker owns the execution.
var ErrLeaseHeld = errors.New("storage: lease held by another worker")

// WorkerRepo persists worker records.
type WorkerRepo struct{}

// UpsertTx stores or refreshes a worker row.
func (WorkerRepo) UpsertTx(ctx context.Context, r Runner, w *worker.Worker) error {
	meta, _ := marshalJSONMap(w.Metadata)
	_, err := r.ExecContext(ctx, `INSERT INTO workers
		(id, type, status, current_execution, last_heartbeat, last_error, metadata, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			type=excluded.type, status=excluded.status, current_execution=excluded.current_execution,
			last_heartbeat=excluded.last_heartbeat, last_error=excluded.last_error,
			metadata=excluded.metadata, updated_at=excluded.updated_at`,
		w.ID, w.Type, string(w.Status), w.CurrentExecution, nullNano(w.LastHeartbeat),
		w.LastError, meta, nano(w.CreatedAt), nano(w.UpdatedAt))
	if err != nil {
		return fmt.Errorf("sqlite: upsert worker %s: %w", w.ID, err)
	}
	return nil
}

// GetTx loads one worker.
func (WorkerRepo) GetTx(ctx context.Context, r Runner, id string) (*worker.Worker, error) {
	row := r.QueryRowContext(ctx, `SELECT id, type, status, current_execution, last_heartbeat, last_error, metadata, created_at, updated_at
		FROM workers WHERE id=?`, id)
	return scanWorker(row)
}

// ListTx returns workers ordered by creation.
func (WorkerRepo) ListTx(ctx context.Context, r Runner) ([]*worker.Worker, error) {
	rows, err := r.QueryContext(ctx, `SELECT id, type, status, current_execution, last_heartbeat, last_error, metadata, created_at, updated_at
		FROM workers ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list workers: %w", err)
	}
	defer rows.Close()
	var out []*worker.Worker
	for rows.Next() {
		w, err := scanWorker(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// BusyTx returns workers currently holding an execution (recovery input).
func (WorkerRepo) BusyTx(ctx context.Context, r Runner) ([]*worker.Worker, error) {
	rows, err := r.QueryContext(ctx, `SELECT id, type, status, current_execution, last_heartbeat, last_error, metadata, created_at, updated_at
		FROM workers WHERE status='BUSY'`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: busy workers: %w", err)
	}
	defer rows.Close()
	var out []*worker.Worker
	for rows.Next() {
		w, err := scanWorker(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func scanWorker(rs rowScanner) (*worker.Worker, error) {
	var (
		w                worker.Worker
		status           string
		meta             string
		heartbeat        sql.NullInt64
		created, updated int64
	)
	err := rs.Scan(&w.ID, &w.Type, &status, &w.CurrentExecution, &heartbeat, &w.LastError, &meta, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan worker: %w", err)
	}
	w.Status = worker.Status(status)
	w.LastHeartbeat = timeFromNullNano(heartbeat)
	w.CreatedAt = fromNano(created)
	w.UpdatedAt = fromNano(updated)
	_ = unmarshalInto(meta, &w.Metadata)
	return &w, nil
}

// LeaseRepo manages worker leases with monotonically increasing fencing
// tokens. Acquisition and fencing-token increments are transactional.
type LeaseRepo struct{}

// AcquireTx acquires (or takes over an expired lease for) an execution
// inside the caller's transaction and returns the new fencing token.
// Renewal by the same worker also increments the token: every
// authoritative write must carry the token observed at write time, so any
// interleaved takeover invalidates older workers deterministically.
func (LeaseRepo) AcquireTx(ctx context.Context, r Runner, executionID, workerID string, ttl time.Duration) (int64, error) {
	nowN := nano(now())
	var curWorker string
	var expires, token int64
	err := r.QueryRowContext(ctx, `SELECT worker_id, expires_at, fencing_token FROM worker_leases WHERE execution_id=?`, executionID).
		Scan(&curWorker, &expires, &token)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		token = 1
		_, err = r.ExecContext(ctx, `INSERT INTO worker_leases
			(id, execution_id, worker_id, fencing_token, expires_at, heartbeat_at, created_at)
			VALUES(?,?,?,?,?,?,?)`,
			newLeaseID(), executionID, workerID, token, nowN+ttl.Nanoseconds(), nowN, nowN)
		if err != nil {
			return 0, fmt.Errorf("sqlite: insert lease %s: %w", executionID, err)
		}
	case err != nil:
		return 0, fmt.Errorf("sqlite: read lease %s: %w", executionID, err)
	default:
		if curWorker != workerID && expires > nowN {
			return 0, fmt.Errorf("sqlite: acquire lease %s: %w", executionID, ErrLeaseHeld)
		}
		token++
		if _, err := r.ExecContext(ctx, `UPDATE worker_leases
			SET worker_id=?, fencing_token=?, expires_at=?, heartbeat_at=?
			WHERE execution_id=?`,
			workerID, token, nowN+ttl.Nanoseconds(), nowN, executionID); err != nil {
			return 0, fmt.Errorf("sqlite: update lease %s: %w", executionID, err)
		}
	}
	return token, nil
}

// ValidTx reports whether the (execution, token) pair matches the current
// unexpired lease. Expired or superseded tokens must never mutate
// authoritative state.
func (LeaseRepo) ValidTx(ctx context.Context, r Runner, executionID string, token int64) (bool, error) {
	var curWorker string
	var expires, curToken int64
	err := r.QueryRowContext(ctx, `SELECT worker_id, expires_at, fencing_token FROM worker_leases WHERE execution_id=?`, executionID).
		Scan(&curWorker, &expires, &curToken)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sqlite: validate lease %s: %w", executionID, err)
	}
	return curToken == token && expires > nano(now()), nil
}

// RenewTx extends a valid lease and refreshes its heartbeat.
func (LeaseRepo) RenewTx(ctx context.Context, r Runner, executionID string, token int64, ttl time.Duration) (bool, error) {
	repo := LeaseRepo{}
	ok, err := repo.ValidTx(ctx, r, executionID, token)
	if err != nil || !ok {
		return false, err
	}
	if _, err := r.ExecContext(ctx, `UPDATE worker_leases SET expires_at=?, heartbeat_at=? WHERE execution_id=? AND fencing_token=?`,
		nano(now().Add(ttl)), nano(now()), executionID, token); err != nil {
		return false, fmt.Errorf("sqlite: renew lease %s: %w", executionID, err)
	}
	return true, nil
}

// ReleaseTx removes the lease when the caller still owns it.
func (LeaseRepo) ReleaseTx(ctx context.Context, r Runner, executionID string, token int64) (bool, error) {
	res, err := r.ExecContext(ctx, `DELETE FROM worker_leases WHERE execution_id=? AND fencing_token=?`, executionID, token)
	if err != nil {
		return false, fmt.Errorf("sqlite: release lease %s: %w", executionID, err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// DropTx deletes the lease of an execution whatever its token. Recovery
// uses it for an execution a dead daemon held (a resumed turn): the
// database lock guarantees no live process owns it.
func (LeaseRepo) DropTx(ctx context.Context, r Runner, executionID string) error {
	if _, err := r.ExecContext(ctx, `DELETE FROM worker_leases WHERE execution_id=?`, executionID); err != nil {
		return fmt.Errorf("sqlite: drop lease %s: %w", executionID, err)
	}
	return nil
}

// ExpiredTx lists executions whose leases have lapsed (recovery input).
func (LeaseRepo) ExpiredTx(ctx context.Context, r Runner) ([]string, error) {
	rows, err := r.QueryContext(ctx, `SELECT execution_id FROM worker_leases WHERE expires_at <= ?`, nano(now()))
	if err != nil {
		return nil, fmt.Errorf("sqlite: expired leases: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CountTx returns the number of live leases.
func (LeaseRepo) CountTx(ctx context.Context, r Runner) (int64, error) {
	var n int64
	err := r.QueryRowContext(ctx, `SELECT COUNT(*) FROM worker_leases WHERE expires_at > ?`, nano(now())).Scan(&n)
	return n, err
}

func newLeaseID() string { return "lse_" + randHex24() }
