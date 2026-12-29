package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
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
	// moved: the processes send now moved to the background, per turn.
	// Stop and Esc (turn.cancel) end them with the turn (Claude Code
	// 2.1.345); they are forgotten when the turn ends.
	moved map[string][]string
	auto  map[string]bool // sessions watched for a message move
}

type livePhase struct {
	turnID   string
	sampling bool      // a model call is in flight
	asked    time.Time // when the latest model call went out
	callID   string    // the tool call being executed
	tool     string
	// took: the queued prompts the turn took at the boundary before its
	// coming model request; that request's announcement names them.
	took []string
}

type sendNowWatch struct {
	turnID string
	raised map[string]bool
	moved  map[string]bool // call ids moved to the background
	// held: the client holds slash commands that wait for the turn's
	// end (SendNowOptions.Held). With no prompt raised, the turn ends at
	// its next tool-round boundary so that they run.
	held bool
	// skipRest: a call of the running tool round was moved for the
	// message; the calls of that round not yet started do not run.
	skipRest bool
}

// heldOnly reports a watch that only pushes the turn to its end: the
// client's slash commands are raised, no prompt of the daemon's queue.
func (w *sendNowWatch) heldOnly() bool { return w.held && len(w.raised) == 0 }

func (s *Services) sendNowState() *sendNowState {
	st := &s.ext.sendNow
	st.mu.Lock()
	if st.live == nil {
		st.live, st.watch, st.cut = map[string]*livePhase{}, map[string]*sendNowWatch{}, map[string]bool{}
		st.moved = map[string][]string{}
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

// askedAt is when the running turn of a session last called its model, in
// nanoseconds (0: no turn runs, or it did not call yet).
func (s *Services) askedAt(sessionID string) int64 {
	st := s.sendNowState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if p := st.live[sessionID]; p != nil && !p.asked.IsZero() {
		return p.asked.UnixNano()
	}
	return 0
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
		AtToolRoundBoundary: []agent.RoundBoundaryHook{s.sendNowStopBoundary},
		AfterModelCall: []func(context.Context, *agent.CallState, *agent.ModelResult){
			func(_ context.Context, cs *agent.CallState, _ *agent.ModelResult) {
				s.setPhase(cs.TurnInfo, func(p *livePhase) { p.sampling = false })
			},
		},
		BeforeToolCall: []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){
			func(_ context.Context, c *agent.ToolCallInfo) (*tools.Result, error) {
				if s.sendNowSkipsCall(c.TurnInfo) {
					return &tools.Result{Output: agent.RejectedSiblingText, IsError: true, NotRun: true,
						Data: map[string]any{agent.DataSkipped: true}}, nil
				}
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
				delete(st.moved, end.TurnID)
				st.mu.Unlock()
			},
		},
	}
	tail = &agent.Hooks{
		BeforeModelCall: []func(context.Context, *agent.CallState) error{
			func(_ context.Context, cs *agent.CallState) error {
				var took []string
				s.setPhase(cs.TurnInfo, func(p *livePhase) {
					p.sampling, p.asked, p.callID, p.tool = true, time.Now(), "", ""
					took, p.took = p.took, nil
				})
				// The request is about to go out (Claude Code's
				// system/status "requesting" before every model request).
				// took names the queued prompts it carries for the first
				// time (feature model_requesting_took): this event is
				// not ordered against their stored turn.queued_delivered,
				// and a client that names a request's prompts waits for
				// those it has not read.
				payload := map[string]any{"session_id": cs.SessionID, "turn_id": cs.TurnID, "iteration": cs.Iteration}
				if len(took) > 0 {
					payload["took"] = took
				}
				s.events.Optional(context.Background(), cs.SessionID, event.ModelRequesting, payload)
				return nil
			},
		},
	}
	return head, tail
}

