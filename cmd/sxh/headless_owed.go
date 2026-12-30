package main

import (
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.358 ends a run within 50 ms of its last result, also
// when background work ended just before (live: -p and an input stream,
// a command that ended during the turn, 0.3 s after its result, and one
// whose notification's turn had just run; docs/cc-parity/knowledge/15,
// "The end of the input and background work"). It holds the
// notification in its own queue; here the daemon records the end of the
// work first and queues the notification after it, so a run that read
// the end must wait for the notification: bgWaitGrace, which a run that
// has seen every notification it waits for need not sit out.

// owedNotices follows which ended background work still owes the
// session its notification turn. The runs of an input stream share it
// (ccOut.owed): the end can be read in one run and the turn in the next.
type owedNotices struct {
	// quiet: work that ends without a notification: a command whose
	// process.started says notify_on_exit false, a monitor's command (the
	// monitor's own notices are queued before its end is recorded), a
	// foreground subagent.
	quiet map[string]bool
	owed  map[string]bool // ended, notification not seen
	told  map[string]bool // named by a queued or started turn
	// unsure: something ran whose notifications are not followed one by
	// one (an agent team's mail).
	unsure bool
}

// noticeKeys are the metadata of a notification's turn that name the
// work it is about.
var noticeKeys = []string{"process_id", "mcp_task_id", "child_session_id", "workflow_task_id"}

// note reads an event already applied to s.
func (o *owedNotices) note(s *state.Session, e state.Event) {
	if o == nil {
		return
	}
	if o.quiet == nil {
		o.quiet, o.owed, o.told = map[string]bool{}, map[string]bool{}, map[string]bool{}
	}
	var p struct {
		Process    string `json:"process_id"`
		ID         string `json:"id"`
		Child      string `json:"child_session_id"`
		Task       string `json:"task_id"`
		Turn       string `json:"turn_id"`
		StartedBy  string `json:"started_by"`
		Notify     *bool  `json:"notify_on_exit"`
		Background *bool  `json:"background"`
		Teammate   bool   `json:"teammate"`
	}
	ends := func(id string) {
		if id != "" && !o.told[id] && !o.quiet[id] {
			o.owed[id] = true
		}
	}
	switch e.Type {
	case "process.started":
		if e.Decode(&p) == nil && (p.StartedBy == procOfMonitor || p.Notify != nil && !*p.Notify) {
			o.quiet[firstOf(p.Process, p.ID)] = true
		}
	case "process.exited":
		if e.Decode(&p) == nil {
			ends(firstOf(p.Process, p.ID))
		}
	case "mcp.task_ended", "workflow.ended":
		if e.Decode(&p) == nil {
			ends(p.Task)
		}
	case "subagent.started":
		if e.Decode(&p) != nil || p.Child == "" {
			return
		}
		o.unsure = o.unsure || p.Teammate
		delete(o.told, p.Child) // resumed: it will report again
		if p.Background != nil && !*p.Background {
			o.quiet[p.Child] = true // its caller waits for it
		} else {
			delete(o.quiet, p.Child)
		}
	case "subagent.backgrounded":
		if e.Decode(&p) == nil {
			delete(o.quiet, p.Child)
		}
	case "subagent.completed":
		if e.Decode(&p) == nil {
			ends(p.Child)
		}
	case "turn.queued", "turn.started":
		if e.Decode(&p) != nil {
			return
		}
		t := e.Turn
		if t == nil {
			t = s.Turn(p.Turn)
		}
		if t == nil {
			return
		}
		// A notice about work that goes on (a command that is quiet or
		// waits for input, an agent that waits) is not the one of its end.
		if tr := t.Metadata["trigger"]; t.Metadata["status"] == "waiting" ||
			t.Metadata["process_id"] != "" && tr != "process_exit" && tr != "process_deadline" {
			return
		}
		for _, k := range noticeKeys {
			if id := t.Metadata[k]; id != "" {
				delete(o.owed, id)
				o.told[id] = true
			}
		}
	}
}

// settled reports that no notification is still to come: the run can end
// without the grace. A notification that never comes (a command the
// model stopped, whose result it read itself) keeps the grace.
func (o *owedNotices) settled() bool {
	return o != nil && !o.unsure && len(o.owed) == 0
}
