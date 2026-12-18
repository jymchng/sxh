package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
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
// the transcript (durable turn.resumed).
//
// A crash resume follows Claude Code 2.1.337's respawn of a background
// worker that exited unexpectedly (bundle: onExit, scheduleRespawn,
// doSpawnUnlessSettledOnDisk; probed on 2.1.351, docs/cc-parity/
// captures/cc-2.1.351/hubfollow):
//
//   - it waits daemon.workers.respawnDelay (10 s, Claude Code's `kt`)
//     after the start; the agents view reads `exit -1; respawning`
//     under Working meanwhile (Claude Code's roster detail `<exit>;
//     respawning`, the exit code unknown: -1);
//   - a turn that had made progress gets Claude Code's resume prompt
//     after it (agent.RespawnResumePrompt, a meta user message); one
//     that had not runs its prompt again;
//   - it counts: a turn started MaxTurnResumes+1 times (Claude Code's
//     20 attempts, `nt`) or lost within FastCrashWindow of its start
//     FastCrashLimit times in a row (`ct`, the fast-crash streak) is not
//     resumed again but INTERRUPTED with a notice, so a crash loop ends;
//     a turn that ran CrashUptimeReset or more before the crash starts
//     counting again (`si`).

// Turn metadata of resumed turns.
const (
	// MetaSuspended is set (to ResumeRestart) on a turn suspended by a
	// planned restart; Recover clears it.
	MetaSuspended = "suspended"
	// MetaResumeCount counts the resumes after a crash.
	MetaResumeCount = "resume_count"
	// MetaResumedAt is when the turn was last resumed after a crash
	// (RFC 3339): its start for the fast-crash rule.
	MetaResumedAt = "resumed_at"
	// MetaFastCrashes counts the crashes in a row that came within
	// FastCrashWindow of the turn's start.
	MetaFastCrashes = "fast_crashes"
	// InterruptedByCrash is the interrupted_by of a turn given up after
	// MaxTurnResumes crash resumes.
	InterruptedByCrash = "daemon_crash"
)

// Resume reasons (turn.resumed {reason}).
const (
	ResumeRestart = "restart"
	ResumeCrash   = "crash"
)

// MaxTurnResumes bounds the resumes of one turn after crashes: Claude
// Code starts a worker 20 times at most (`nt`), the first start and 19
// respawns.
const MaxTurnResumes = 19

// The fast-crash rule (Claude Code's `ct`, a streak of 3) and the reset
// of the count after a long run (`si`).
const (
	FastCrashWindow  = 5 * time.Second
	FastCrashLimit   = 3
	CrashUptimeReset = 5 * time.Minute
)

// RespawningText is the agents view's text of a session whose turn
// waits to be resumed after a crash (Claude Code's `exit -1;
// respawning`).
const RespawningText = agents.RespawningText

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
	fast, _ := strconv.Atoi(tr.Metadata[MetaFastCrashes])
	if tr.Metadata[MetaSuspended] == "" {
		reason = ResumeCrash
		// How long the turn ran before the crash: from its start (or
		// its last resume) to the session's last event.
		start := tr.StartedAt
		if t, err := time.Parse(time.RFC3339Nano, tr.Metadata[MetaResumedAt]); err == nil {
			start = &t
		}
		if start != nil {
			if last, ok := s.lastEventAt(ctx, tr.SessionID); ok {
				up := last.Sub(*start)
				if up >= CrashUptimeReset {
					count = 0
				}
				if up < FastCrashWindow {
					fast++
				} else {
					fast = 0
				}
			}
		}
		count++
	}
	delete(tr.Metadata, MetaSuspended)
	if count > MaxTurnResumes || fast >= FastCrashLimit {
		if err := tr.Transition(turn.Interrupted); err != nil {
			return false, nil
		}
		tr.Metadata[MetaInterruptedBy] = InterruptedByCrash
		tr.Error = fmt.Sprintf("Interrupted · sxh-daemon stopped unexpectedly %d times while this turn ran; it was resumed %d times and is not resumed again", count, count-1)
		if fast >= FastCrashLimit {
			tr.Error = fmt.Sprintf("Interrupted · sxh-daemon stopped unexpectedly within %ds of resuming this turn, %d times in a row; it is not resumed again", int(FastCrashWindow/time.Second), fast)
		}
		s.log.Warn("recovery: turn interrupted after repeated crashes", "turn", tr.ID, "session", tr.SessionID, "crashes", count)
		_, err := s.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
			return s.repos.Turns.UpdateTx(ctx, tx, tr)
		}, turnFinishedEvent(tr))
		return true, err
	}
	tr.Metadata[MetaResumeCount] = strconv.Itoa(count)
	if reason == ResumeCrash {
		tr.Metadata[MetaFastCrashes] = strconv.Itoa(fast)
	}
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

