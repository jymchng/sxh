package application

import (
	"context"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// deleteStopWait bounds how long session.delete waits for the turns of
// the subagent descendants it stopped to end before it refuses.
var deleteStopWait = 5 * time.Second

// SessionDeleteTree deletes an archived session together with its
// subagent descendants (sessions of kind subagent reached through
// parent_session_id, at any depth), as Claude Code removes a background
// session with the subagents that run inside it (HUB-12). The order is
// safe:
//
//  1. the session must be ARCHIVED (as before; ErrConflict otherwise),
//     and the calling client (clientID, "" for none) must not be
//     attached to one of its descendants: a client never deletes the
//     session it is attached to (ErrConflict);
//  2. every descendant that is still open is stopped: its agent run is
//     cancelled and it is terminated (session.terminate semantics:
//     queued turns cancelled, the running turn asked to stop, the
//     session COMPLETED), which also closes its own descendants;
//  3. the call waits (up to deleteStopWait) until no turn of the tree
//     is still executing, and refuses with ErrConflict if one is, so no
//     execution writes into rows that are gone;
//  4. all rows of the tree are deleted in one transaction, deepest
//     sessions first, the session itself last.
//
// It returns the deleted ids, the session first, then its descendants
// (breadth first). Forks are independent sessions and are not deleted.
// Claude Code's `claude rm` likewise kills the job (its in-process
// subagents with it) and refuses to remove anything when the kill is not
// confirmed ("kill unconfirmed").
func (s *Services) SessionDeleteTree(ctx context.Context, id, clientID string) ([]string, error) {
	sess, err := s.SessionGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if sess.Status != session.Archived {
		return nil, fmt.Errorf("%w: only archived sessions can be deleted", ErrConflict)
	}
	kids, err := s.subagentDescendants(ctx, id)
	if err != nil {
		return nil, err
	}
	if clientID != "" {
		for _, k := range kids {
			active, err := s.repos.Attachments.ActiveBySessionTx(ctx, s.db.SQL(), k.ID)
			if err != nil {
				return nil, err
			}
			for _, a := range active {
				if a.ClientID == clientID {
					return nil, fmt.Errorf("%w: subagent session %s of %s is the session you are attached to", ErrConflict, k.ID, id)
				}
			}
		}
	}
	for _, k := range kids {
		if k.Status == session.Archived || k.Status == session.Completed || k.Status == session.Failed {
			continue
		}
		if m := s.Agents(); m != nil {
			_, _, _ = m.Cancel(ctx, k.ID) // recorded as a human stop
		}
		if _, err := s.SessionTerminate(ctx, k.ID, ""); err != nil {
			return nil, fmt.Errorf("%w: subagent session %s could not be stopped: %v", ErrConflict, k.ID, err)
		}
	}
	ids := make([]string, 0, len(kids)+1)
	ids = append(ids, id)
	for _, k := range kids {
		ids = append(ids, k.ID)
	}
	if err := s.waitTreeIdle(ctx, ids); err != nil {
		return nil, err
	}
	deleted := append([]*session.Session{sess}, kids...)
	var logs []string
	mgr := ProcsOf(s)
	if mgr != nil {
		for _, id := range ids {
			logs = append(logs, mgr.SessionLogs(ctx, id)...)
		}
	}
	err = s.db.WithTx(ctx, func(tx *sqlTx) error {
		for i := len(ids) - 1; i >= 0; i-- {
			if err := s.deleteSessionRowsTx(ctx, tx, ids[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if mgr != nil {
		mgr.RemoveLogs(logs)
	}
	for _, id := range ids {
		s.dropSessionState(id)
	}
	s.notifySessionsDeleted(ctx, deleted)
	return ids, nil
}

// SessionDeleteObserver is told about a session whose rows were just
// deleted (session.delete), so the files kept for it outside the
// database can go too. It runs after the transaction committed and
// cannot refuse; sess is the session as it was.
type SessionDeleteObserver func(ctx context.Context, sess *session.Session)

// RegisterSessionDeleteObserver adds an observer of deleted sessions.
// Call it from Module.Init.
func (s *Services) RegisterSessionDeleteObserver(o SessionDeleteObserver) {
	if o == nil {
		return
	}
	s.ext.mu.Lock()
	s.ext.deleteObs = append(s.ext.deleteObs, o)
	s.ext.mu.Unlock()
}

func (s *Services) notifySessionsDeleted(ctx context.Context, list []*session.Session) {
	s.ext.mu.RLock()
	obs := append([]SessionDeleteObserver(nil), s.ext.deleteObs...)
	s.ext.mu.RUnlock()
	for _, sess := range list {
		for _, o := range obs {
			o(ctx, sess)
		}
	}
}

// subagentDescendants lists the subagent sessions below id, breadth
// first, every status included.
func (s *Services) subagentDescendants(ctx context.Context, id string) ([]*session.Session, error) {
	var out []*session.Session
	seen := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		kids, err := s.repos.Sessions.ListFilteredTx(ctx, s.db.SQL(), sqlite.SessionFilter{ParentSessionID: parent, Kind: string(session.KindSubagent)})
		if err != nil {
			return nil, err
		}
		for _, k := range kids {
			if seen[k.ID] {
				continue
			}
			seen[k.ID] = true
			out = append(out, k)
			queue = append(queue, k.ID)
		}
	}
	return out, nil
}

// waitTreeIdle waits until no turn of the given sessions is executing or
// queued in the worker pool.
func (s *Services) waitTreeIdle(ctx context.Context, ids []string) error {
	deadline := time.Now().Add(deleteStopWait)
	for {
		busy := ""
		for _, sid := range ids {
			rows, err := s.db.SQL().QueryContext(ctx, `SELECT id FROM turns WHERE session_id=?`, sid)
			if err != nil {
				return err
			}
			var turns []string
			for rows.Next() {
				var t string
				if err := rows.Scan(&t); err != nil {
					_ = rows.Close()
					return err
				}
				turns = append(turns, t)
			}
			_ = rows.Close()
			for _, t := range turns {
				if s.workers != nil && (s.workers.Running(t) || s.workers.Queued(t)) {
					busy = sid
					break
				}
			}
			if busy != "" {
				break
			}
		}
		if busy == "" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%w: a turn of session %s is still stopping; try again", ErrConflict, busy)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// deleteSessionRowsTx deletes one session and its dependent rows.
func (s *Services) deleteSessionRowsTx(ctx context.Context, tx *sqlTx, id string) error {
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{"DELETE FROM conversation_items WHERE session_id=?", []any{id}},
		{"DELETE FROM turns WHERE session_id=?", []any{id}},
		{"DELETE FROM attachments WHERE session_id=?", []any{id}},
		{"DELETE FROM approvals WHERE session_id=?", []any{id}},
		{"DELETE FROM checkpoints WHERE session_id=?", []any{id}},
		{"DELETE FROM artifacts WHERE session_id=?", []any{id}},
		{"DELETE FROM outbox WHERE session_id=?", []any{id}},
		{"DELETE FROM events WHERE session_id=?", []any{id}},
		{"DELETE FROM sequences WHERE scope=?", []any{"evt:" + id}},
		{"DELETE FROM sequences WHERE scope=?", []any{"itm:" + id}},
	} {
		if _, err := tx.ExecContext(ctx, stmt.q, stmt.args...); err != nil {
			return err
		}
	}
	return s.repos.Sessions.DeleteTx(ctx, tx, id)
}
