package application

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// Send now (turn.send_now; COMP-30, docs/protocol/turns.md "Send now";
// Claude Code 2.1.335, composer-keys.md §9.7). Claude Code's
// Ctrl+X Ctrl+S (`uGt` under the default-on gate tengu_velvet_panda)
// does not cancel the turn: `lowLatency.sendQueuedNow()` (class `_Yt`,
// feature input_low_latency_submit) raises the queued prompts and
// re-checks every 200 ms until they are delivered:
//
//   - a permission dialog is up: wait;
//   - a tool call that can move is running (a shell, a foreground
//     subagent): move it to the background without stopping it
//     (`moveHolders`), so the tool round ends at once and the prompts
//     are delivered at its boundary (mid-turn delivery, midturn.go);
//   - a moved call has not returned yet: wait (at most 8 checks);
//   - a tool call that cannot move is running: wait two checks (a shell
//     or task call that has not started its process or child yet: up to
//     5 s), then interrupt the turn;
//   - the model is answering: interrupt the turn (the raised prompts run
//     at once, as the next turn);
//   - anything else (between steps): wait.
//
// Interrupting is turn.cancel; the queue then runs as the next turn.
// The checks are ephemeral turn.send_now events (outcome raised, moved,
// fell_back_to_cancel, delivered_early, turn_ended, withdrawn).

// Send-now outcomes (the turn.send_now result and event).
const (
	SendNowDelivering      = "delivering"      // raised: delivered at the next boundary or by interrupting
	SendNowNothing         = "nothing_to_send" // no running agent turn, or no queued prompt it can take
	SendNowInterrupted     = "interrupted"     // {interrupt: true}: the turn was cancelled at once
	SendNowRaised          = "raised"
	SendNowMoved           = "moved"
	SendNowFellBack        = "fell_back_to_cancel"
	SendNowDeliveredEarly  = "delivered_early"
	SendNowTurnEnded       = "turn_ended"
	SendNowWithdrawn       = "withdrawn"
	sendNowTick            = 200 * time.Millisecond // Claude Code: ne=200
	sendNowUnmovableChecks = 2                      // Claude Code: q=2
	sendNowMovedChecks     = 8                      // Claude Code: oe=8
	sendNowStartingChecks  = 25                     // Claude Code: se=5000 ms
	sendNowMaxWatch        = 30 * time.Minute
)

// SendNowResult is the turn.send_now result.
type SendNowResult struct {
	SessionID string   `json:"session_id"`
	TurnID    string   `json:"turn_id,omitempty"`
	Outcome   string   `json:"outcome"`
	Queued    []string `json:"queued_turn_ids,omitempty"`
}

// sendNowState is the in-memory state of send-now: the live loop phase
// of each session (fed by loop hooks) and the running watchers.
type sendNowState struct {
	mu    sync.Mutex
	live  map[string]*livePhase    // session -> phase of its running loop
	watch map[string]*sendNowWatch // session -> watcher
	cut   map[string]bool          // turns send now is cancelling
}

type livePhase struct {
	turnID   string
	sampling bool   // a model call is in flight
	callID   string // the tool call being executed
	tool     string
}

type sendNowWatch struct {
	turnID string
	raised map[string]bool
	moved  map[string]bool // call ids moved to the background
}

func (s *Services) sendNowState() *sendNowState {
	st := &s.ext.sendNow
	st.mu.Lock()
	if st.live == nil {
		st.live, st.watch, st.cut = map[string]*livePhase{}, map[string]*sendNowWatch{}, map[string]bool{}
	}
	st.mu.Unlock()
	return st
}

func (s *Services) setPhase(info agent.TurnInfo, f func(p *livePhase)) {
	st := s.sendNowState()
	st.mu.Lock()
	defer st.mu.Unlock()
	p := st.live[info.SessionID]
	if p == nil || p.turnID != info.TurnID {
		p = &livePhase{turnID: info.TurnID}
		st.live[info.SessionID] = p
	}
	f(p)
}

func (s *Services) phase(sessionID, turnID string) livePhase {
	st := s.sendNowState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if p := st.live[sessionID]; p != nil && p.turnID == turnID {
		return *p
	}
	return livePhase{turnID: turnID}
}

