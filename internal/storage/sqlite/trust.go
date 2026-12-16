package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// TrustRecord is one workspace trust decision (migration 0005).
type TrustRecord struct {
	Path      string
	Trusted   bool
	DecidedBy string
	DecidedAt time.Time
}

// TrustRepo persists workspace trust decisions. Stateless.
type TrustRepo struct{}

// SetTx records (or replaces) the decision for a path.
func (TrustRepo) SetTx(ctx context.Context, r Runner, t *TrustRecord) error {
	if t.DecidedAt.IsZero() {
		t.DecidedAt = now()
	}
	trusted := 0
	if t.Trusted {
		trusted = 1
	}
	defer trustWrite(r)()
	_, err := r.ExecContext(ctx, `INSERT INTO workspace_trust (path, trusted, decided_by, decided_at) VALUES(?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET trusted=excluded.trusted, decided_by=excluded.decided_by, decided_at=excluded.decided_at`,
		t.Path, trusted, t.DecidedBy, nano(t.DecidedAt))
	if err != nil {
		return fmt.Errorf("sqlite: set trust %s: %w", t.Path, err)
	}
	return nil
}

// GetTx loads the decision recorded for exactly path. A read through the
// pool (DB.SQL()) is answered from the in-process copy of the table
// (rowcache.go, PERF-DMN-05): trust.Get asks once per folder up the
// tree, every policy evaluation.
func (TrustRepo) GetTx(ctx context.Context, r Runner, path string) (*TrustRecord, error) {
	if c, inTx := cachesOf(r); c != nil && !inTx {
		all, err := c.trustRecords(ctx, r)
		if err != nil {
			return nil, err
		}
		t, ok := all[path]
		if !ok {
			return nil, ErrNotFound
		}
		return &t, nil
	}
	var (
		t       TrustRecord
		trusted int
		at      int64
	)
	err := r.QueryRowContext(ctx, `SELECT path, trusted, decided_by, decided_at FROM workspace_trust WHERE path=?`, path).
		Scan(&t.Path, &trusted, &t.DecidedBy, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: get trust %s: %w", path, err)
	}
	t.Trusted = trusted != 0
	t.DecidedAt = fromNano(at)
	return &t, nil
}

// DeleteTx forgets the decision for exactly path.
func (TrustRepo) DeleteTx(ctx context.Context, r Runner, path string) error {
	defer trustWrite(r)()
	_, err := r.ExecContext(ctx, `DELETE FROM workspace_trust WHERE path=?`, path)
	if err != nil {
		return fmt.Errorf("sqlite: delete trust %s: %w", path, err)
	}
	return nil
}