// SendNowOptions are the turn.send_now options.
type SendNowOptions struct {
	// Interrupt is Claude Code's empty-Enter path (`dGt`), and its key
	// path when nothing it holds can be raised: cancel the turn at once
	// and run the queue next.
	Interrupt bool
	// Held: the client holds slash commands queued behind the turn
	// (feature send_now_held). Claude Code raises them with the prompts
	// (2.1.341, live): a running shell or subagent moves to the
	// background as for a prompt, and when no prompt is delivered at
	// the next tool-round boundary the turn ends there, without another
	// model call, so that the commands run at once; a model call in
	// flight is interrupted. Delivered prompts keep the turn going: the
	// commands then wait for its end.
	Held bool
}

// TurnSendNow sends the session's queued prompts to its running turn now
// (turn.send_now). interrupt=true is Claude Code's empty-Enter path
// (`dGt`): cancel the turn at once and run the queue next.
func (s *Services) TurnSendNow(ctx context.Context, sessionID string, interrupt bool) (*SendNowResult, error) {
	return s.TurnSendNowWith(ctx, sessionID, SendNowOptions{Interrupt: interrupt})
}

// TurnSendNowWith is TurnSendNow with every option.
func (s *Services) TurnSendNowWith(ctx context.Context, sessionID string, o SendNowOptions) (*SendNowResult, error) {
	interrupt := o.Interrupt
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
		if sendNowRaisable(q) {
			out.Queued = append(out.Queued, q.ID)
		}
	}
	if len(out.Queued) == 0 && !o.Held {
		return out, nil
	}
	out.TurnID = cur.ID
	if interrupt {
		s.sendNowEvent(ctx, sessionID, cur.ID, SendNowFellBack, map[string]any{"queued_turn_ids": out.Queued, "via": "interrupt", "held": o.Held})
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
	w.held = w.held || o.Held
	st.mu.Unlock()
	s.sendNowEvent(ctx, sessionID, cur.ID, SendNowRaised, map[string]any{"queued_turn_ids": out.Queued, "held": o.Held})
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
	heldOnly := w.heldOnly()
	st.mu.Unlock()
	pending, delivered := 0, 0
	for _, id := range ids {
		q, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), id)
		switch {
		case err != nil:
		case sendNowRaisable(q):
			pending++
		case q.Error == ErrDeliveredMidTurn:
			delivered++
		}
	}
	if pending == 0 && !heldOnly {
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
		// From here the calls of the response that have not started do
		// not run (sendNowSkipsCall): set before the move, or the loop
		// could start the next call before the move is known here.
		s.sendNowSkip(w, true)
		moved := s.moveHolder(ctx, sessionID, w.turnID, ph.callID, ph.tool)
		if !moved {
			s.sendNowSkip(w, false)
		}
		if moved {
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
	return false // between steps: the next check sees what runs (held only: sendNowStopBoundary ends the turn)
}

// SendNowStopped is the turn.send_now outcome of a turn ended at a
// tool-round boundary for the client's held commands.
const SendNowStopped = "stopped_for_commands"

// sendNowStopBoundary is the first AtToolRoundBoundary hook: a turn send
// now pushes for the client's held slash commands alone (no prompt
// raised) ends at its next boundary, before another model call, as
// Claude Code's (2.1.341, live: the moved shell's result is recorded,
// the model is not asked again, the command runs). A prompt queued for
// delivery at this boundary keeps the turn going instead (the commands
// then wait for the turn's end, as in Claude Code when prompts were
// raised with them).
func (s *Services) sendNowStopBoundary(ctx context.Context, cs *agent.CallState) ([]providers.Message, error) {
	s.sendNowRoundEnded(cs.TurnInfo)
	st := s.sendNowState()
	st.mu.Lock()
	w := st.watch[cs.SessionID]
	stop := w != nil && w.turnID == cs.TurnID && w.heldOnly()
	st.mu.Unlock()
	if !stop || ctx.Err() != nil {
		return nil, nil
	}
	if cs.Iteration > 1 {
		if queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), cs.SessionID); err == nil {
			for _, q := range queued {
				if midTurnFoldable(q) {
					return nil, nil // delivered here: the turn goes on
				}
			}
		}
	}
	s.sendNowEvent(ctx, cs.SessionID, cs.TurnID, SendNowStopped, map[string]any{"iteration": cs.Iteration})
	if _, err := s.sendNowCancel(context.WithoutCancel(ctx), cs.SessionID, cs.TurnID); err != nil {
		s.log.Warn("send now: stop for commands", "session", cs.SessionID, "turn", cs.TurnID, "err", err)
		return nil, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err() // the turn ends CANCELLED, interrupted_by send_now
	case <-time.After(2 * time.Second):
		return nil, nil // not cancelled after all: the turn goes on
	}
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
	// The loop tells the calls it cuts that the turn ended for a message
	// (agent.ErrSendNow), not that anyone refused them.
	tr, err := s.turnCancel(ctx, sessionID, turnID, agent.ErrSendNow)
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

