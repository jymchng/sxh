package permissions

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/tools"
)

// A mode change under open prompts (Claude Code 2.1.353, D353-33: "File
// reads and searches lined up but not started still asked for approval
// after you switch to auto mode"). The calls of one reply that may run
// side by side each open a prompt; when the user answers one with a
// mode switch, or changes the mode with a prompt open, the calls still
// waiting are checked again under the new mode: one the mode allows
// runs, one the classifier answers goes to it, and a prompt the new
// mode still raises stays as it is.

// pendingCall is a call waiting at a prompt.
type pendingCall struct {
	req tools.CheckRequest
	v   Verdict
	// hooked: a PreToolUse hook's decision shaped the verdict, so the
	// rules alone do not say whether the prompt is still needed.
	hooked bool
}

// ModeChanged checks the calls of a session that wait at a prompt
// against its new permission mode. The application calls it when a
// session's permission_mode changes.
func (s *Service) ModeChanged(ctx context.Context, sessionID string) {
	s.mu.Lock()
	calls := map[string]pendingCall{}
	for id, pc := range s.pendingCalls {
		if pc.req.SessionID == sessionID && !pc.hooked {
			calls[id] = pc
		}
	}
	s.mu.Unlock()
	for id, pc := range calls {
		_, nv, _, err := s.evaluateRules(ctx, pc.req)
		if err != nil {
			continue
		}
		if nv.Effect == Ask && nv.Classify == pc.v.Classify && nv.OutsideReads == pc.v.OutsideReads {
			continue // the same prompt under the new mode
		}
		// A prompt answered meanwhile (the one whose answer switched
		// the mode, mostly) keeps its answer.
		if p, err := s.repos.Approvals.GetTx(ctx, s.db.SQL(), id); err != nil || p.State != permission.Pending {
			continue
		}
		s.notifyWaiter(id, decision{recheck: true})
	}
}
