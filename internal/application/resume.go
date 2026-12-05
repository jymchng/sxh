package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Turns survive daemon restarts and crashes (ARCH-18, feature
// turn_resume). The turn runs inside the daemon process, so its
// execution is lost when the process goes; what it committed is not:
// the conversation items of the turn (assistant messages, tool calls,
// tool results) are its checkpoint.
//
//   - Planned restart (handover): when the drain expires, Close cancels
//     the running executions; instead of INTERRUPTED each agent turn is
//     suspended (durable turn.suspended, metadata "suspended") and stays
//     RUNNING for the successor.
//   - Crash: the turn is still RUNNING (or WAITING_FOR_APPROVAL) in the
//     database when the next daemon starts.
//
// Recover keeps such turns and New resumes them once the modules have
// recovered: tool calls without a result are reported to the model as
// interrupted (they may have run, partly or fully) unless running them
// again is safe (a read-only tool, or a call still waiting for its
// approval, which never started), then the agent loop continues from
// the transcript (durable turn.resumed). A crash resume counts: a turn
// resumed MaxTurnResumes times after crashes is not resumed again but
// INTERRUPTED with a notice, so a crash loop ends.

// Turn metadata of resumed turns.
const (
	// MetaSuspended is set (to ResumeRestart) on a turn suspended by a
	// planned restart; Recover clears it.
	MetaSuspended = "suspended"
	// MetaResumeCount counts the resumes after a crash.
	MetaResumeCount = "resume_count"
	// InterruptedByCrash is the interrupted_by of a turn given up after
	// MaxTurnResumes crash resumes.
	InterruptedByCrash = "daemon_crash"
)

// Resume reasons (turn.resumed {reason}).
const (
	ResumeRestart = "restart"
	ResumeCrash   = "crash"
)

// MaxTurnResumes bounds the resumes of one turn after crashes.
const MaxTurnResumes = 2

// resumeEntry is a turn Recover kept for resumeTurns.
type resumeEntry struct {
	turnID, sessionID string
	reason            string
	count             int
	// waiting are call ids whose approval was still pending: they never
	// ran, so they run again (asking again).
	waiting map[string]bool
}

// PrepareHandover tells the daemon it is handing over to a successor
// (planned restart): Close then suspends running turns instead of
// interrupting them and leaves background shells running for the
// successor to adopt. Call it after the successor is armed, before
// Close.
func (s *Services) PrepareHandover() { s.handover.Store(true) }

// HandingOver reports whether PrepareHandover was called.
func (s *Services) HandingOver() bool { return s.handover.Load() }

// suspendTurn marks a running agent turn whose execution a planned
// restart cancelled as suspended, for the successor. false when the
// turn cannot be suspended (another kind, or no longer active): the
// caller interrupts it as at a stop.
func (s *Services) suspendTurn(sessionID, turnID string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	if err != nil || tr.Kind() != turn.KindAgent || !tr.Status.Active() {
		return false
	}
	if tr.Metadata == nil {
		tr.Metadata = map[string]string{}
	}
	tr.Metadata[MetaSuspended] = ResumeRestart
	tr.UpdatedAt = time.Now().UTC()
	if _, err := s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
		return s.repos.Turns.UpdateTx(ctx, tx, tr)
	}, evm(event.TurnSuspended, map[string]any{
		"turn_id": tr.ID, "session_id": sessionID, "reason": ResumeRestart,
	})); err != nil {
		s.log.Warn("restart: suspend turn", "turn", turnID, "err", err)
		return false
	}
	s.log.Info("restart: turn suspended for the next daemon", "turn", turnID, "session", sessionID)
	return true
}

// recoverResumable decides, at startup, what becomes of a turn that was
// executing when the previous daemon went away: true when it was
// handled here (kept for resumeTurns, or interrupted after too many
// crash resumes); false leaves it to the ordinary interruption.
// waiting holds the call ids whose approval is still pending.
func (s *Services) recoverResumable(ctx context.Context, tr *turn.Turn, waiting map[string]bool) (bool, error) {
	if tr.Kind() != turn.KindAgent || (tr.Status != turn.Running && tr.Status != turn.WaitingForApproval) {
		return false, nil
	}
	if tr.Metadata == nil {
		tr.Metadata = map[string]string{}
	}
	reason := ResumeRestart
	count, _ := strconv.Atoi(tr.Metadata[MetaResumeCount])
	if tr.Metadata[MetaSuspended] == "" {
		reason = ResumeCrash
		count++
	}
	delete(tr.Metadata, MetaSuspended)
	if count > MaxTurnResumes {
		if err := tr.Transition(turn.Interrupted); err != nil {
			return false, nil
		}
		tr.Metadata[MetaInterruptedBy] = InterruptedByCrash
		tr.Error = fmt.Sprintf("Interrupted · sxh-daemon stopped unexpectedly %d times while this turn ran; it was resumed %d times and is not resumed again", count, count-1)
		s.log.Warn("recovery: turn interrupted after repeated crashes", "turn", tr.ID, "session", tr.SessionID, "crashes", count)
		_, err := s.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
			return s.repos.Turns.UpdateTx(ctx, tx, tr)
		}, turnFinishedEvent(tr))
		return true, err
	}
	tr.Metadata[MetaResumeCount] = strconv.Itoa(count)
	var evs []Event
	if tr.Status == turn.WaitingForApproval {
		from := tr.Status
		if err := tr.Transition(turn.Running); err != nil {
			return false, nil
		}
		evs = append(evs, turnStatusChangedEvent(tr, from, "daemon restart"))
	} else {
		tr.UpdatedAt = time.Now().UTC()
	}
	if _, err := s.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
		// The dead daemon's lease on the execution would refuse the
		// resumed one until it expired.
		if err := s.repos.Leases.DropTx(ctx, tx, tr.ID); err != nil {
			return err
		}
		return s.repos.Turns.UpdateTx(ctx, tx, tr)
	}, evs...); err != nil {
		return true, err
	}
	s.resumes = append(s.resumes, resumeEntry{turnID: tr.ID, sessionID: tr.SessionID, reason: reason, count: count, waiting: waiting})
	if s.resumeSessions == nil {
		s.resumeSessions = map[string]bool{}
	}
	s.resumeSessions[tr.SessionID] = true
	s.log.Info("recovery: turn kept to resume", "turn", tr.ID, "session", tr.SessionID, "reason", reason, "crash_resumes", count)
	return true, nil
}