// What Claude Code 2.1.353 does with the rest of a response once a
// message sent now has moved its running call to the background (live,
// docs/cc-parity/captures/cc-2.1.353/tool-call-markers p7 and sj1): the
// calls that have not started do not run, each gets
// agent.RejectedSiblingText ("The user doesn't want to take this action
// right now. …"), no interruption is recorded and the turn goes on with
// the message. skipRest holds that for the round the move was made in.

// sendNowSkip sets or clears the watch's skipRest.
func (s *Services) sendNowSkip(w *sendNowWatch, on bool) {
	st := s.sendNowState()
	st.mu.Lock()
	w.skipRest = on
	st.mu.Unlock()
}

// sendNowSkipsCall reports whether a call about to start is skipped.
func (s *Services) sendNowSkipsCall(info agent.TurnInfo) bool {
	st := s.sendNowState()
	st.mu.Lock()
	defer st.mu.Unlock()
	w := st.watch[info.SessionID]
	return w != nil && w.turnID == info.TurnID && w.skipRest
}

// sendNowRoundEnded ends the skipping at the end of the tool round.
func (s *Services) sendNowRoundEnded(info agent.TurnInfo) {
	st := s.sendNowState()
	st.mu.Lock()
	if w := st.watch[info.SessionID]; w != nil && w.turnID == info.TurnID {
		w.skipRest = false
	}
	st.mu.Unlock()
}

// moveHolder moves the running tool call callID to the background without
// stopping it: a foreground shell becomes a managed process (BG-06), a
// foreground subagent a background one (agent.background). A moved
// process is remembered for turnID: turn.cancel ends it (D345-16).
//
// The subagent move is tried first: it only looks up the runs of the
// call, where the shell move waits up to 3 s for a command to register
// (a call that has not started its process yet). An Agent call (tool)
// never registers one: it is not tried for the shell move at all, or
// send now on a foreground subagent would move it only after that wait
// (D347-22); a subagent not started yet moves at a later check.
func (s *Services) moveHolder(ctx context.Context, sessionID, turnID, callID, tool string) bool {
	if strings.HasPrefix(tool, mcpToolPrefix) {
		// An MCP call becomes an MCP task (mcp_sendnow.go).
		return s.moveMCPHolder(ctx, sessionID, callID, tool)
	}
	if s.moveAgentHolder(ctx, sessionID, callID, procs.ViaSendNow) {
		return true
	}
	if m := ProcsOf(s); m != nil && tool != agentTool {
		p, err := m.BackgroundVia(ctx, sessionID, callID, procs.ViaSendNow)
		if err == nil {
			if p != nil && turnID != "" {
				st := s.sendNowState()
				st.mu.Lock()
				st.moved[turnID] = append(st.moved[turnID], p.ID)
				st.mu.Unlock()
			}
			return true
		}
		if !errors.Is(err, procs.ErrNotFound) {
			return false
		}
	}
	return s.moveAgentHolder(ctx, sessionID, callID, procs.ViaSendNow)
}

