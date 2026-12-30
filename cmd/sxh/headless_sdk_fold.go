package main

// Messages the SDK host sends while a turn works (Claude Code 2.1.351,
// live: docs/cc-parity/captures/cc-2.1.351/sdkctl sdk2-rq2, sdk3-rq3,
// sdk3-join, sdk3-fold-int).
//
// Claude Code keeps them in its command queue. The running turn takes
// the queued prompts in after its next tool result ("The user sent a new
// message while you were working:"): command_lifecycle started, the
// status "requesting" names every uuid, the taken message is completed
// (or cancelled, when the turn is interrupted) before the turn's result,
// and the result's user_message_uuids names them all. When the turn ends
// first, the queued prompts start one turn together. An interrupt that
// crosses with the taking of a message sent with
// requeue_if_interrupted_within_ms puts that message back
// (interrupt_requeue_taken_v1): lifecycle queued again, the answer's
// still_queued and put_back, and the message runs next in a turn of its
// own.
//
// sxh -p hands such a message to the daemon's queue at once (turn.submit
// queue), where the daemon's mid-turn delivery does the same
// (turn.queued_delivered, docs/protocol/turns.md), and follows the
// queue's turns as the run's next turns. The put-back is turn.cancel
// {put_back} (turn.queued_put_back).

