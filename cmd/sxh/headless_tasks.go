package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// The task messages of Claude Code's SDK stream (2.1.337/2.1.339
// `-p --output-format stream-json`): the system messages task_started,
// task_progress, task_updated, task_notification and
// background_tasks_changed, written from sxh's subagent.*, process.* and
// workflow.* events.
//
//   - task_started {task_id, tool_use_id, description, subagent_type,
//     is_backgrounded, spawn_depth, task_type, workflow_name, prompt}
//     when a task is registered: task_type local_agent (a subagent),
//     local_bash (a background command) or local_workflow.
//   - task_progress {task_id, tool_use_id, description, subagent_type,
//     usage {total_tokens, tool_uses, duration_ms}, last_tool_name,
//     summary} while a subagent works.
//   - task_updated {task_id, patch}: the changed fields (status,
//     end_time, error, is_backgrounded), written before the task's
//     notification, as Claude Code does.
//   - task_notification {task_id, tool_use_id, status completed | failed
//     | stopped, output_file, summary, usage, duration_ms} when it ends.
//   - background_tasks_changed {tasks}: every live background task after
//     a change of membership (replace semantics).
//
// task_id is the child session's id, the process id or the workflow's
// task id: the ids the Agent, Bash and Workflow tool results name.

type ccTaskState struct {
	started  map[string]bool   // task_started was written
	ended    map[string]bool   // task_notification was written
	progress map[string]string // the last task_progress written, by task
	live     string            // the last background_tasks_changed set
	// wfRows and wfCalls: the workflow rows last written, by task: what
	// a task_progress shows of them, and their tool calls.
	wfRows, wfCalls map[string]string
	wfWait          map[string]*wfPending // gathering, by task
	// remote: the subagents that run on a remote daemon (task_type
	// remote_agent); worktree: the worktree path of an isolated one;
	// mcp: the running MCP tasks (task_type mcp_task).
	remote   map[string]bool
	worktree map[string]string
	mcp      map[string]ccMCPTask
	// monitors: the running monitors, the session's and its subagents'.
	monitors map[string]ccMonitorTask
}

// ccMonitorTask is a running monitor: its description, the call that
// started it, when, and the subagent it belongs to ("" for the
// session's own).
type ccMonitorTask struct {
	desc, callID, owner string
	start               time.Time
}

// ccMCPTask is a running MCP task: Claude Code's description
// ("<server>/<tool>"), the call that started it and when.
type ccMCPTask struct {
	desc, callID string
	start        time.Time
}

// agentType is Claude Code's task_type of a subagent task.
func (ts *ccTaskState) agentType(childID string) string {
	if ts.remote[childID] {
		return "remote_agent"
	}
	return "local_agent"
}

func (c *ccOut) taskState() *ccTaskState {
	if c.tasks == nil {
		c.tasks = &ccTaskState{started: map[string]bool{}, ended: map[string]bool{}, progress: map[string]string{},
			wfRows: map[string]string{}, wfCalls: map[string]string{}, wfWait: map[string]*wfPending{},
			remote: map[string]bool{}, worktree: map[string]string{}, mcp: map[string]ccMCPTask{},
			monitors: map[string]ccMonitorTask{}}
	}
	return c.tasks
}

func (r headlessRun) taskMsg(subtype, taskID string, at state.Event, fields map[string]any) map[string]any {
	msg := map[string]any{"type": "system", "subtype": subtype,
		"uuid": ccUUID(r.sid, subtype, taskID, fmt.Sprint(at.Sequence), ccTime(at.At())), "session_id": r.sid,
		"written_at": ccTime(at.At())}
	if taskID != "" {
		// run_id names the task's run (Claude Code's; sxh's task ids
		// are unique per run).
		msg["task_id"], msg["run_id"] = taskID, taskID
		if subtype == "task_notification" && r.cc != nil {
			r.cc.lastEnded = taskID
		}
	}
	for k, v := range fields {
		switch x := v.(type) {
		case string:
			if x == "" {
				continue
			}
		case nil:
			continue
		}
		msg[k] = v
	}
	return msg
}

// agentTaskStatus maps a subagent's end to Claude Code's task status
// (running, completed, failed, killed) and notification status
// (completed, failed, stopped).
func agentTaskStatus(status string) (task, notif string) {
	switch status {
	case state.AgentCompleted:
		return "completed", "completed"
	case state.AgentFailed:
		return "failed", "failed"
	}
	return "killed", "stopped"
}