// stopSendNowMoved ends the commands send now moved to the background
// during turnID. It is called when the user stops the turn (Stop, Esc:
// turn.cancel): Claude Code 2.1.345 ends such a command with the turn,
// where before it kept running. A cancel that send now itself makes (the
// fall-back to an interrupt) stops nothing: the user asked to send, not
// to stop.
func (s *Services) stopSendNowMoved(ctx context.Context, turnID string) {
	st := s.sendNowState()
	st.mu.Lock()
	ids := st.moved[turnID]
	delete(st.moved, turnID)
	own := st.cut[turnID]
	if own {
		st.moved[turnID] = ids
	}
	st.mu.Unlock()
	m := ProcsOf(s)
	if own || m == nil {
		return
	}
	for _, id := range ids {
		if _, err := m.StopByUser(context.WithoutCancel(ctx), id, ""); err != nil && !errors.Is(err, procs.ErrNotFound) {
			s.log.Warn("send now: stop a moved command", "process", id, "error", err.Error())
		}
	}
}

// moveHolderVia is moveHolder with the reason of the move.
func (s *Services) moveHolderVia(ctx context.Context, sessionID, callID, tool, via string) bool {
	if s.moveAgentHolder(ctx, sessionID, callID, via) {
		return true // a subagent's call: no wait for a shell (moveHolder)
	}
	if m := ProcsOf(s); m != nil && tool != agentTool {
		_, err := m.BackgroundVia(ctx, sessionID, callID, via)
		if err == nil {
			return true
		}
		if !errors.Is(err, procs.ErrNotFound) {
			return false
		}
	}
	return s.moveAgentHolder(ctx, sessionID, callID, via)
}

// moveAgentHolder moves the foreground subagents of the call.
func (s *Services) moveAgentHolder(ctx context.Context, sessionID, callID, via string) bool {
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
		if res, err := am.Background(ctx, r.ChildSessionID, via); err == nil && res.Moved {
			moved = true
		}
	}
	return moved
}

// movableTool reports whether calls of the tool can move to the
// background once they run: Bash (a managed process) and task
// (a background subagent).
func movableTool(name string) bool { return name == "Bash" || name == agentTool }

// agentTool is the subagent tool's name (Agent).
const agentTool = builtin.TaskToolName

// ---- messages that move a running command (MSG-03) ----
//
// Claude Code 2.1.337 moves what a turn is running out of the way of a
// message in three more cases than a person's "send now":
//
//   - SendMessage to a running background subagent (the bundle's Fs,
//     send_message_delivery_forward): the recipient's running tool
//     call moves to the background at once, without an interrupt, and
//     the sender is told how many moved;
//   - a subagent's message or report queued behind a command that has
//     run for a minute (ari with Hxr; flag tengu_tranquil_gadget, off
//     without Anthropic's server: processes.move_for_agent_report);
//   - a person's message queued behind a command that waits by
//     sleeping (tMe; flag tengu_foamy_pond, off without the server:
//     processes.move_sleeping_for_message).
//
// The moved Bash call returns Claude Code's text ("Command was moved to
// the background (ID: …) so that a message that arrived while it was
// running can reach you; it was not interrupted.") and the fields
// backgroundedToDeliverMessage and, for the last two,
// backgroundedForAgentReport.

// agentReportAge is how long a command must have run before a
// subagent's message or report moves it (Claude Code's Hxr).
const agentReportAge = 60 * time.Second

// messageMoveTick is how often a session with a waiting message is
// looked at.
const messageMoveTick = time.Second

