package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ClientPref is one per-principal client preference document
// (migration 0017).
type ClientPref struct {
	Principal string
	Key       string
	Value     string // JSON
	Revision  int64
	UpdatedAt time.Time
	UpdatedBy string // client id of the last writer
}

// ErrRevisionMismatch is returned by PrefsRepo.SetTx when the stored
// revision is not the expected one.
var ErrRevisionMismatch = errors.New("sqlite: revision mismatch")

// PrefsRepo persists client preference documents. Stateless.
type PrefsRepo struct{}

// GetTx loads a document (ErrNotFound when none was written).
func (PrefsRepo) GetTx(ctx context.Context, r Runner, principal, key string) (*ClientPref, error) {
	p := ClientPref{Principal: principal, Key: key}
	var at int64
	err := r.QueryRowContext(ctx, `SELECT value, revision, updated_at, updated_by FROM client_prefs WHERE principal=? AND key=?`,
		principal, key).Scan(&p.Value, &p.Revision, &at, &p.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: get prefs %s/%s: %w", principal, key, err)
	}
	p.UpdatedAt = fromNano(at)
	return &p, nil
}

// SetTx writes a document and bumps its revision. expected < 0 writes
// unconditionally; otherwise the stored revision (0 when absent) must
// equal expected, or ErrRevisionMismatch is returned with the current
// document (nil when absent).
func (repo PrefsRepo) SetTx(ctx context.Context, r Runner, p *ClientPref, expected int64) (*ClientPref, error) {
	cur, err := repo.GetTx(ctx, r, p.Principal, p.Key)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	rev := int64(0)
	if cur != nil {
		rev = cur.Revision
	}
	if expected >= 0 && expected != rev {
		return cur, ErrRevisionMismatch
	}
	p.Revision = rev + 1
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = now()
	}
	_, err = r.ExecContext(ctx, `INSERT INTO client_prefs (principal, key, value, revision, updated_at, updated_by) VALUES(?,?,?,?,?,?)
		ON CONFLICT(principal, key) DO UPDATE SET value=excluded.value, revision=excluded.revision,
		updated_at=excluded.updated_at, updated_by=excluded.updated_by`,
		p.Principal, p.Key, p.Value, p.Revision, nano(p.UpdatedAt), p.UpdatedBy)
	if err != nil {
		return nil, fmt.Errorf("sqlite: set prefs %s/%s: %w", p.Principal, p.Key, err)
	}
	return p, nil
}