// ccTask writes the task messages one daemon event stands for (after the
// event was applied to the mirror s).
func (r headlessRun) ccTask(s *state.Session, e state.Event) {
	c := r.cc
	if c == nil {
		return
	}
	if r.format != formatStreamJSON {
		// The result names the task that started its turn (origin).
		var p struct {
			Child   string `json:"child_session_id"`
			Process string `json:"process_id"`
			Task    string `json:"task_id"`
			Monitor string `json:"monitor_id"`
		}
		switch e.Type {
		case "subagent.completed", "process.exited", "workflow.ended", "mcp.task_ended":
			if e.Decode(&p) == nil {
				if proc := s.Background().Process(p.Process); proc != nil && proc.StartedBy == procOfMonitor {
					break // the monitor is the task
				}
				c.lastEnded = firstOf(p.Child, firstOf(p.Process, p.Task))
			}
		case "monitor.ended":
			if e.Decode(&p) == nil && p.Monitor != "" {
				c.lastEnded = p.Monitor
			}
		}
		return
	}
	ts := c.taskState()
	switch e.Type {
	case "subagent.retry":
		// Claude Code's tool_progress with subagent_retry: a subagent's
		// model request is being retried.
		var p struct {
			ChildID      string `json:"child_session_id"`
			CallID       string `json:"call_id"`
			SubagentType string `json:"subagent_type"`
			Attempt      int    `json:"attempt"`
			MaxRetries   int    `json:"max_retries"`
			DelayMs      int64  `json:"retry_delay_ms"`
			Status       *int   `json:"error_status"`
			Category     string `json:"error_category"`
		}
		if e.Decode(&p) != nil || p.ChildID == "" {
			return
		}
		elapsed := 0
		if a := s.Agents().Get(p.ChildID); a != nil && !a.StartedAt.IsZero() {
			elapsed = max(int(e.At().Sub(a.StartedAt).Seconds()), 0)
		}
		msg := map[string]any{"type": "tool_progress", "tool_use_id": p.CallID, "tool_name": "Agent", "parent_tool_use_id": nil,
			"elapsed_time_seconds": elapsed, "task_id": p.ChildID,
			"uuid": ccUUID(r.sid, "subagent_retry", p.ChildID, fmt.Sprint(p.Attempt), ccTime(e.At())), "session_id": r.sid,
			"subagent_retry": map[string]any{"agent_id": p.ChildID, "attempt": p.Attempt, "max_retries": p.MaxRetries,
				"retry_delay_ms": p.DelayMs, "error_status": p.Status, "error_category": p.Category}}
		if p.SubagentType != "" {
			msg["subagent_type"] = p.SubagentType
		}
		r.emit(msg)
	case "subagent.started":
		var p struct {
			ChildID       string `json:"child_session_id"`
			WorkflowRunID string `json:"workflow_run_id"`
			Isolation     string `json:"isolation"`
			WorktreePath  string `json:"worktree_path"`
		}
		if e.Decode(&p) != nil || p.ChildID == "" || p.WorkflowRunID != "" {
			return
		}
		a := s.Agents().Get(p.ChildID)
		if a == nil {
			return
		}
		if p.Isolation == "remote" {
			ts.remote[a.ChildID] = true
		}
		if p.WorktreePath != "" {
			ts.worktree[a.ChildID] = p.WorktreePath
		}
		delete(ts.ended, a.ChildID)
		ts.started[a.ChildID] = true
		prompt := a.Prompt
		if prompt == "" && r.cc != nil {
			// The Agent call's prompt.
			var in struct {
				Prompt string `json:"prompt"`
			}
			if json.Unmarshal(r.cc.calls[a.CallID].input, &in) == nil {
				prompt = in.Prompt
			}
		}
		f := map[string]any{"tool_use_id": a.CallID, "description": a.Description, "subagent_type": a.Type,
			"is_backgrounded": a.Background, "task_type": ts.agentType(a.ChildID), "prompt": prompt}
		if a.Depth > 0 && !ts.remote[a.ChildID] {
			f["spawn_depth"] = a.Depth
		}
		if ts.remote[a.ChildID] {
			// Claude Code's remote_agent task (a cloud session there, an
			// agent on a remote sxh daemon here): no subagent fields.
			delete(f, "subagent_type")
			delete(f, "is_backgrounded")
		}
		// Claude Code 2.1.339 lists the live tasks first (captured).
		r.ccLiveTasks(s, e)
		r.emit(r.taskMsg("task_started", a.ChildID, e, f))
		if !a.Background && !ts.remote[a.ChildID] && prompt != "" && a.CallID != "" {
			// A foreground agent's prompt comes first, a background
			// one's is left out (Claude Code 2.1.354).
			if r.cc.prompted == nil {
				r.cc.prompted = map[string]bool{}
			}
			r.cc.prompted[a.ChildID] = true
			m := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": prompt}}},
				"parent_tool_use_id": a.CallID, "agent_id": a.ChildID, "session_id": r.sid, "uuid": ccUUID(r.sid, "agent-prompt", a.ChildID, fmt.Sprint(e.Sequence)),
				"timestamp": ccTime(e.At())}
			if a.Type != "" {
				m["subagent_type"] = a.Type
			}
			if a.Description != "" {
				m["task_description"] = a.Description
			}
			r.emit(m)
		}
	case "subagent.progress", "subagent.summary":
		var p struct {
			ChildID string `json:"child_session_id"`
		}
		if e.Decode(&p) != nil {
			return
		}
		a := s.Agents().Get(p.ChildID)
		if a == nil || !ts.started[a.ChildID] || ts.ended[a.ChildID] {
			return
		}
		// One message per change of the tool count, the last tool or the
		// summary (the daemon's progress also carries streaming phases).
		key := fmt.Sprint(a.ToolUseCount, "\x00", a.Tool, "\x00", a.Summary)
		if r.cc.kids[a.ChildID] != nil {
			// The agent's session is followed: each of its calls writes
			// its own task_progress, at its place (ccCallProgress);
			// only a new summary is written from here.
			key = a.Summary
			if key == "" {
				return
			}
		}
		if ts.progress[a.ChildID] == key || (a.ToolUseCount == 0 && a.Tool == "" && a.Summary == "") {
			return // nothing to report yet: Claude Code writes no progress
		}
		ts.progress[a.ChildID] = key
		r.emit(r.taskMsg("task_progress", a.ChildID, e, map[string]any{
			"tool_use_id": a.CallID, "description": a.Description, "subagent_type": a.Type,
			"usage":          map[string]any{"total_tokens": a.Tokens, "tool_uses": a.ToolUseCount, "duration_ms": max(e.At().Sub(a.StartedAt).Milliseconds(), 0)},
			"last_tool_name": a.Tool, "summary": a.Summary,
		}))
	case "subagent.backgrounded":
		var p struct {
			ChildID string `json:"child_session_id"`
		}
		if e.Decode(&p) != nil || !ts.started[p.ChildID] || ts.ended[p.ChildID] {
			return
		}
		r.emit(r.taskMsg("task_updated", p.ChildID, e, map[string]any{"patch": map[string]any{"is_backgrounded": true}}))
		r.ccLiveTasks(s, e)
	case "subagent.completed":
		var p struct {
			ChildID string `json:"child_session_id"`
		}
		if e.Decode(&p) != nil {
			return
		}
		a := r.agentOf(s, p.ChildID)
		if a == nil || !ts.started[a.ChildID] || ts.ended[a.ChildID] {
			return
		}
		ts.ended[a.ChildID] = true
		task, notif := agentTaskStatus(a.Status)
		patch := map[string]any{"status": task, "end_time": e.At().UnixMilli()}
		if a.Failure != nil && task == "failed" {
			patch["error"] = a.Failure.Text
		} else if a.Error != "" && task == "failed" {
			patch["error"] = a.Error
		}
		r.emit(r.taskMsg("task_updated", a.ChildID, e, map[string]any{"patch": patch}))
		label := a.Description
		if label == "" {
			label = a.Type
		}
		summary := fmt.Sprintf("Agent %q completed", label)
		switch notif {
		case "failed":
			cause := a.Error
			if cause == "" {
				cause = "Unknown error"
			}
			summary = fmt.Sprintf("Agent %q failed: %s", label, cause)
		case "stopped":
			summary = fmt.Sprintf("Agent %q was stopped", label)
		}
		f := map[string]any{"tool_use_id": a.CallID, "status": notif, "output_file": "", "summary": summary}
		if rep, ok := r.ccReport(a.ChildID); ok && notif == "completed" {
			// Claude Code's summary is the report itself.
			f["summary"], f["report_message_uuids"] = rep.text, []string{rep.uuid}
			if a.Background {
				// Not for a foreground agent (2.1.358, live, oddagent/fg).
				f["summary_is_report"] = true
			}
		}
		if a.Failure != nil && notif == "failed" {
			// Claude Code 2.1.354: the API error, whole and in parts.
			f["summary"] = a.Failure.Text
			f["failure"] = map[string]any{"message": a.Failure.Message, "details": a.Failure.Details}
		}
		msg := r.taskMsg("task_notification", a.ChildID, e, f)
		// Claude Code 2.1.351: the agent's output file, as its launch
		// result named it (2.1.337 left it empty).
		msg["output_file"] = r.cc.outputFiles[a.CallID]
		if msg["output_file"] == "" {
			// A foreground agent's result names no file; Claude Code's
			// notification does all the same (2.1.358, live, oddagent/fg).
			msg["output_file"] = a.OutputFile
		}
		if u := a.Usage; u != nil {
			msg["usage"] = map[string]any{"total_tokens": a.TotalTokens(), "tool_uses": a.ToolUseCount, "duration_ms": a.DurationMs}
		}
		r.emit(msg)
		r.ccLiveTasks(s, e)
	case "mcp.task_started":
		// An MCP call moved to the background: Claude Code's mcp_task
		// (2.1.337: description "<server>/<tool>", the call's id).
		var p struct {
			TaskID      string `json:"task_id"`
			Server      string `json:"server"`
			Tool        string `json:"tool"`
			Description string `json:"description"`
			CallID      string `json:"call_id"`
		}
		if e.Decode(&p) != nil || p.TaskID == "" || ts.started[p.TaskID] {
			return
		}
		// The task starts when the call is moved, not when it was made
		// (Claude Code 2.1.358, live).
		ts.started[p.TaskID] = true
		ts.mcp[p.TaskID] = ccMCPTask{desc: p.Server + "/" + p.Tool, callID: p.CallID, start: e.At()}
		r.ccLiveTasks(s, e)
		r.emit(r.taskMsg("task_started", p.TaskID, e, map[string]any{"tool_use_id": p.CallID,
			"description": p.Server + "/" + p.Tool, "task_type": "mcp_task"}))
	case "mcp.task_ended":
		var p struct {
			TaskID string `json:"task_id"`
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		if e.Decode(&p) != nil || !ts.started[p.TaskID] || ts.ended[p.TaskID] {
			return
		}
		t := ts.mcp[p.TaskID]
		ts.ended[p.TaskID] = true
		delete(ts.mcp, p.TaskID)
		// The summary is "<server>/<tool>" however the call ended, and
		// a call that failed says no reason here: the model reads it in
		// the notice (Claude Code 2.1.358, live, parity runs oddend/mcp
		// and mcpfail; 2.1.337's bundle had "… completed" and the error).
		task, notif := "completed", "completed"
		patch := map[string]any{"end_time": e.At().UnixMilli()}
		switch p.Status {
		case "failed":
			task, notif = "failed", "failed"
		case "stopped":
			task, notif = "killed", "stopped"
		}
		patch["status"] = task
		r.emit(r.taskMsg("task_updated", p.TaskID, e, map[string]any{"patch": patch}))
		msg := r.taskMsg("task_notification", p.TaskID, e, map[string]any{"tool_use_id": t.callID, "status": notif, "summary": t.desc,
			"mcp_task": map[string]any{"start_time": t.start.UnixMilli(), "end_time": e.At().UnixMilli()}})
		msg["output_file"] = ""
		r.emit(msg)
		r.ccLiveTasks(s, e)
	case "process.started":
		var p struct {
			ID        string `json:"id"`
			ProcessID string `json:"process_id"`
		}
		if e.Decode(&p) != nil {
			return
		}
		id := firstOf(p.ID, p.ProcessID)
		proc := s.Background().Process(id)
		if proc == nil || ts.started[id] || proc.StartedBy == procOfMonitor || s.Background().MonitorOfProcess(id) != nil {
			return // a monitor's command: the monitor is the task
		}
		ts.started[id] = true
		known := r.fgMoved(proc.CallID, id) // it goes on in the background
		r.ccLiveTasks(s, e)                 // first, as for an agent (captured)
		if known {
			r.emit(r.taskMsg("task_updated", id, e, map[string]any{"patch": map[string]any{"is_backgrounded": true}}))
			return
		}
		r.emit(r.taskMsg("task_started", id, e, map[string]any{"tool_use_id": proc.CallID,
			"description": firstOf(proc.Name, proc.Command), "is_backgrounded": true, "task_type": "local_bash"}))
	case "process.exited":
		var p struct {
			ProcessID  string `json:"process_id"`
			DurationMs int64  `json:"duration_ms"`
			Sites      int    `json:"sandbox_blocked_sites"`
		}
		if e.Decode(&p) != nil || !ts.started[p.ProcessID] || ts.ended[p.ProcessID] {
			return
		}
		if r.sdk.endedByRewind(p.ProcessID) {
			ts.ended[p.ProcessID] = true // the rewind wrote its lines
			return
		}
		proc := s.Background().Process(p.ProcessID)
		if proc == nil {
			return
		}
		ts.ended[p.ProcessID] = true
		desc := firstOf(proc.Name, proc.Command)
		code := 0
		if proc.ExitCode != nil {
			code = *proc.ExitCode
		}
		task, notif := "completed", "completed"
		summary := fmt.Sprintf("Background command %q completed (exit code %d)", desc, code) + blockedSitesText(p.Sites)
		switch {
		case proc.Signal != "" || proc.Status == state.ProcKilled:
			task, notif = "killed", "stopped"
			summary = fmt.Sprintf("Background command %q was stopped", desc)
		case code != 0:
			task, notif = "failed", "failed"
			summary = fmt.Sprintf("Background command %q failed with exit code %d", desc, code) + blockedSitesText(p.Sites)
		}
		r.emit(r.taskMsg("task_updated", p.ProcessID, e, map[string]any{"patch": map[string]any{"status": task, "end_time": e.At().UnixMilli()}}))
		msg := r.taskMsg("task_notification", p.ProcessID, e, map[string]any{"tool_use_id": proc.CallID, "status": notif, "summary": summary})
		msg["output_file"] = r.cc.outputFiles[proc.CallID] // the command's output file, as its start result named it
		if p.DurationMs > 0 {
			msg["duration_ms"] = p.DurationMs
		}
		r.emit(msg)
		r.ccLiveTasks(s, e)
	case "monitor.started", "monitor.ended":
		r.ccMonitor(s, e, "")
	case "workflow.progress":
		r.ccWorkflowProgress(s, e)
	case "workflow.started", "workflow.ended":
		var p struct {
			TaskID string `json:"task_id"`
		}
		if e.Decode(&p) != nil || p.TaskID == "" {
			return
		}
		w := s.Workflow(p.TaskID)
		if w == nil {
			return
		}
		if e.Type == "workflow.started" {
			if ts.started[w.TaskID] {
				return
			}
			ts.started[w.TaskID] = true
			r.ccLiveTasks(s, e) // first, as for an agent (captured)
			r.emit(r.taskMsg("task_started", w.TaskID, e, map[string]any{"tool_use_id": w.CallID,
				"description": firstOf(w.Description, w.Name), "task_type": "local_workflow", "workflow_name": w.Name,
				"prompt": r.workflowScript(w)}))
			return
		}
		if !ts.started[w.TaskID] || ts.ended[w.TaskID] {
			return
		}
		r.ccWorkflowLate(w, e)
		r.ccWorkflowFlush(w.TaskID)
		ts.ended[w.TaskID] = true
		task, notif := "completed", "completed"
		summary := fmt.Sprintf("Dynamic workflow %q completed", firstOf(w.Description, w.Name))
		switch w.Status {
		case "failed":
			task, notif = "failed", "failed"
			summary = fmt.Sprintf("Dynamic workflow %q failed", firstOf(w.Description, w.Name))
			if w.Error != "" {
				summary += ": " + w.Error
			}
		case "killed":
			task, notif = "killed", "stopped"
			summary = fmt.Sprintf("Dynamic workflow %q was stopped", firstOf(w.Description, w.Name))
		}
		patch := map[string]any{"status": task, "end_time": e.At().UnixMilli()}
		if w.Error != "" && task == "failed" {
			patch["error"] = w.Error
		}
		r.emit(r.taskMsg("task_updated", w.TaskID, e, map[string]any{"patch": patch}))
		msg := r.taskMsg("task_notification", w.TaskID, e, map[string]any{"tool_use_id": w.CallID, "status": notif, "summary": summary})
		msg["output_file"] = w.OutputFile
		msg["usage"] = map[string]any{"total_tokens": w.Tokens, "tool_uses": w.ToolCalls, "duration_ms": w.Elapsed(e.At()).Milliseconds()}
		r.emit(msg)
		r.ccLiveTasks(s, e)
	}
}