// runningCall returns the tool call the session's running agent turn
// executes ("" when it runs none or is held by a dialog).
func (s *Services) runningCall(ctx context.Context, sessionID string) (turnID string, ph livePhase, active bool) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil || sess.CurrentTurnID == "" {
		return "", livePhase{}, false
	}
	cur, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), sess.CurrentTurnID)
	if err != nil || !cur.Status.Active() || cur.Kind() != turn.KindAgent {
		return "", livePhase{}, false
	}
	if cur.Status == turn.WaitingForApproval {
		return cur.ID, livePhase{turnID: cur.ID}, true
	}
	return cur.ID, s.phase(sessionID, cur.ID), true
}

// forwardAgentMessage moves what the running background subagent toID
// is running to the background so that the message fromID just queued
// for it is read at once. ran is false when the rule does not apply
// (Claude Code then adds nothing to SendMessage's answer): the
// recipient is not a running background subagent or started in the
// foreground (moved to the background later; a resumed subagent starts
// in the background), background tasks are off, attachments are off
// (CLAUDE_CODE_DISABLE_ATTACHMENTS, or bare mode: CLAUDE_CODE_SIMPLE,
// --bare), nobody watches the session, or the sender is a foreground
// descendant of the recipient (the recipient waits for it).
func (s *Services) forwardAgentMessage(ctx context.Context, fromID, toID string) (moved int, ran bool) {
	am := s.Agents()
	if am == nil {
		return 0, false
	}
	run, err := am.runs.GetRunTx(ctx, s.db.SQL(), toID)
	if err != nil || run.Status != sqlite.RunRunning || !run.Background || am.startedInForeground(toID) {
		return 0, false
	}
	if s.backgroundTasksDisabled(toID) || s.Unattended(ctx, toID) || s.attachmentsDisabled(ctx, toID) {
		return 0, false
	}
	for w, n := fromID, 0; w != "" && n < 64; n++ {
		if w == toID {
			return 0, false
		}
		r, err := am.runs.GetRunTx(ctx, s.db.SQL(), w)
		if err != nil || r.Background {
			break
		}
		w = r.ParentSessionID
	}
	_, ph, active := s.runningCall(ctx, toID)
	if !active || ph.callID == "" {
		return 0, true
	}
	if m := ProcsOf(s); m != nil && ph.tool == "Bash" {
		if _, _, ok := m.ForegroundCall(toID, ph.callID); !ok {
			// The command has not registered its process yet: it moves
			// as soon as it has (the request waits for it).
			go func() {
				c := s.execCtx
				if c == nil {
					c = context.Background()
				}
				_, _ = m.BackgroundVia(c, toID, ph.callID, procs.ViaAgentMessage)
			}()
			return 0, true
		}
	}
	if s.moveHolderVia(ctx, toID, ph.callID, ph.tool, procs.ViaAgentMessage) {
		return 1, true
	}
	return 0, true
}

// simpleMode reports Claude Code's simple mode for a session:
// CLAUDE_CODE_SIMPLE in its environment, or bare mode (--bare sets it).
func (s *Services) simpleMode(ctx context.Context, sessionID string) bool {
	return EnvTruthy(s.SessionEnvLookup(ctx, sessionID), envSimple) || s.ReducedMode(ctx, sessionID) == ReducedBare
}

// envDisableAttachments is Claude Code's CLAUDE_CODE_DISABLE_ATTACHMENTS
// (envx alias SXH_DISABLE_ATTACHMENTS).
const envDisableAttachments = "CLAUDE_CODE_DISABLE_ATTACHMENTS"

// attachmentsDisabled is Claude Code's qFn (2.1.337:
// Boolean(CLAUDE_CODE_DISABLE_ATTACHMENTS || CLAUDE_CODE_SIMPLE)): any
// non-empty CLAUDE_CODE_DISABLE_ATTACHMENTS in the session's
// environment, or simple mode. With it a SendMessage moves nothing the
// recipient is running (the bundle's aVo) and the "@" mentions of a
// prompt stay the text the user typed (mentions.go).
func (s *Services) attachmentsDisabled(ctx context.Context, sessionID string) bool {
	if lookup := s.SessionEnvLookup(ctx, sessionID); lookup != nil {
		if v, _ := lookup(envDisableAttachments); v != "" {
			return true
		}
	}
	return s.simpleMode(ctx, sessionID)
}

