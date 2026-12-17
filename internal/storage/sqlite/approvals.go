package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/permission"
)

func randHex24() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("sqlite: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

func unmarshalInto(raw string, dst any) error {
	if raw == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), dst)
}

// ApprovalRepo persists durable permission requests.
type ApprovalRepo struct{}

// InsertTx stores a new approval request.
func (ApprovalRepo) InsertTx(ctx context.Context, r Runner, p *permission.Request) error {
	defer tablesWrite(r, tableApprovals)()
	_, err := r.ExecContext(ctx, `INSERT INTO approvals
		(id, session_id, turn_id, tool, operation, resource, state, requested_by, resolved_by, resolution_note, created_at, updated_at, resolved_at, expires_at, input, call_id, summary)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.SessionID, p.TurnID, p.Tool, p.Operation, p.Resource, string(p.State),
		p.RequestedBy, p.ResolvedBy, p.ResolutionNote,
		nano(p.CreatedAt), nano(p.UpdatedAt), nullNano(p.ResolvedAt), nano(p.ExpiresAt),
		string(p.InputOrEmpty()), p.CallID, p.Summary)
	if err != nil {
		return fmt.Errorf("sqlite: insert approval %s: %w", p.ID, err)
	}
	return nil
}

// GetTx loads one approval.
func (ApprovalRepo) GetTx(ctx context.Context, r Runner, id string) (*permission.Request, error) {
	row := r.QueryRowContext(ctx, `SELECT id, session_id, turn_id, tool, operation, resource, state, requested_by, resolved_by, resolution_note, created_at, updated_at, resolved_at, expires_at, input, call_id, summary
		FROM approvals WHERE id=?`, id)
	return scanApproval(row)
}

// UpdateTx persists approval mutation (resolution).
func (ApprovalRepo) UpdateTx(ctx context.Context, r Runner, p *permission.Request) error {
	defer tablesWrite(r, tableApprovals)()
	res, err := r.ExecContext(ctx, `UPDATE approvals SET
		state=?, resolved_by=?, resolution_note=?, updated_at=?, resolved_at=?
		WHERE id=?`,
		string(p.State), p.ResolvedBy, p.ResolutionNote, nano(p.UpdatedAt), nullNano(p.ResolvedAt), p.ID)
	if err != nil {
		return fmt.Errorf("sqlite: update approval %s: %w", p.ID, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// PendingTx lists unresolved approvals.
func (ApprovalRepo) PendingTx(ctx context.Context, r Runner) ([]*permission.Request, error) {
	return scanApprovals(ctx, r, `SELECT id, session_id, turn_id, tool, operation, resource, state, requested_by, resolved_by, resolution_note, created_at, updated_at, resolved_at, expires_at, input, call_id, summary
		FROM approvals WHERE state='PENDING' ORDER BY created_at`)
}

// ListBySessionTx lists a session's approvals (optionally filtered by state).
//
// A session's list read through the pool is kept in memory until the
// next write of the table (PERF-DMN-03: the session sockets poll it).
func (ApprovalRepo) ListBySessionTx(ctx context.Context, r Runner, sessionID string, state string) ([]*permission.Request, error) {
	if sessionID == "" {
		return listApprovals(ctx, r, sessionID, state)
	}
	key := sessionID + "\x00" + state
	c, v, gen, ok := cachedList(r, tableApprovals, key)
	if ok {
		return cloneApprovals(v.([]*permission.Request)), nil
	}
	out, err := listApprovals(ctx, r, sessionID, state)
	if err == nil && c != nil {
		c.storeList(tableApprovals, key, len(out), cloneApprovals(out), gen)
	}
	return out, err
}

func cloneApprovals(in []*permission.Request) []*permission.Request {
	if in == nil {
		return nil
	}
	out := make([]*permission.Request, len(in))
	for i, p := range in {
		cp := *p
		cp.Input = slices.Clone(p.Input)
		if p.ResolvedAt != nil {
			t := *p.ResolvedAt
			cp.ResolvedAt = &t
		}
		out[i] = &cp
	}
	return out
}

func listApprovals(ctx context.Context, r Runner, sessionID string, state string) ([]*permission.Request, error) {
	q := `SELECT id, session_id, turn_id, tool, operation, resource, state, requested_by, resolved_by, resolution_note, created_at, updated_at, resolved_at, expires_at, input, call_id, summary
		FROM approvals WHERE session_id=?`
	args := []any{sessionID}
	if state != "" {
		q += ` AND state=?`
		args = append(args, state)
	}
	q += ` ORDER BY created_at DESC`
	return scanApprovals(ctx, r, q, args...)
}

// ExpireStaleTx transitions lapsed pending approvals to EXPIRED and
// returns them so callers can publish expiry events.
func (ApprovalRepo) ExpireStaleTx(ctx context.Context, r Runner) ([]*permission.Request, error) {
	repo := ApprovalRepo{}
	pending, err := repo.PendingTx(ctx, r)
	if err != nil {
		return nil, err
	}
	var expired []*permission.Request
	nowN := nano(now())
	for _, p := range pending {
		if p.ExpiresAt.UnixNano() <= nowN {
			if err := p.Resolve(permission.Expired, "system", "approval timeout"); err != nil {
				continue
			}
			if err := repo.UpdateTx(ctx, r, p); err != nil {
				return nil, err
			}
			expired = append(expired, p)
		}
	}
	return expired, nil
}

func scanApprovals(ctx context.Context, r Runner, q string, args ...any) ([]*permission.Request, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list approvals: %w", err)
	}
	defer rows.Close()
	var out []*permission.Request
	for rows.Next() {
		p, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanApproval(rs rowScanner) (*permission.Request, error) {
	var (
		p                     permission.Request
		state                 string
		created, updated, exp int64
		resolved              sql.NullInt64
		input                 string
	)
	err := rs.Scan(&p.ID, &p.SessionID, &p.TurnID, &p.Tool, &p.Operation, &p.Resource, &state,
		&p.RequestedBy, &p.ResolvedBy, &p.ResolutionNote, &created, &updated, &resolved, &exp,
		&input, &p.CallID, &p.Summary)
	p.Input = json.RawMessage(input)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan approval: %w", err)
	}
	p.State = permission.State(state)
	p.CreatedAt = fromNano(created)
	p.UpdatedAt = fromNano(updated)
	p.ExpiresAt = fromNano(exp)
	p.ResolvedAt = timeFromNullNano(resolved)
	return &p, nil
}

// AttachmentRepo persists client-session attachments.
type AttachmentRepo struct{}

// AttachTx stores an active attachment (one role per client per session:
// re-attaching replaces the previous role).
func (AttachmentRepo) AttachTx(ctx context.Context, r Runner, a *attachment.Attachment) error {
	defer tablesWrite(r, tableAttachments)()
	repo := AttachmentRepo{}
	if _, err := repo.DetachClientTx(ctx, r, a.SessionID, a.ClientID); err != nil {
		return err
	}
	_, err := r.ExecContext(ctx, `INSERT INTO attachments (id, session_id, client_id, role, attached_at, detached_at)
		VALUES(?,?,?,?,?,NULL)`, a.ID, a.SessionID, a.ClientID, string(a.Role), nano(a.AttachedAt))
	if err != nil {
		return fmt.Errorf("sqlite: attach %s: %w", a.ID, err)
	}
	return nil
}

// DetachClientTx deactivates all active attachments of the client on the
// session; returns whether any row changed.
func (AttachmentRepo) DetachClientTx(ctx context.Context, r Runner, sessionID, clientID string) (bool, error) {
	defer tablesWrite(r, tableAttachments)()
	res, err := r.ExecContext(ctx, `UPDATE attachments SET detached_at=? WHERE session_id=? AND client_id=? AND detached_at IS NULL`,
		nano(now()), sessionID, clientID)
	if err != nil {
		return false, fmt.Errorf("sqlite: detach %s/%s: %w", sessionID, clientID, err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ActiveBySessionTx lists the session's active attachments.
//
// A session's list read through the pool is kept in memory until the
// next write of the table (PERF-DMN-20): every request that needs an
// attachment (Server.authorize) reads it.
func (AttachmentRepo) ActiveBySessionTx(ctx context.Context, r Runner, sessionID string) ([]*attachment.Attachment, error) {
	c, v, gen, ok := cachedList(r, tableAttachments, sessionID)
	if ok {
		return cloneAttachments(v.([]*attachment.Attachment)), nil
	}
	out, err := scanAttachments(ctx, r, `SELECT id, session_id, client_id, role, attached_at, detached_at
		FROM attachments WHERE session_id=? AND detached_at IS NULL ORDER BY attached_at`, sessionID)
	if err == nil && c != nil {
		c.storeList(tableAttachments, sessionID, len(out), cloneAttachments(out), gen)
	}
	return out, err
}

func cloneAttachments(in []*attachment.Attachment) []*attachment.Attachment {
	if in == nil {
		return nil
	}
	out := make([]*attachment.Attachment, len(in))
	for i, a := range in {
		cp := *a
		if a.DetachedAt != nil {
			t := *a.DetachedAt
			cp.DetachedAt = &t
		}
		out[i] = &cp
	}
	return out
}

// ActiveByClientTx lists a client's active attachments across sessions.
func (AttachmentRepo) ActiveByClientTx(ctx context.Context, r Runner, clientID string) ([]*attachment.Attachment, error) {
	return scanAttachments(ctx, r, `SELECT id, session_id, client_id, role, attached_at, detached_at
		FROM attachments WHERE client_id=? AND detached_at IS NULL ORDER BY attached_at`, clientID)
}

func scanAttachments(ctx context.Context, r Runner, q string, args ...any) ([]*attachment.Attachment, error) {
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list attachments: %w", err)
	}
	defer rows.Close()
	var out []*attachment.Attachment
	for rows.Next() {
		var (
			a        attachment.Attachment
			role     string
			attached int64
			detached sql.NullInt64
		)
		if err := rows.Scan(&a.ID, &a.SessionID, &a.ClientID, &role, &attached, &detached); err != nil {
			return nil, err
		}
		a.Role = attachment.Role(role)
		a.AttachedAt = fromNano(attached)
		a.DetachedAt = timeFromNullNano(detached)
		out = append(out, &a)
	}
	return out, rows.Err()
}