// procOfMonitor is the started_by of the command a monitor runs
// (procs.StartedByMonitor).
const procOfMonitor = "monitor"

// ccMonitor writes the task lines of a monitor's start and end, as
// Claude Code 2.1.358 (live, parity runs oddend and oddprog): a
// local_bash task under the monitor's id and description, with the
// Monitor call's id. owner is the subagent whose monitor it is ("" for
// the session's own): its lines say owned_by_subagent, and the start
// names the agent's task as parent_task_id. background_tasks_changed is
// written before the start's line and after the end's, as for the
// other tasks. s is the session's state.
//
// The end, by the monitor's reason:
//   - its command ended: `Monitor "<description>" stream ended`, or
//     `… ended without producing output (exit <n>)` when it wrote
//     nothing; status completed;
//   - its command failed: `… script failed (exit <n>)`, status failed;
//   - it reached its time limit: the description alone, task status
//     killed, notification status stopped;
//   - it was stopped: `Monitor "<description>" stopped` (sxh's words:
//     no run of Claude Code stopped one), killed and stopped.
func (r headlessRun) ccMonitor(s *state.Session, e state.Event, owner string) {
	ts := r.cc.taskState()
	var p struct {
		ID          string `json:"monitor_id"`
		Description string `json:"description"`
		Command     string `json:"command"`
		CallID      string `json:"call_id"`
		Reason      string `json:"reason"`
		Summary     string `json:"summary"`
		OutputFile  string `json:"output_file"`
	}
	if e.Decode(&p) != nil || p.ID == "" {
		return
	}
	owned := func(msg map[string]any) map[string]any {
		if owner != "" {
			msg["owned_by_subagent"] = true
		}
		return msg
	}
	if e.Type == "monitor.started" {
		if ts.started[p.ID] {
			return
		}
		ts.started[p.ID] = true
		m := ccMonitorTask{desc: firstOf(p.Description, p.Command), callID: p.CallID, owner: owner, start: e.At()}
		ts.monitors[p.ID] = m
		r.ccLiveTasks(s, e) // first, as for an agent
		r.emit(owned(r.taskMsg("task_started", p.ID, e, map[string]any{"tool_use_id": m.callID, "description": m.desc,
			"is_backgrounded": true, "task_type": "local_bash", "parent_task_id": owner})))
		return
	}
	m, ok := ts.monitors[p.ID]
	if !ok || ts.ended[p.ID] {
		return
	}
	ts.ended[p.ID] = true
	delete(ts.monitors, p.ID)
	task, notif, summary := "completed", "completed", p.Summary
	switch p.Reason {
	case "stream_ended":
	case "script_failed":
		task, notif = "failed", "failed"
	default: // its time limit, or stopped (oddend/montimed, oddprog)
		task, notif, summary = "killed", "stopped", m.desc
	}
	if summary == "" {
		summary = m.desc
	}
	// The daemon records the end after it queued the end's notice (a
	// monitor is active until then), so the turn of that notice may
	// have begun: Claude Code writes the task's end, then that turn's
	// init (2.1.358, live, oddend/mon and montimed).
	r.cc.beforeInit = true
	defer func() { r.cc.beforeInit = false }()
	r.emit(r.taskMsg("task_updated", p.ID, e, map[string]any{"patch": map[string]any{"status": task, "end_time": e.At().UnixMilli()}}))
	msg := owned(r.taskMsg("task_notification", p.ID, e, map[string]any{"tool_use_id": firstOf(p.CallID, m.callID), "status": notif, "summary": summary}))
	msg["output_file"] = p.OutputFile
	if d := e.At().Sub(m.start).Milliseconds(); d > 0 {
		msg["duration_ms"] = d
	}
	r.emit(msg)
	r.ccLiveTasks(s, e)
}

