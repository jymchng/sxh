package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// SessionRepo persists session aggregates.
type SessionRepo struct{}

const sessionColumns = `id, name, workspace_path, status, current_turn_id, config, metadata, version, created_at, updated_at,
	kind, parent_session_id, parent_turn_id, parent_call_id, forked_from_turn_id`

// InsertTx stores a new session.
func (SessionRepo) InsertTx(ctx context.Context, r Runner, s *session.Session) error {
	cfg, err := s.MarshalConfig()
	if err != nil {
		return fmt.Errorf("sqlite: session config %s: %w", s.ID, err)
	}
	meta, _ := marshalJSONMap(s.Metadata)
	kind := s.Kind
	if kind == "" {
		kind = session.KindPrimary
	}
	defer sessionWrite(r, s.ID)()
	_, err = r.ExecContext(ctx, `INSERT INTO sessions (`+sessionColumns+`)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.ID, s.Name, s.WorkspacePath, string(s.Status), s.CurrentTurnID, cfg, meta, s.Version,
		nano(s.CreatedAt), nano(s.UpdatedAt),
		string(kind), s.ParentSessionID, s.ParentTurnID, s.ParentCallID, s.ForkedFromTurnID)
	if err != nil {
		return fmt.Errorf("sqlite: insert session %s: %w", s.ID, err)
	}
	return nil
}

// GetTx loads one session. A read through the pool (DB.SQL()) is
// answered from the in-process cache when it can be (rowcache.go); a read
// inside a transaction reads the database.
func (SessionRepo) GetTx(ctx context.Context, r Runner, id string) (*session.Session, error) {
	c, inTx := cachesOf(r)
	if c == nil || inTx {
		return getSession(ctx, r, id)
	}
	s, gen := c.cachedSession(id)
	if s != nil {
		return s, nil
	}
	s, err := getSession(ctx, r, id)
	if err == nil {
		c.storeSession(s, gen)
	}
	return s, err
}

func getSession(ctx context.Context, r Runner, id string) (*session.Session, error) {
	row := r.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id)
	return scanSession(row)
}

// SessionFilter narrows ListFilteredTx. Zero values do not filter.
type SessionFilter struct {
	Statuses        []string
	Kind            string
	ParentSessionID string
	WorkspacePath   string
	Limit           int
}

// ListTx returns sessions ordered by most recent activity.
func (repo SessionRepo) ListTx(ctx context.Context, r Runner, statuses []string, limit int) ([]*session.Session, error) {
	return repo.ListFilteredTx(ctx, r, SessionFilter{Statuses: statuses, Limit: limit})
}

// ListFilteredTx returns sessions matching f, ordered by most recent
// activity.
//
// A short list read through the pool is kept in memory until the next
// write of a session (PERF-DMN-03: the stall check lists the active
// sessions every few seconds).
func (SessionRepo) ListFilteredTx(ctx context.Context, r Runner, f SessionFilter) ([]*session.Session, error) {
	key := fmt.Sprintf("%q\x00%s\x00%s\x00%s\x00%d", f.Statuses, f.Kind, f.ParentSessionID, f.WorkspacePath, f.Limit)
	c, v, gen, ok := cachedList(r, tableSessions, key)
	if ok {
		return cloneSessions(v.([]*session.Session)), nil
	}
	out, err := listSessions(ctx, r, f)
	if err == nil && c != nil {
		c.storeList(tableSessions, key, len(out), cloneSessions(out), gen)
	}
	return out, err
}

func cloneSessions(in []*session.Session) []*session.Session {
	if in == nil {
		return nil
	}
	out := make([]*session.Session, len(in))
	for i, s := range in {
		out[i] = cloneSession(s)
	}
	return out
}

func listSessions(ctx context.Context, r Runner, f SessionFilter) ([]*session.Session, error) {
	q := `SELECT ` + sessionColumns + ` FROM sessions`
	var where []string
	args := []any{}
	if len(f.Statuses) > 0 {
		where = append(where, `status IN (?`+strings.Repeat(",?", len(f.Statuses)-1)+`)`)
		for _, st := range f.Statuses {
			args = append(args, st)
		}
	}
	if f.Kind != "" {
		where = append(where, `kind = ?`)
		args = append(args, f.Kind)
	}
	if f.ParentSessionID != "" {
		where = append(where, `parent_session_id = ?`)
		args = append(args, f.ParentSessionID)
	}
	if f.WorkspacePath != "" {
		where = append(where, `workspace_path = ?`)
		args = append(args, f.WorkspacePath)
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	q += ` ORDER BY updated_at DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list sessions: %w", err)
	}
	defer rows.Close()
	var out []*session.Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpdateTx persists a full session row guarded by optimistic concurrency:
// the UPDATE matches only when the stored version equals s.Version-1 (the
// version the caller transitioned from). ErrConflict signals a lost race.
// Lineage columns are immutable and never updated.
func (SessionRepo) UpdateTx(ctx context.Context, r Runner, s *session.Session) error {
	cfg, err := s.MarshalConfig()
	if err != nil {
		return err
	}
	meta, _ := marshalJSONMap(s.Metadata)
	defer sessionWrite(r, s.ID)()
	res, err := r.ExecContext(ctx, `UPDATE sessions SET
		name=?, workspace_path=?, status=?, current_turn_id=?, config=?, metadata=?, version=?, updated_at=?
		WHERE id=? AND version=?`,
		s.Name, s.WorkspacePath, string(s.Status), s.CurrentTurnID, cfg, meta, s.Version,
		nano(s.UpdatedAt), s.ID, s.Version-1)
	if err != nil {
		return fmt.Errorf("sqlite: update session %s: %w", s.ID, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("sqlite: session %s update: %w", s.ID, ErrConflict)
	}
	return nil
}

// DeleteTx removes an archived session; the FK constraints keep history
// tables consistent (cascade is deliberately NOT enabled: callers must
// clean dependent rows explicitly).
func (SessionRepo) DeleteTx(ctx context.Context, r Runner, id string) error {
	defer sessionWrite(r, id)()
	// The session's approvals, interactions, attachments and schedules
	// go with it (ON DELETE CASCADE, or deleted in the same transaction).
	defer tablesWrite(r, tableApprovals, tableInteractions, tableAttachments)()
	defer scheduleWrite(r)()
	defer historyChange(r)()
	res, err := r.ExecContext(ctx, `DELETE FROM sessions WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("sqlite: delete session %s: %w", id, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CountByStatusTx returns session counts grouped by status.
func (SessionRepo) CountByStatusTx(ctx context.Context, r Runner) (map[string]int64, error) {
	rows, err := r.QueryContext(ctx, `SELECT status, COUNT(*) FROM sessions GROUP BY status`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: count sessions: %w", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var st string
		var n int64
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}

type rowScanner interface{ Scan(dest ...any) error }

func scanSession(rs rowScanner) (*session.Session, error) {
	var (
		s                    session.Session
		status, cfg, meta    string
		createdAt, updatedAt int64
		kind                 string
	)
	err := rs.Scan(&s.ID, &s.Name, &s.WorkspacePath, &status, &s.CurrentTurnID, &cfg, &meta, &s.Version, &createdAt, &updatedAt,
		&kind, &s.ParentSessionID, &s.ParentTurnID, &s.ParentCallID, &s.ForkedFromTurnID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan session: %w", err)
	}
	s.Status = session.Status(status)
	s.Kind = session.Kind(kind)
	s.Config = unmarshalJSONMap(cfg)
	s.Metadata = unmarshalJSONMap(meta)
	s.CreatedAt = fromNano(createdAt)
	s.UpdatedAt = fromNano(updatedAt)
	return &s, nil
}

func marshalJSONMap(m map[string]string) (string, error) {
	if m == nil {
		return "{}", nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalJSONMap(raw string) map[string]string {
	out := map[string]string{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}
