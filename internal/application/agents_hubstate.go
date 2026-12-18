package application

// The state of a session as Claude Code's agents view reads it (feature
// overview_working). Claude Code 2.1.351 groups a background session by
// two things (2.1.337 bundle: qs, Vn, Zr, yr; probed side by side on
// 2026-12-18, docs/cc-parity/captures/cc-2.1.351/hubstate):
//
//   - the worker's live status: busy while a turn runs or a background
//     agent or working teammate of the session runs (Working, the
//     spinner); waiting while a permission prompt, a question or another
//     dialog is open (Needs input); shell while a background shell or a
//     monitor runs (the spinner, the group unchanged);
//   - the job state its end-of-turn classifier wrote (state, tempo,
//     needs, detail, output.result): done → Completed, unless the
//     session keeps a schedule (/loop, a pending wake-up: Working);
//     failed and stopped → Completed; blocked with needs → Needs input;
//     working (a turn that said it goes on, an unusable classifier
//     answer, an interrupted turn) → Working.
//
// sxh decides the job state in internal/homestore (the state.json
// writer, internal/jobstate's classifier); it hands it to the overview
// through SetJobStateSource.

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/jobstate"
)

// JobStateSource returns the job state of a background session whose
// latest turn, turnID, ended (ok false: none decided for that turn yet,
// the overview keeps its own rules). A turn whose classification is
// still being asked for reads working, tempo active, as Claude Code's
// state stays from the turn's start until the classifier answers.
type JobStateSource func(ctx context.Context, sessionID, turnID string) (agents.JobFacts, bool)

// SetJobStateSource installs the job state reader of session.overview
// (internal/homestore).
func (s *Services) SetJobStateSource(f JobStateSource) {
	s.ext.mu.Lock()
	s.ext.jobStates = f
	s.ext.mu.Unlock()
}

func (s *Services) jobStateSource() JobStateSource {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return s.ext.jobStates
}

// MarkTurnStopped records the user's stop of a session's running turn
// from an agents view (turn.cancel {stop: true}; Claude Code's Ctrl+X on
// a working row): once the turn is cancelled the session reads
// "stopped" until it runs another turn, where a plain interrupt (Esc)
// leaves it in the state it had before the turn.
func (s *Services) MarkTurnStopped(ctx context.Context, sessionID, turnID string) error {
	if turnID == "" {
		return nil
	}
	if _, err := s.askActor(ctx, sessionID, msgUpdateSession{Merge: map[string]string{session.MetaStoppedTurn: turnID}}); err != nil {
		return fmt.Errorf("mark the stop: %w", err)
	}
	return nil
}

// hubNeeds reads what each session's oldest pending interaction needs
// (Claude Code's needs: `answer: <question> (<options>)`, `approve
// plan`, `awaiting input: <message>`).
func (m *AgentsModule) hubNeeds(ctx context.Context) (map[string]string, error) {
	rows, err := m.s.db.SQL().QueryContext(ctx, `SELECT session_id, kind, payload FROM interactions WHERE state = 'PENDING' ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("pending interactions: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var sid, kind, payload string
		if err := rows.Scan(&sid, &kind, &payload); err != nil {
			return nil, err
		}
		if _, ok := out[sid]; ok {
			continue
		}
		out[sid] = InteractionNeeds(kind, json.RawMessage(payload))
	}
	return out, rows.Err()
}

// InteractionNeeds is the needs text of a pending interaction of kind
// (question, plan, elicitation) with its payload.
func InteractionNeeds(kind string, payload json.RawMessage) string {
	switch kind {
	case "plan":
		return "approve plan"
	case "question":
		return jobstate.QuestionNeeds(payload)
	}
	var p struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(payload, &p)
	return jobstate.InputNeeds(p.Message)
}

// hubCrons counts each session's live schedules (a /loop, a pending
// wake-up, a cron job): Claude Code's session_cron in flight, which
// keeps a finished session under Working.
func (m *AgentsModule) hubCrons(ctx context.Context) (map[string]int, error) {
	rows, err := m.s.db.SQL().QueryContext(ctx, `SELECT session_id, COUNT(*) FROM schedules WHERE end_reason = '' GROUP BY session_id`)
	if err != nil {
		return nil, fmt.Errorf("live schedules: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var sid string
		var n int
		if err := rows.Scan(&sid, &n); err != nil {
			return nil, err
		}
		out[sid] = n
	}
	return out, rows.Err()
}

// hubBusy counts, per session, the work that keeps it busy without a
// turn of its own (Claude Code's delegatedActive): its running
// background subagents and its teammates in the middle of a turn.
func hubBusy(list []*session.Session, d *hubData) map[string]int {
	out := map[string]int{}
	for _, s := range list {
		run := d.runs[s.ID]
		if run == nil || run.Status != "running" || run.ParentSessionID == "" {
			continue
		}
		if s.Config[ConfigTeammate] != "" {
			// A teammate counts while it works on a turn (Claude Code:
			// an in-process teammate that is not idle).
			if s.CurrentTurnID != "" {
				out[run.ParentSessionID]++
			}
			continue
		}
		if run.Background {
			out[run.ParentSessionID]++
		}
	}
	return out
}

// backgroundShells counts the session's running background shells and
// monitors (Claude Code's worker status "shell": the row's glyph spins).
func (m *AgentsModule) backgroundShells(ctx context.Context, sessionID string) int {
	return len(m.childShells(ctx, sessionID)) + len(m.childMonitors(ctx, sessionID))
}
