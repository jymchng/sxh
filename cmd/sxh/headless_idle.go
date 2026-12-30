package main

import (
	"context"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// A run whose input is a stream (--input-format stream-json) writes a
// turn's result at once and goes on while its input is open, or after
// it was closed, for as long as background work of the session runs
// (Claude Code 2.1.358, live, parity runs oddagent/sdk, sdk-second and
// sdk-close): a background agent's lines as they happen, its
// task_updated and task_notification, and the turn that answers the
// notification, with an init and a result of its own and no
// command_lifecycle. A message of the host is taken at once; what the
// agent does meanwhile is written among that turn's lines.
//
// Between two turns the run is "idle": it reads the session's events
// from the last one its last turn read, so that nothing between the two
// is lost, and waits as print mode waits after its one turn (bgWait).

// followIdle follows the session's background work until none is left
// or the host sent a message. It is a no-op for a run that started no
// background work.
func (r headlessRun) followIdle(ctx context.Context, sigs <-chan os.Signal) int {
	if !r.followBG || r.cc == nil || !r.cc.bgEver {
		return exitOK
	}
	idle := r
	idle.idle, idle.waitBackground = true, true
	return idle.run(ctx, "", sigs)
}

// startedTurn is the id of the turn whose start e reports, "" for
// another event and for a scheduled task's fire (watchScheduled takes
// those).
func startedTurn(e state.Event) string {
	if e.Type != "turn.started" {
		return ""
	}
	var p struct {
		TurnID string `json:"turn_id"`
		Source string `json:"source"`
	}
	if e.Decode(&p) != nil || p.Source == "schedule" {
		return ""
	}
	return p.TurnID
}

// lastSeen is the sequence of the last event the run read.
func (c *sdkCtl) lastSeen() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastSeq
}

// oursInto marks the turns the run ran or followed as done.
func (c *sdkCtl) oursInto(done map[string]bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.ours {
		done[id] = true
	}
	for id := range c.adopted {
		done[id] = true
	}
}

// queued reports whether a message of the host, or a turn the daemon
// started by itself, waits for the turn loop.
func (c *sdkCtl) queued() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.queue) > 0 && !c.behind || c.ended
}

func (c *sdkCtl) isBehind() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.behind
}

// exitBehind is what a run returns whose message the daemon queued
// behind a turn it had started by itself (waitBehind): no exit status.
const exitBehind = -2

// waitBehind puts the running message back at the front of the queue,
// carried by the daemon's queued turn id: the notification of ended
// background work started a turn of its own just before the message was
// submitted. The idle run follows that turn first (queued says nothing
// waits until it has begun to), and the message's turn after it.
func (c *sdkCtl) waitBehind(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		return
	}
	u := *c.running
	u.turnID, u.after, u.begun = id, 0, true
	c.running, c.turn, c.live, c.behind = nil, "", false, true
	c.queue = append([]sdkUser{u}, c.queue...)
	c.ours[id] = true
}

// A run starts from a snapshot of its session, which tells nothing of
// its background work (subagents, commands, monitors, workflows,
// schedules): the state learns of it from the events. The runs of an
// input stream therefore share one state, so that a later run (the next
// message's, or the one between two messages) knows what an earlier run
// saw start, and waits for it. A run that did not know gave up on an
// agent that worked for longer than bgWaitGrace (found by repeating the
// parity scenario oddagent on two cores).

// streamState is the state of the run: the stream's, with shared true
// when an earlier run used it, or a new one (print mode, share false).
func (c *ccOut) streamState(share bool) (s *state.Session, shared bool) {
	if c == nil || !share {
		return state.New(), false
	}
	if c.state == nil {
		c.state = state.New()
		return c.state, false
	}
	return c.state, true
}

// backgroundEvent reports an event about background work, which a
// snapshot does not carry.
func backgroundEvent(typ string) bool {
	for _, p := range []string{"subagent.", "process.", "monitor.", "workflow.", "schedule.", "mcp.task"} {
		if strings.HasPrefix(typ, p) {
			return true
		}
	}
	return false
}

// rewoundTask records (on true) that a rewind stops the command id and
// writes its lines itself, or takes that back; endedByRewind reports
// it to the run that reads the command's end between two turns, which
// then writes none.
func (c *sdkCtl) rewoundTask(id string, on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rewound == nil {
		c.rewound = map[string]bool{}
	}
	if on {
		c.rewound[id] = true
	} else {
		delete(c.rewound, id)
	}
}

func (c *sdkCtl) endedByRewind(id string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rewound[id]
}

// processOf is the command an event is about, "" for another event.
func processOf(e state.Event) string {
	if !strings.HasPrefix(e.Type, "process.") {
		return ""
	}
	var p struct {
		ID string `json:"process_id"`
	}
	_ = e.Decode(&p)
	return p.ID
}