// sendNowHooks track the loop phase: head hooks run before the module
// hooks (a tool call counts as running while its approval is asked; the
// turn is then WAITING_FOR_APPROVAL), the tail BeforeModelCall hook after
// them (compaction is not "the model is answering").
func (s *Services) sendNowHooks() (head, tail *agent.Hooks) {
	head = &agent.Hooks{
		AfterModelCall: []func(context.Context, *agent.CallState, *agent.ModelResult){
			func(_ context.Context, cs *agent.CallState, _ *agent.ModelResult) {
				s.setPhase(cs.TurnInfo, func(p *livePhase) { p.sampling = false })
			},
		},
		BeforeToolCall: []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){
			func(_ context.Context, c *agent.ToolCallInfo) (*tools.Result, error) {
				s.setPhase(c.TurnInfo, func(p *livePhase) { p.sampling, p.callID, p.tool = false, c.CallID, c.Name })
				return nil, nil
			},
		},
		AfterToolCall: []func(context.Context, *agent.ToolCallInfo, *tools.Result){
			func(_ context.Context, c *agent.ToolCallInfo, _ *tools.Result) {
				s.setPhase(c.TurnInfo, func(p *livePhase) {
					if p.callID == c.CallID {
						p.callID, p.tool = "", ""
					}
				})
			},
		},
		OnTurnEnd: []func(context.Context, agent.TurnEnd){
			func(_ context.Context, end agent.TurnEnd) {
				st := s.sendNowState()
				st.mu.Lock()
				if p := st.live[end.SessionID]; p != nil && p.turnID == end.TurnID {
					delete(st.live, end.SessionID)
				}
				st.mu.Unlock()
			},
		},
	}
	tail = &agent.Hooks{
		BeforeModelCall: []func(context.Context, *agent.CallState) error{
			func(_ context.Context, cs *agent.CallState) error {
				s.setPhase(cs.TurnInfo, func(p *livePhase) { p.sampling, p.callID, p.tool = true, "", "" })
				return nil
			},
		},
	}
	return head, tail
}

// TurnSendNow sends the session's queued prompts to its running turn now
// (turn.send_now). interrupt=true is Claude Code's empty-Enter path
// (`dGt`): cancel the turn at once and run the queue next.
func (s *Services) TurnSendNow(ctx context.Context, sessionID string, interrupt bool) (*SendNowResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := &SendNowResult{SessionID: sessionID, Outcome: SendNowNothing}
	if sess.CurrentTurnID == "" {
		return out, nil
	}
	cur, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), sess.CurrentTurnID)
	if err != nil || !cur.Status.Active() || cur.Kind() != turn.KindAgent {
		return out, nil
	}
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return nil, err
	}
	for _, q := range queued {
		if midTurnEligible(q) {
			out.Queued = append(out.Queued, q.ID)
		}
	}
	if len(out.Queued) == 0 {
		return out, nil
	}
	out.TurnID = cur.ID
	if interrupt {
		s.sendNowEvent(ctx, sessionID, cur.ID, SendNowFellBack, map[string]any{"queued_turn_ids": out.Queued, "via": "interrupt"})
		if _, err := s.sendNowCancel(ctx, sessionID, cur.ID); err != nil {
			return nil, err
		}
		out.Outcome = SendNowInterrupted
		return out, nil
	}
	out.Outcome = SendNowDelivering
	st := s.sendNowState()
	st.mu.Lock()
	w := st.watch[sessionID]
	start := w == nil || w.turnID != cur.ID
	if start {
		w = &sendNowWatch{turnID: cur.ID, raised: map[string]bool{}, moved: map[string]bool{}}
		st.watch[sessionID] = w
	}
	for _, id := range out.Queued {
		w.raised[id] = true
	}
	st.mu.Unlock()
	s.sendNowEvent(ctx, sessionID, cur.ID, SendNowRaised, map[string]any{"queued_turn_ids": out.Queued})
	if start {
		go s.watchSendNow(sessionID, w)
	}
	return out, nil
}

func (s *Services) sendNowEvent(ctx context.Context, sessionID, turnID, outcome string, extra map[string]any) {
	p := map[string]any{"session_id": sessionID, "turn_id": turnID, "outcome": outcome}
	for k, v := range extra {
		p[k] = v
	}
	s.events.Ephemeral(ctx, sessionID, event.TurnSendNow, p)
}