// resuming reports whether Recover kept a turn of the session to resume.
func (s *Services) resuming(sessionID string) bool { return s.resumeSessions[sessionID] }

// resumeTurns continues the turns Recover kept (startup, after module
// recovery). A turn that cannot be resumed is interrupted.
func (s *Services) resumeTurns(ctx context.Context) {
	list := s.resumes
	s.resumes = nil
	for _, r := range list {
		if _, err := s.askActorWithin(ctx, r.sessionID, cmdResumeTurn{r}, s.turnStartAskTimeout()); err != nil {
			s.log.Warn("recovery: resume turn", "turn", r.turnID, "session", r.sessionID, "err", err)
			_, _ = s.askActor(ctx, r.sessionID, cmdInterruptLost{turnID: r.turnID, reason: "daemon restart: " + err.Error()})
		}
	}
}

// cmdInterruptLost interrupts a turn whose execution is gone.
type cmdInterruptLost struct{ turnID, reason string }

func (cmdInterruptLost) Type() string { return "session/interrupt-lost" }

func (c cmdInterruptLost) run(ctx context.Context, a *sessionActor) (any, error) {
	return nil, a.finishTurn(ctx, msgFinishTurn{TurnID: c.turnID, Status: turn.Interrupted, Err: c.reason})
}

type cmdResumeTurn struct{ r resumeEntry }

func (cmdResumeTurn) Type() string { return "session/resume-turn" }

// run records the fate of the turn's unfinished tool calls, announces
// the resume (turn.resumed) and starts the execution again.
func (c cmdResumeTurn) run(ctx context.Context, a *sessionActor) (any, error) {
	s, r := a.svc, c.r
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), r.turnID)
	if err != nil {
		return nil, err
	}
	if tr.Status != turn.Running {
		return nil, nil // cancelled meanwhile
	}
	sess, err := a.loadSession(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.events.History(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	prog := agent.ProgressOf(items, tr.ID)
	reg, _, err := s.sessionExecutor(sess, tr.ID)
	if err != nil {
		return nil, err
	}
	interrupted, rerun := []string{}, []string{}
	for _, use := range prog.Pending {
		if r.waiting[use.CallID] {
			rerun = append(rerun, use.CallID) // still waiting for its approval: never ran
			continue
		}
		if t, err := reg.Get(use.Name); err == nil && t.Definition().ReadOnly() {
			rerun = append(rerun, use.CallID) // read-only: safe to run again
			continue
		}
		item, err := conversation.New(sess.ID, tr.ID, conversation.ToolResult, mustJSONMap(map[string]any{
			"call_id": use.CallID, "output": InterruptedCallText(r.reason), "is_error": true, "interrupted": true,
		}))
		if err != nil {
			return nil, err
		}
		if err := s.events.CommitMessage(ctx, sess.ID, tr.ID, item); err != nil {
			return nil, err
		}
		interrupted = append(interrupted, use.CallID)
	}
	completed := prog.Completed
	if completed == nil {
		completed = []string{}
	}
	if err := s.events.Durable(ctx, sess.ID, event.TurnResumed, map[string]any{
		"turn_id": tr.ID, "session_id": sess.ID, "reason": r.reason,
		"resume_count": r.count, "max_resumes": MaxTurnResumes,
		"completed_calls": completed, "interrupted_calls": interrupted, "rerun_calls": rerun,
	}); err != nil {
		return nil, err
	}
	s.log.Info("turn resumed", "turn", tr.ID, "session", sess.ID, "reason", r.reason,
		"interrupted_calls", len(interrupted), "rerun_calls", len(rerun))
	if err := s.startExecutionWith(ctx, sess, tr, true); err != nil {
		_ = a.finishTurn(ctx, msgFinishTurn{TurnID: tr.ID, Status: turn.Interrupted, Err: "daemon restart: " + err.Error()})
		return nil, nil
	}
	return nil, nil
}

// InterruptedCallText is the result the model gets for a tool call
// that was running when the daemon went away (Claude Code tells the
// model a tool use was interrupted the same way: an error result).
func InterruptedCallText(reason string) string {
	why := "sxh-daemon restarted"
	if reason == ResumeCrash {
		why = "sxh-daemon stopped unexpectedly"
	}
	return "Interrupted: " + why + " while this tool call was running. It may have completed, partly completed or not run at all, and its output is lost. Check the current state before running it again."
}

// errHandover cancels the executions of a daemon handing over to its
// successor; the agent loop gives a tool call it cut off the
// interrupted text (agent.ToolInterruption).
var errHandover = handoverCause{}

type handoverCause struct{}

func (handoverCause) Error() string { return "sxh-daemon restarted" }

// ToolInterrupted implements agent.ToolInterruption.
func (handoverCause) ToolInterrupted() string { return InterruptedCallText(ResumeRestart) }

func mustJSONMap(m map[string]any) []byte {
	b, err := json.Marshal(m)
	if err != nil {
		return []byte("{}")
	}
	return b
}
