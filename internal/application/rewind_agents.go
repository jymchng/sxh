package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// StopAgentsOfCalls stops the subagents of a session that the given
// tool calls started and that still run (Claude Code 2.1.347, D347-19:
// /rewind stops the agents that the removed messages started). It
// returns the stopped sessions' ids.
func (s *Services) StopAgentsOfCalls(ctx context.Context, sessionID string, callIDs map[string]bool) []string {
	if len(callIDs) == 0 {
		return nil
	}
	m := s.Agents()
	if m == nil {
		return nil
	}
	kids, err := s.repos.Sessions.ListFilteredTx(ctx, s.db.SQL(), sqlite.SessionFilter{ParentSessionID: sessionID, Kind: string(session.KindSubagent)})
	if err != nil {
		return nil
	}
	var stopped []string
	for _, k := range kids {
		if !callIDs[k.ParentCallID] || k.Status == session.Archived || k.Status == session.Completed || k.Status == session.Failed {
			continue
		}
		if cancelled, _, err := m.Cancel(ctx, k.ID); err == nil && cancelled {
			stopped = append(stopped, k.ID)
		}
	}
	return stopped
}