import (
	"context"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// requeueMaxMS is the longest requeue_if_interrupted_within_ms ("above
// 10000 it counts as 10000").
const requeueMaxMS = 10000

// sdkFold is a message the running turn took in.
type sdkFold struct {
	uuid   string
	queued string // the daemon's queued turn that carried it
	// atStart: it joined the turn at its start (the queued prompts start
	// one turn together); its lifecycle ends after the result, as the
	// message that started the turn. Else it was taken mid-turn and its
	// lifecycle ends before the result.
	atStart   bool
	requeueMS int
	// requestAt: when the turn announced the model request that carries
	// it (zero until then); answered: the model's reply began.
	requestAt time.Time
	answered  bool
}

// sdkInterruptWait is an interrupt whose answer waits for the daemon's
// word on the put-back.
type sdkInterruptWait struct {
	id    string
	uuid  string
	still []string
	done  bool
}

// requeueOf reads requeue_if_interrupted_within_ms: a whole number of
// milliseconds from 1, at most 10000; 0 when the field is absent or not
// such a number, or the message has no uuid.
func requeueOf(msg map[string]any) int {
	if id, _ := msg["uuid"].(string); id == "" {
		return 0
	}
	f, ok := msg["requeue_if_interrupted_within_ms"].(float64)
	if !ok || f < 1 || f != float64(int64(f)) {
		return 0
	}
	if f > requeueMaxMS {
		return requeueMaxMS
	}
	return int(f)
}

// presubmit hands the user messages that wait behind the running turn
// to the daemon's queue, in order, up to the first one the daemon cannot
// take as a plain prompt (a slash command runs here, at its turn).
func (c *sdkCtl) presubmit(ctx context.Context) {
	c.submitMu.Lock()
	defer c.submitMu.Unlock()
	for {
		c.mu.Lock()
		if c.turn == "" || !c.live || c.ended || !c.caps.Gate(daemonlink.GateTurnQueue) {
			c.mu.Unlock()
			return
		}
		idx := -1
		for i := range c.queue {
			u := &c.queue[i]
			if u.adopt != "" || u.turnID != "" {
				continue
			}
			if u.text == "" || u.local || u.held {
				break
			}
			idx = i
			break
		}
		if idx < 0 {
			c.mu.Unlock()
			return
		}
		n, text, images := c.queue[idx].n, c.queue[idx].text, c.queue[idx].images
		c.mu.Unlock()
		tr, err := c.link.Submit(ctx, c.sid, text, daemonlink.SubmitOptions{IdempotencyKey: newKey(), Queue: true, Images: images, MaxTurns: c.maxTurns})
		c.mu.Lock()
		for i := range c.queue {
			if c.queue[i].n != n {
				continue
			}
			if err != nil {
				c.queue[i].held = true // it runs at its turn
			} else {
				c.queue[i].turnID = tr.ID
				c.ours[tr.ID] = true
			}
		}
		c.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// takeQueued removes and returns the waiting message the daemon's
// queued turn id carries.
func (c *sdkCtl) takeQueued(id string) (sdkUser, bool) {
	for i, u := range c.queue {
		if u.turnID == id && id != "" {
			c.queue = append(c.queue[:i:i], c.queue[i+1:]...)
			return u, true
		}
	}
	return sdkUser{}, false
}

// sdkEvent follows the session's events for the queue: the start of a
// queued turn (its cursor), a message the running turn took, a message
// put back, and the model's reply.
func (r headlessRun) sdkEvent(e state.Event, turnID string) {
	c := r.sdk
	if c == nil {
		return
	}
	switch e.Type {
	case "turn.started":
		var p struct {
			TurnID string   `json:"turn_id"`
			Joined []string `json:"joined"`
		}
		if e.Decode(&p) != nil || p.TurnID == "" {
			return
		}
		c.mu.Lock()
		for i := range c.queue {
			if c.queue[i].turnID == p.TurnID && c.queue[i].after == 0 {
				c.queue[i].after = e.Sequence - 1
			}
		}
		c.mu.Unlock()
		if p.TurnID != turnID {
			return
		}
		// The queued prompts that start the turn with it, then the
		// turn's init (Claude Code 2.1.351, sdk3-join: started,
		// started, then the init that names both).
		for _, id := range p.Joined {
			r.sdkTake(id, turnID, true)
		}
		r.sdkInit()
	case "turn.queued_delivered":
		var p struct {
			TurnID    string `json:"turn_id"`
			Queued    string `json:"queued_turn_id"`
			Delivered string `json:"delivered"`
			Iteration int    `json:"iteration"`
		}
		if e.Decode(&p) != nil || p.TurnID != turnID || turnID == "" {
			return
		}
		if !r.sdkTake(p.Queued, turnID, p.Delivered != "mid_turn") {
			return
		}
		// The request that carries it may have been announced already:
		// the daemon's live events are not ordered against its stored
		// ones (docs/protocol/turns.md §2).
		c.mu.Lock()
		late := p.Delivered == "mid_turn" && p.Iteration > 0 && c.reqIter >= p.Iteration
		held := c.heldReq
		if held != nil && c.waitsFor(held.took) {
			held = nil // another of its messages is still to be read
		} else if held != nil {
			c.heldReq = nil
		}
		c.mu.Unlock()
		switch {
		case held != nil:
			// The request that was announced first: its line, now that
			// its messages are the turn's.
			c.requesting(held.iter)
			r.ccRequesting(held.e)
		case late:
			// A daemon that does not say what a request takes
			// (model_requesting_took): the line again, with the message.
			c.requesting(p.Iteration)
			r.ccRequesting(e)
		}
	case "turn.queued_put_back":
		var p struct {
			TurnID string `json:"turn_id"`
			From   string `json:"from_turn_id"`
			Queued string `json:"queued_turn_id"`
		}
		if e.Decode(&p) != nil || p.TurnID != turnID || turnID == "" {
			return
		}
		c.mu.Lock()
		var back *sdkFold
		for i := range c.folded {
			if c.folded[i].queued == p.From {
				f := c.folded[i]
				back = &f
				c.folded = append(c.folded[:i:i], c.folded[i+1:]...)
				break
			}
		}
		var w *sdkInterruptWait
		if back != nil {
			// Back at the front of the queue, under the same uuid; it
			// is not put back a second time.
			c.nextN++
			u := sdkUser{n: c.nextN, uuid: back.uuid, turnID: p.Queued, text: "-"}
			c.queue = append([]sdkUser{u}, c.queue...)
			c.ours[p.Queued] = true
			delete(c.turns, back.uuid)
			if c.intWait != nil && !c.intWait.done {
				w = c.intWait
				w.done = true
			}
		}
		c.mu.Unlock()
		if back == nil {
			return
		}
		if r.cc != nil {
			kept := r.cc.userUUIDs[:0]
			for _, id := range r.cc.userUUIDs {
				if id != back.uuid {
					kept = append(kept, id)
				}
			}
			r.cc.userUUIDs = kept
			if !r.cc.startNamed {
				r.cc.userUUID = ""
				if n := len(kept); n > 0 {
					r.cc.userUUID = kept[n-1]
				}
			}
		}
		c.lifecycle(back.uuid, "queued")
		if w != nil {
			c.success(w.id, map[string]any{"still_queued": append([]string{back.uuid}, w.still...), "put_back": []string{back.uuid}})
		}
	case "message.started", "message.delta", "agent.thinking":
		var p struct {
			TurnID string `json:"turn_id"`
		}
		if e.Decode(&p) != nil || p.TurnID != turnID {
			return
		}
		c.mu.Lock()
		for i := range c.folded {
			c.folded[i].answered = true
		}
		c.mu.Unlock()
	}
}

// replayOf is a user message as --replay-user-messages writes it back.
func (c *sdkCtl) replayOf(u sdkUser) map[string]any {
	msg := u.msg
	msg["session_id"] = c.sid
	if _, ok := msg["parent_tool_use_id"]; !ok {
		msg["parent_tool_use_id"] = nil
	}
	if _, ok := msg["uuid"]; !ok {
		msg["uuid"] = ccUUID(c.sid, "replay", u.line)
	}
	msg["isReplay"] = true
	return msg
}

// requesting notes the model request the turn announces: the time of a
// taken message's requeue window runs from here.
func (c *sdkCtl) requesting(iteration int) {
	if c == nil {
		return
	}
	now := time.Now()
	c.mu.Lock()
	if iteration > c.reqIter {
		c.reqIter = iteration
	}
	for i := range c.folded {
		if c.folded[i].requestAt.IsZero() {
			c.folded[i].requestAt = now
		}
	}
	c.mu.Unlock()
}

// putBackCandidate is the message an interrupt puts back: the last one
// the turn took in mid-turn, sent with requeue_if_interrupted_within_ms,
// whose model request was announced no longer ago than that and has not
// begun to be answered. Call with c.mu held.
func (c *sdkCtl) putBackCandidate(now time.Time) *sdkFold {
	n := len(c.folded)
	if n == 0 {
		return nil
	}
	f := &c.folded[n-1]
	if f.atStart || f.requeueMS <= 0 || f.uuid == "" || f.answered {
		return nil
	}
	if !f.requestAt.IsZero() && now.Sub(f.requestAt) > time.Duration(f.requeueMS)*time.Millisecond {
		return nil
	}
	return f
}

// endFolds ends the lifecycle of the messages the turn took in mid-turn,
// before its result (Claude Code 2.1.351: "a command folded into an
// already-in-flight turn emits 'completed' BEFORE that turn's result
// frame"), and answers an interrupt still waiting for a put-back that
// did not happen.
func (c *sdkCtl) endFolds(interrupted bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	var mid, kept []sdkFold
	for _, f := range c.folded {
		if f.atStart {
			kept = append(kept, f)
		} else {
			mid = append(mid, f)
		}
	}
	c.folded = kept
	c.mu.Unlock()
	c.answerWaiting()
	st := "completed"
	if interrupted {
		st = "cancelled"
	}
	for _, f := range mid {
		c.lifecycle(f.uuid, st)
	}
}

// answerWaiting answers an interrupt that still waits for the daemon's
// word on a put-back: the turn ended and nothing was put back.
func (c *sdkCtl) answerWaiting() {
	if c == nil {
		return
	}
	c.mu.Lock()
	var w *sdkInterruptWait
	if c.intWait != nil && !c.intWait.done {
		w = c.intWait
		w.done = true
	}
	c.mu.Unlock()
	if w != nil {
		c.success(w.id, map[string]any{"still_queued": orEmpty(w.still)})
	}
}

// cancelQueuedTurns takes the given waiting messages out of the daemon's
// queue.
func (c *sdkCtl) cancelQueuedTurns(ctx context.Context, us []sdkUser) {
	for _, u := range us {
		if u.turnID != "" {
			_ = c.link.Cancel(context.WithoutCancel(ctx), c.sid, u.turnID)
		}
	}
}

// dropQueued ends the run's hold on the daemon's queue: what still waits
// there when the run ends would run with nobody reading it.
func (c *sdkCtl) dropQueued(ctx context.Context) {
	c.submitMu.Lock()
	defer c.submitMu.Unlock()
	c.mu.Lock()
	left := append([]sdkUser(nil), c.queue...)
	c.mu.Unlock()
	c.cancelQueuedTurns(ctx, left)
}

// plainPrompt reports a message text the daemon's queue can carry: not
// empty and not a slash command of the print run.
func plainPrompt(text string, noSlash bool) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if _, _, ok := slashLine(strings.TrimSpace(text)); ok && !noSlash {
		return false
	}
	return true
}

// carries reports a turn of the daemon's queue that carries a waiting
// message of the run.
func (c *sdkCtl) carries(id string) bool {
	if c == nil || id == "" {
		return false
	}
	c.submitMu.Lock()
	defer c.submitMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, u := range c.queue {
		if u.turnID == id {
			return true
		}
	}
	return false
}

// turnOver notes that the running turn ended (the run may still wait
// for its background work): no further message goes to the daemon's
// queue, and those already there count as done for the wait.
func (c *sdkCtl) turnOver(done map[string]bool) {
	if c == nil {
		return
	}
	c.submitMu.Lock()
	defer c.submitMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.live = false
	for _, u := range c.queue {
		if u.turnID != "" {
			done[u.turnID] = true
		}
	}
}

// sdkTake notes that the running turn took the waiting message the
// daemon's queued turn id carried (atStart: as one of the prompts that
// start it): it leaves the queue, its lifecycle says started, and the
// turn's lines name its uuid. False when the run has no such message.
func (r headlessRun) sdkTake(queued, turnID string, atStart bool) bool {
	c := r.sdk
	c.mu.Lock()
	u, ok := c.takeQueued(queued)
	if ok {
		c.folded = append(c.folded, sdkFold{uuid: u.uuid, queued: queued, atStart: atStart, requeueMS: u.requeueMS})
		if u.uuid != "" {
			c.turns[u.uuid] = turnID
		}
	}
	c.mu.Unlock()
	if !ok {
		return false
	}
	if c.replay && u.msg != nil {
		r.emitReplay(c.replayOf(u))
	}
	if !u.begun {
		c.lifecycle(u.uuid, "started")
	}
	if r.cc != nil && u.uuid != "" {
		if len(r.cc.userUUIDs) == 0 && r.cc.userUUID != "" {
			r.cc.userUUIDs = []string{r.cc.userUUID}
		}
		r.cc.userUUIDs = append(r.cc.userUUIDs, u.uuid)
		if atStart {
			// The prompts that start a turn together: the result
			// names the last (Claude Code 2.1.351, sdk3-join).
			r.cc.userUUID = u.uuid
			r.cc.startNamed = true
		} else if !r.cc.startNamed {
			// The turn's own message has no uuid: the lines from here
			// on name the last it took in, the next assistant line
			// included (2.1.358, live 2026-12-30).
			r.cc.userUUID = u.uuid
			r.cc.uuidOnAssistant, r.cc.uuidOnStart = false, false
		}
	}
	return true
}

// sdkInit writes the turn's init when it is still due (Claude Code
// writes it as it takes the message, probe3).
func (r headlessRun) sdkInit() {
	if r.sdk == nil || r.cc == nil || r.cc.initDone || r.cc.init == nil {
		return
	}
	r.cc.initDone = true
	init := r.cc.init()
	r.cc.init = nil
	r.emit(init)
}

// sdkHeldRequest is a model.requesting whose status line waits for the
// messages the request takes.
type sdkHeldRequest struct {
	e    state.Event
	iter int
	took []string
}

// waitsFor reports whether one of the queued turns is a message of this
// host that the run has not taken yet (c.mu held).
func (c *sdkCtl) waitsFor(queued []string) bool {
	for _, id := range queued {
		for _, u := range c.queue {
			if u.turnID == id && id != "" {
				return true
			}
		}
	}
	return false
}

// sdkHoldRequest keeps the announcement of a model request back when the
// request takes a message of this host whose stored event
// (turn.queued_delivered) the run has not read: the daemon's live events
// are not ordered against its stored ones (docs/protocol/turns.md §2),
// and on a busy machine the announcement came first, so the status line
// named one message where Claude Code 2.1.358 names both (parity run
// sdk/foldint, system/status#2 user_message_uuids). The line is written
// when the last of those messages is taken (sdkEvent). It reports
// whether the announcement is held.
func (r headlessRun) sdkHoldRequest(e state.Event, iter int) bool {
	c := r.sdk
	if c == nil {
		return false
	}
	var p struct {
		Took []string `json:"took"`
	}
	if e.Decode(&p) != nil || len(p.Took) == 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.waitsFor(p.Took) {
		return false
	}
	c.heldReq = &sdkHeldRequest{e: e, iter: iter, took: p.Took}
	return true
}

// holding reports whether a request's line waits for a stored event.
// The live events read meanwhile (the response's first pieces can
// overtake that stored event too) are kept for after the line.
func (c *sdkCtl) holding() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.heldReq != nil
}