// ForwardText is what Claude Code's SendMessage adds to its answer
// after forwardAgentMessage ("" when the rule did not apply).
func ForwardText(moved int, ran bool) string {
	switch {
	case !ran:
		return ""
	case moved == 0:
		return " Sending this moved nothing it is running to the background just now, so the message waits for that round unless something moves sooner."
	case moved == 1:
		return " Moved 1 running tool call to the background without stopping it, so that round no longer waits for it."
	}
	return fmt.Sprintf(" Moved %d running tool calls to the background without stopping them, so that round no longer waits for them.", moved)
}

// watchMessageMove looks at a session that just got a message queued
// behind its running turn, until the turn ends or nothing waits: a
// subagent's message or report moves a command that has run for a
// minute, a person's message a command that sleeps. Both rules are off
// by default (see above). One watcher runs per session.
func (s *Services) watchMessageMove(sessionID string) {
	c := s.cfg.Processes
	if !c.MoveForAgentReport && !c.MoveSleepingForMessage {
		return
	}
	st := s.sendNowState()
	st.mu.Lock()
	if st.auto == nil {
		st.auto = map[string]bool{}
	}
	if st.auto[sessionID] {
		st.mu.Unlock()
		return
	}
	st.auto[sessionID] = true
	st.mu.Unlock()
	go func() {
		defer func() {
			st.mu.Lock()
			delete(st.auto, sessionID)
			st.mu.Unlock()
		}()
		ctx := s.execCtx
		if ctx == nil {
			ctx = context.Background()
		}
		tick := time.NewTicker(messageMoveTick)
		defer tick.Stop()
		for !s.messageMoveStep(ctx, sessionID) {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

// messageMoveStep runs one check of watchMessageMove; true when the
// watch is over.
func (s *Services) messageMoveStep(ctx context.Context, sessionID string) bool {
	if s.ShuttingDown() || s.backgroundTasksDisabled(sessionID) {
		return true
	}
	_, ph, active := s.runningCall(ctx, sessionID)
	if !active {
		return true
	}
	fromAgent, fromPerson := s.waitingMessages(ctx, sessionID)
	if !fromAgent && !fromPerson {
		return true
	}
	m := ProcsOf(s)
	if m == nil || ph.callID == "" || ph.tool != "Bash" {
		return false
	}
	command, startedAt, ok := m.ForegroundCall(sessionID, ph.callID)
	if !ok {
		return false
	}
	c := s.cfg.Processes
	switch {
	case fromPerson && c.MoveSleepingForMessage && procs.Sleeping(command):
		_, _ = m.BackgroundVia(ctx, sessionID, ph.callID, procs.ViaSleep)
	case fromAgent && c.MoveForAgentReport && time.Since(startedAt) >= agentReportAge:
		_, _ = m.BackgroundVia(ctx, sessionID, ph.callID, procs.ViaAgentReport)
	}
	return false
}

// waitingMessages reports what waits behind the session's running
// turn: a message or report of an agent (a pending agent message, a
// queued notification of a subagent), a person's prompt.
func (s *Services) waitingMessages(ctx context.Context, sessionID string) (fromAgent, fromPerson bool) {
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return false, false
	}
	for _, q := range queued {
		switch {
		case midTurnEligible(q):
			fromPerson = true
		case q.Metadata[turn.MetaSource] == SourceSubagent || q.Metadata[turn.MetaSource] == SourceMessage:
			fromAgent = true
		}
	}
	if am := s.Agents(); am != nil && !fromAgent {
		if n, err := am.msgs.PendingCountTx(ctx, s.db.SQL(), sessionID); err == nil && n > 0 {
			fromAgent = true
		}
	}
	return fromAgent, fromPerson
}
