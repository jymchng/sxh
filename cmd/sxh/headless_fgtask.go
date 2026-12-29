package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// fgTaskAfter is how long a Bash command runs in the foreground before
// stream-json says so. Claude Code 2.1.358 (live, parity run oddbash and
// a probe of 2026-12-29): a command that ended after 2.4 s has no line;
// `sleep 3.4`, `sleep 4; exit 3` and a loop that prints every half
// second each have a system/task_started line 3.0 s after the call
// (is_backgrounded false, task_type "local_bash", the description the
// call gave or its command) and, right before the call's result, a
// system/task_notification (status completed, or failed for an exit
// code other than 0; output_file ""; summary the description;
// duration_ms). There is no task_updated and no
// background_tasks_changed for it.
var fgTaskAfter = 3 * time.Second

// fgTask is a Bash call that runs in the foreground.
type fgTask struct {
	desc      string
	began     time.Time
	timer     *time.Timer
	announced bool // task_started is written
	// process: the command's process id (tool.output process_id,
	// feature tool_output_process_id): the task's id, which a command
	// that moves to the background keeps. Without it the id is derived
	// from the call.
	process string
}

// id is the task id of the command.
func (t *fgTask) id(sid, callID string) string {
	if t.process != "" {
		return t.process
	}
	return fgTaskID(sid, callID)
}

// fgProcess notes the process id of a foreground command.
func (r headlessRun) fgProcess(callID, process string) {
	if r.cc == nil || r.cc.fg == nil || process == "" || r.cc.fg.ended[callID] {
		return
	}
	if t := r.cc.fg.byCall[callID]; t != nil {
		if !t.announced {
			t.process = process
		}
		return
	}
	// The command began before the daemon said that its call runs.
	r.cc.fg.process[callID] = process
}

// fgTasks are the run's foreground commands by call id. due carries the
// call ids whose fgTaskAfter passed, for the run's event loop (the lines
// are written there, never from the timer's goroutine).
type fgTasks struct {
	byCall map[string]*fgTask
	due    chan string
	// process: the process ids told before their call was seen to run.
	process map[string]string
	// ended: the calls whose result was written, or that went on in the
	// background. The daemon's word that a call runs is not ordered
	// against its result: one that comes later must not begin the
	// command again, which would write a task_started line that nothing
	// ends.
	ended map[string]bool
}

func newFgTasks() *fgTasks {
	return &fgTasks{byCall: map[string]*fgTask{}, due: make(chan string, 16), process: map[string]string{}, ended: map[string]bool{}}
}

// fgTaskID is the task id of a foreground command: "b" and eight
// characters, as Claude Code's (its are random).
func fgTaskID(sid, callID string) string {
	return "b" + strings.ReplaceAll(ccUUID(sid, "fg-task", callID), "-", "")[:8]
}

// fgBegin notes that the main conversation's Bash call began to run in
// the foreground (agent.progress, phase tool_call).
//
// The announcement is not ordered against the call's stored item: the
// command's description is read when the line is written (fgDue), and
// background is the announcement's own word of run_in_background.
func (r headlessRun) fgBegin(callID string, background bool) {
	if r.cc == nil || r.cc.fg == nil || callID == "" || background || r.cc.fg.byCall[callID] != nil || r.cc.fg.ended[callID] {
		return
	}
	fg := r.cc.fg
	t := &fgTask{began: time.Now(), process: fg.process[callID]}
	delete(fg.process, callID)
	t.timer = time.AfterFunc(fgTaskAfter, func() {
		select {
		case fg.due <- callID:
		default: // the loop is not reading: the line is left out
		}
	})
	fg.byCall[callID] = t
}

// fgDue writes the task_started line of a command that still runs.
func (r headlessRun) fgDue(callID string) {
	t := r.cc.fg.byCall[callID]
	if t == nil || t.announced {
		return
	}
	var in struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		Background  bool   `json:"run_in_background"`
	}
	_ = json.Unmarshal(r.cc.calls[callID].input, &in)
	if in.Background {
		return
	}
	t.desc = firstOf(in.Description, in.Command)
	t.announced = true
	now := time.Now()
	id := t.id(r.sid, callID)
	r.emit(map[string]any{"type": "system", "subtype": "task_started", "task_id": id, "run_id": id,
		"tool_use_id": callID, "description": t.desc, "is_backgrounded": false, "task_type": "local_bash",
		"uuid": ccUUID(r.sid, "task_started", id), "session_id": r.sid, "written_at": ccTime(now)})
}

// fgMoved closes a foreground command that goes on in the background
// as process. It reports whether the task is already known by that id
// (task_started was written with it): the caller then writes a
// task_updated with is_backgrounded instead of a second task_started,
// as Claude Code 2.1.358 does (live, a `sleep 7` with a timeout of
// 4.5 s: task_started is_backgrounded false at 3 s,
// background_tasks_changed and task_updated {is_backgrounded: true}
// when it moves, then the task's usual end lines, one task id
// throughout).
func (r headlessRun) fgMoved(callID, process string) bool {
	if r.cc == nil || r.cc.fg == nil {
		return false
	}
	r.cc.fg.ended[callID] = true
	t := r.cc.fg.byCall[callID]
	if t == nil {
		return false
	}
	delete(r.cc.fg.byCall, callID)
	t.timer.Stop()
	return t.announced && t.process == process
}

// fgEnd closes a foreground command: its task_notification when
// task_started was written, before the call's result.
func (r headlessRun) fgEnd(callID string, failed bool) {
	if r.cc == nil || r.cc.fg == nil {
		return
	}
	delete(r.cc.fg.process, callID)
	r.cc.fg.ended[callID] = true
	t := r.cc.fg.byCall[callID]
	if t == nil {
		return
	}
	delete(r.cc.fg.byCall, callID)
	t.timer.Stop()
	if !t.announced {
		return
	}
	status := "completed"
	if failed {
		status = "failed"
	}
	now := time.Now()
	id := t.id(r.sid, callID)
	r.emit(map[string]any{"type": "system", "subtype": "task_notification", "task_id": id, "run_id": id,
		"tool_use_id": callID, "status": status, "output_file": "", "summary": t.desc,
		"duration_ms": now.Sub(t.began).Milliseconds(),
		"uuid":        ccUUID(r.sid, "task_notification", id, fmt.Sprint(now.UnixNano())), "session_id": r.sid, "written_at": ccTime(now)})
}