// ccLiveTasks writes background_tasks_changed when the set of live
// background tasks changed: every running background subagent,
// background command and workflow of the session.
func (r headlessRun) ccLiveTasks(s *state.Session, e state.Event) {
	ts := r.cc.taskState()
	tasks := []map[string]any{}
	for _, a := range s.Agents().All() {
		if !a.Live() || !a.Background || !ts.started[a.ChildID] {
			continue
		}
		t := map[string]any{"task_id": a.ChildID, "run_id": a.ChildID, "task_type": ts.agentType(a.ChildID), "description": a.Description, "start_time": a.StartedAt.UnixMilli()}
		if ts.remote[a.ChildID] {
			// The work goes on outside this process (Claude Code's
			// off_host, with the call's id beside it).
			t["off_host"], t["tool_use_id"] = true, a.CallID
		} else if a.Type != "" {
			t["subagent_type"] = a.Type
		}
		tasks = append(tasks, t)
	}
	b := s.Background()
	for _, p := range b.Processes() {
		if !p.Running() || !ts.started[p.ID] {
			continue
		}
		tasks = append(tasks, map[string]any{"task_id": p.ID, "run_id": p.ID, "task_type": "local_bash", "description": firstOf(p.Name, p.Command), "start_time": p.StartedAt.UnixMilli()})
	}
	for id, t := range ts.mcp {
		tasks = append(tasks, map[string]any{"task_id": id, "run_id": id, "task_type": "mcp_task", "description": t.desc, "start_time": t.start.UnixMilli()})
	}
	for id, m := range ts.monitors {
		t := map[string]any{"task_id": id, "run_id": id, "task_type": "local_bash", "description": m.desc, "start_time": m.start.UnixMilli()}
		if m.owner != "" {
			t["parent_task_id"] = m.owner
		}
		tasks = append(tasks, t)
	}
	for _, w := range s.Workflows() {
		if !w.Running() || !ts.started[w.TaskID] {
			continue
		}
		tasks = append(tasks, map[string]any{"task_id": w.TaskID, "run_id": w.TaskID, "task_type": "local_workflow", "description": firstOf(w.Description, w.Name), "start_time": w.StartedAt.UnixMilli()})
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		a, b := tasks[i]["start_time"].(int64), tasks[j]["start_time"].(int64)
		if a != b {
			return a < b
		}
		return tasks[i]["task_id"].(string) < tasks[j]["task_id"].(string)
	})
	key := ""
	for _, t := range tasks {
		key += t["task_id"].(string) + "\x00"
	}
	if key == ts.live {
		return
	}
	ts.live = key
	msg := r.taskMsg("background_tasks_changed", "", e, nil)
	msg["uuid"] = ccUUID(r.sid, "background_tasks_changed", key, fmt.Sprint(e.Sequence))
	msg["tasks"] = tasks
	r.emit(msg)
}