// watchSendNow re-checks every sendNowTick until the raised prompts are
// delivered, the turn ends or it falls back to cancelling the turn.
func (s *Services) watchSendNow(sessionID string, w *sendNowWatch) {
	st := s.sendNowState()
	defer func() {
		st.mu.Lock()
		if st.watch[sessionID] == w {
			delete(st.watch, sessionID)
		}
		st.mu.Unlock()
	}()
	ctx := s.execCtx
	if ctx == nil {
		ctx = context.Background()
	}
	tick := time.NewTicker(sendNowTick)
	defer tick.Stop()
	deadline := time.Now().Add(sendNowMaxWatch)
	c := &sendNowCheck{w: w}
	for {
		if s.sendNowStep(ctx, sessionID, c) || time.Now().After(deadline) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

type sendNowCheck struct {
	w         *sendNowWatch
	unmovable int // checks with an unmovable tool call running
	awaiting  int // checks waiting for moved calls to return
	lastCall  string
}

// sendNowStep runs one check; true when the watch is over.
func (s *Services) sendNowStep(ctx context.Context, sessionID string, c *sendNowCheck) bool {
	if s.ShuttingDown() {
		return true
	}
	w := c.w
	cur, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), w.turnID)
	if err != nil || !cur.Status.Active() {
		s.sendNowEvent(ctx, sessionID, w.turnID, SendNowTurnEnded, nil)
		return true // the queue runs as the next turn
	}
	st := s.sendNowState()
	st.mu.Lock()
	ids := make([]string, 0, len(w.raised))
	for id := range w.raised {
		ids = append(ids, id)
	}
	st.mu.Unlock()
	pending, delivered := 0, 0
	for _, id := range ids {
		q, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), id)
		switch {
		case err != nil:
		case midTurnEligible(q):
			pending++
		case q.Error == ErrDeliveredMidTurn:
			delivered++
		}
	}
	if pending == 0 {
		outcome := SendNowWithdrawn
		if delivered > 0 {
			outcome = SendNowDeliveredEarly
		}
		s.sendNowEvent(ctx, sessionID, w.turnID, outcome, nil)
		return true
	}
	if cur.Status == turn.WaitingForApproval {
		c.unmovable = 0 // held by a dialog: wait
		return false
	}
	ph := s.phase(sessionID, w.turnID)
	if ph.callID != "" {
		if w.moved[ph.callID] {
			// Moved: its result is on the way.
			if c.awaiting++; c.awaiting < sendNowMovedChecks {
				return false
			}
			delete(w.moved, ph.callID) // did not return: treat as unmovable
		}
		if c.lastCall != ph.callID {
			c.lastCall, c.unmovable = ph.callID, 0
		}
		if moved := s.moveHolder(ctx, sessionID, ph.callID); moved {
			w.moved[ph.callID], c.awaiting, c.unmovable = true, 0, 0
			s.sendNowEvent(ctx, sessionID, w.turnID, SendNowMoved, map[string]any{
				"moved": 1, "call_ids": []string{ph.callID}, "tool": ph.tool,
			})
			return false
		}
		limit := sendNowUnmovableChecks
		if movableTool(ph.tool) {
			// A shell or subagent that has not started yet (Claude Code
			// keeps waiting for such calls during its 5 s window).
			limit = sendNowStartingChecks
		}
		if c.unmovable++; c.unmovable <= limit {
			return false
		}
		return s.sendNowInterrupt(ctx, sessionID, w.turnID, "unmovable")
	}
	c.awaiting, c.unmovable = 0, 0
	if ph.sampling {
		return s.sendNowInterrupt(ctx, sessionID, w.turnID, "sampling")
	}
	return false // between steps: the next check sees what runs
}

func (s *Services) sendNowInterrupt(ctx context.Context, sessionID, turnID, why string) bool {
	s.sendNowEvent(ctx, sessionID, turnID, SendNowFellBack, map[string]any{"reason": why})
	if _, err := s.sendNowCancel(ctx, sessionID, turnID); err != nil {
		s.log.Warn("send now: cancel", "session", sessionID, "turn", turnID, "err", err)
	}
	return true
}

// MetaInterruptedBy is the turn metadata (and turn.cancelled payload
// field) naming what cancelled a turn other than an ordinary interrupt:
// InterruptedBySendNow when send now cut it so the queued prompts run at
// once. Claude Code stamps that interrupt (`interruptedBySendNow`) and
// draws it without its question: a cut response shows no row at all, a
// cut tool call `⎿  Interrupted` alone (2.1.336, `Fn({isBySendNow})`).
const (
	MetaInterruptedBy    = "interrupted_by"
	InterruptedBySendNow = "send_now"
)

// sendNowCancel cancels the turn for send now: turn.cancel, with the
// turn marked interrupted_by send_now when it ends cancelled.
func (s *Services) sendNowCancel(ctx context.Context, sessionID, turnID string) (*turn.Turn, error) {
	st := s.sendNowState()
	st.mu.Lock()
	st.cut[turnID] = true
	st.mu.Unlock()
	tr, err := s.TurnCancel(ctx, sessionID, turnID)
	if err != nil || tr == nil || tr.Status.Terminal() {
		st.mu.Lock()
		delete(st.cut, turnID) // ended (or never will by this cancel)
		st.mu.Unlock()
	}
	return tr, err
}

// takeSendNowCut reports (once) whether send now is cancelling turnID.
func (s *Services) takeSendNowCut(turnID string) bool {
	st := s.sendNowState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.cut[turnID] {
		return false
	}
	delete(st.cut, turnID)
	return true
}

// moveHolder moves the running tool call callID to the background without
// stopping it: a foreground shell becomes a managed process (BG-06), a
// foreground subagent a background one (agent.background).
func (s *Services) moveHolder(ctx context.Context, sessionID, callID string) bool {
	if m := ProcsOf(s); m != nil {
		_, err := m.BackgroundVia(ctx, sessionID, callID, procs.ViaSendNow)
		if err == nil {
			return true
		}
		if !errors.Is(err, procs.ErrNotFound) {
			return false
		}
	}
	am := s.Agents()
	if am == nil {
		return false
	}
	runs, err := am.runs.RunsByParentTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return false
	}
	moved := false
	for _, r := range runs {
		if r.ParentCallID != callID || r.Status != sqlite.RunRunning || r.Background {
			continue
		}
		if res, err := am.Background(ctx, r.ChildSessionID, "send_now"); err == nil && res.Moved {
			moved = true
		}
	}
	return moved
}

// movableTool reports whether calls of the tool can move to the
// background once they run: execute_shell (a managed process) and task
// (a background subagent).
func movableTool(name string) bool { return name == "execute_shell" || name == "task" }