// lastEventAt is the time of the session's newest durable event.
func (s *Services) lastEventAt(ctx context.Context, sessionID string) (time.Time, bool) {
	var at sql.NullInt64
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT MAX(occurred_at) FROM events WHERE session_id = ?`, sessionID).Scan(&at); err != nil || !at.Valid {
		return time.Time{}, false
	}
	return time.Unix(0, at.Int64).UTC(), true
}

// Respawning reports whether the session's turn waits to be resumed
// after a crash (daemon.workers.respawnDelay): the agents view reads
// RespawningText meanwhile.
func (s *Services) Respawning(sessionID string) bool {
	s.respawnMu.Lock()
	defer s.respawnMu.Unlock()
	return s.respawning[sessionID]
}

func (s *Services) setRespawning(sessionID string, on bool) {
	s.respawnMu.Lock()
	defer s.respawnMu.Unlock()
	if on {
		if s.respawning == nil {
			s.respawning = map[string]bool{}
		}
		s.respawning[sessionID] = true
		return
	}
	delete(s.respawning, sessionID)
}

// resumeTurns continues the turns Recover kept (startup, after module
// recovery): a planned restart's at once, a crash's after the respawn
// delay. A turn that cannot be resumed is interrupted.
func (s *Services) resumeTurns(ctx context.Context) {
	list := s.resumes
	s.resumes = nil
	delay := s.respawnDelay
	for _, r := range list {
		if r.reason != ResumeCrash || delay <= 0 {
			s.resumeOne(ctx, r)
			continue
		}
		r := r
		s.setRespawning(r.sessionID, true)
		s.log.Info("recovery: turn resumes after the respawn delay", "turn", r.turnID, "session", r.sessionID, "delay", delay)
		go func() {
			t := time.NewTimer(delay)
			defer t.Stop()
			select {
			case <-t.C:
			case <-s.execCtx.Done():
				s.setRespawning(r.sessionID, false)
				return
			}
			s.resumeOne(s.execCtx, r)
			s.setRespawning(r.sessionID, false)
		}()
	}
}

func (s *Services) resumeOne(ctx context.Context, r resumeEntry) {
	if _, err := s.askActorWithin(ctx, r.sessionID, cmdResumeTurn{r}, s.turnStartAskTimeout()); err != nil {
		s.log.Warn("recovery: resume turn", "turn", r.turnID, "session", r.sessionID, "err", err)
		_, _ = s.askActor(ctx, r.sessionID, cmdInterruptLost{turnID: r.turnID, reason: "daemon restart: " + err.Error()})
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
	prompt := ""
	if r.reason == ResumeCrash {
		// Claude Code's respawned worker: the turn goes on after
		// CLAUDE_CODE_RESUME_PROMPT (when it had made progress).
		prompt = agent.RespawnResumePrompt
		if tr.Metadata == nil {
			tr.Metadata = map[string]string{}
		}
		tr.Metadata[MetaResumedAt] = time.Now().UTC().Format(time.RFC3339Nano)
		tr.UpdatedAt = time.Now().UTC()
		if err := s.db.WithTx(ctx, func(tx *sqlTx) error { return s.repos.Turns.UpdateTx(ctx, tx, tr) }); err != nil {
			s.log.Warn("recovery: record the resume time", "turn", tr.ID, "err", err)
		}
	}
	if err := s.startExecutionWith(ctx, sess, tr, true, prompt); err != nil {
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