// workflowScript is the script of a run, Claude Code's task_started
// prompt: the Workflow call's, else its file's.
func (r headlessRun) workflowScript(w *state.Workflow) string {
	var in struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(r.cc.calls[w.CallID].input, &in) == nil && in.Script != "" {
		return in.Script
	}
	if w.ScriptPath == "" {
		return ""
	}
	b, _ := os.ReadFile(w.ScriptPath)
	return string(b)
}

// ccWorkflowProgress writes the task_progress of a running workflow
// (Claude Code 2.1.354, captures cc-2.1.354/print/workflow-progress.txt):
// every phase and agent row when an agent started or ended, and only the
// tool call counts (workflow_agent_tool_calls) when nothing else
// changed. description and last_tool_name name the agent that moved.
//
// What changes within a moment is one line (wfPending): an agent's end
// and the start of the one that waited for its slot, agents that start
// together. A queued agent is shown by itself when it goes on waiting.
// No line shows a phase alone, or the tokens of an agent's last response
// before the agent is done (2.1.358, live, parity runs oddend/wf and
// wfphase): those are held here until the next line, whatever the daemon
// takes between two events. (Claude Code writes the phases alone when
// their agents come later than its moment: a matter of the machine.)
func (r headlessRun) ccWorkflowProgress(s *state.Session, e state.Event) {
	var p struct {
		TaskID string            `json:"task_id"`
		Row    state.WorkflowRow `json:"row"`
	}
	if e.Decode(&p) != nil || p.Row.Type != "workflow_agent" {
		return
	}
	ts := r.cc.taskState()
	w := s.Workflow(p.TaskID)
	if w == nil || !ts.started[p.TaskID] || ts.ended[p.TaskID] {
		return
	}
	r.ccWorkflowRow(w, p.Row, e)
}

// ccWorkflowLate takes in what the run's agents did last when its end
// came first: the rows are ephemeral, the end is durable, and the two
// come on streams of their own. The daemon still knows them.
func (r headlessRun) ccWorkflowLate(w *state.Workflow, e state.Event) {
	at, missing := map[int]int{}, false
	for i, row := range w.Progress {
		if row.Type == "workflow_agent" {
			at[row.Index] = i
			missing = missing || row.State == "error" // also one that ran when the end came
		}
	}
	if !missing && len(at) >= w.AgentCount {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got struct {
		Workflow state.Workflow `json:"workflow"`
	}
	if r.link.Call(ctx, "workflow.get", map[string]any{"task_id": w.TaskID}, &got) != nil {
		return
	}
	for _, row := range got.Workflow.Agents() {
		i, known := at[row.Index]
		switch {
		case !known:
			w.Progress = append(w.Progress, row)
		case w.Progress[i].State != row.State:
			w.Progress[i] = row
		default:
			continue
		}
		r.ccWorkflowRow(w, row, e)
	}
}

// ccWorkflowRow gathers the change row0 of a run into its next line.
func (r headlessRun) ccWorkflowRow(w *state.Workflow, row0 state.WorkflowRow, e state.Event) {
	ts := r.cc.taskState()
	now := &wfPending{first: time.Now(), index: row0.Index, over: row0.State != "start" && row0.State != "progress"}
	for _, row := range w.Progress {
		switch row.Type {
		case "workflow_phase":
			now.key += fmt.Sprint("p", row.Index, row.Title, "\x00")
		case "workflow_agent":
			// An agent that got its first reply is a change of its
			// counts only: workflow_agent_tool_calls.
			now.key += fmt.Sprint("a", row.Index, strings.Replace(row.State, "progress", "start", 1), row.AgentID, row.Attempt, "\x00")
			now.callKey += fmt.Sprint(row.Index, ":", row.ToolCalls, " ")
			now.starting = now.starting || row.State == "start" && row.Attempt > 0 && row.AgentID == ""
		default:
			continue
		}
		b, _ := json.Marshal(row)
		m := map[string]any{}
		_ = json.Unmarshal(b, &m)
		if row.Type == "workflow_agent" && row.State != "start" {
			m["tokens"], m["toolCalls"] = row.Tokens, row.ToolCalls
		}
		now.rows = append(now.rows, m)
	}
	was := ts.wfWait[w.TaskID]
	key, callKey := ts.wfRows[w.TaskID], ts.wfCalls[w.TaskID]
	if was != nil {
		key, callKey = was.key, was.callKey
	}
	if key == now.key && callKey == now.callKey {
		return
	}
	now.calls = map[string]any{"index": row0.Index, "toolCalls": row0.ToolCalls}
	now.msg = r.taskMsg("task_progress", w.TaskID, e, map[string]any{"tool_use_id": w.CallID, "description": row0.Label,
		"last_tool_name": row0.Label, "summary": firstOf(w.Description, w.Name),
		"usage": map[string]any{"total_tokens": w.Tokens, "tool_uses": w.ToolCalls, "duration_ms": w.Elapsed(e.At()).Milliseconds()}})
	if row0.PhaseTitle != "" {
		now.msg["description"] = row0.PhaseTitle + ": " + row0.Label
	}
	if was != nil {
		queued := row0.State == "start" && row0.Attempt == 0 && row0.AgentID == ""
		if was.over && queued || was.key == now.key || now.over && !was.over && was.index == now.index {
			// The script went on after an agent ended, only counts
			// changed, or the agent that had just begun ended: two
			// moments, however fast.
			r.ccWorkflowFlush(w.TaskID)
		} else {
			now.first, now.over = was.first, now.over || was.over
		}
	}
	ts.wfWait[w.TaskID] = now
	if ts.wfRows[w.TaskID] == now.key {
		r.ccWorkflowFlush(w.TaskID) // counts only
	}
}

// wfGather is how long a workflow's changes are gathered into one line
// (Claude Code 2.1.358: its lines are 100 ms apart when changes follow
// one another), and wfStart how long a line waits for the id of an agent
// that has its slot.
const (
	wfGather = 100 * time.Millisecond
	wfStart  = 5 * time.Second
)

// wfPending is a workflow's task_progress line that is still gathering:
// the rows as they were at its last event, the agent of that event,
// whether an agent ended (over), and whether one has its slot but no id
// yet (starting).
type wfPending struct {
	first          time.Time
	key, callKey   string
	rows           []map[string]any
	msg, calls     map[string]any
	index          int
	over, starting bool
}

func (p *wfPending) due() time.Time {
	if p.starting {
		return p.first.Add(wfStart)
	}
	return p.first.Add(wfGather)
}

// workflowDue is ready when a gathered line is due; nil without one.
func (r headlessRun) workflowDue() <-chan time.Time {
	if r.cc == nil || r.cc.tasks == nil || len(r.cc.tasks.wfWait) == 0 {
		return nil
	}
	var at time.Time
	for _, p := range r.cc.tasks.wfWait {
		if d := p.due(); at.IsZero() || d.Before(at) {
			at = d
		}
	}
	return time.After(time.Until(at))
}

// workflowLines writes the gathered lines that are due.
func (r headlessRun) workflowLines() {
	for id, p := range r.cc.tasks.wfWait {
		if !p.due().After(time.Now()) {
			r.ccWorkflowFlush(id)
		}
	}
}

// ccWorkflowFlush writes a workflow's gathered line, if it has one.
func (r headlessRun) ccWorkflowFlush(taskID string) {
	ts := r.cc.taskState()
	p := ts.wfWait[taskID]
	if p == nil {
		return
	}
	delete(ts.wfWait, taskID)
	if ts.wfRows[taskID] == p.key {
		p.msg["workflow_agent_tool_calls"] = []map[string]any{p.calls}
	} else {
		p.msg["workflow_progress"] = p.rows
	}
	ts.wfRows[taskID], ts.wfCalls[taskID] = p.key, p.callKey
	r.emit(p.msg)
}

// blockedSitesText ends the summary of a background command whose sites
// the sandbox blocked (Claude Code 2.1.354).
func blockedSitesText(n int) string {
	switch {
	case n == 1:
		return "; the sandbox blocked 1 site"
	case n > 1:
		return fmt.Sprintf("; the sandbox blocked %d sites", n)
	}
	return ""
}
