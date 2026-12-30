package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestWorkflowLinesGather: the task_progress lines of a workflow whose
// agents wait for a slot, as Claude Code 2.1.358 wrote them (live,
// 2026-12-30): a queued agent by itself, an agent's end and the start of
// the one behind it in one line, a new agent() call after an end in the
// next, and rows that came before the run's start event are not lost.
func TestWorkflowLinesGather(t *testing.T) {
	var out bytes.Buffer
	f := daemonlink.NewFake()
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
	send := func(typ string, p map[string]any) {
		e := f.Event(typ, p)
		s.Apply(e)
		r.ccTask(s, e)
	}
	row := func(i int, st string, attempt int, id string) {
		m := map[string]any{"type": "workflow_agent", "index": i, "label": fmt.Sprint("a", i), "state": st}
		if attempt > 0 {
			m["attempt"] = attempt
		}
		if id != "" {
			m["agentId"] = id
		}
		send("workflow.progress", map[string]any{"task_id": "w1", "row": m})
	}
	moment := func() {
		if d := r.workflowDue(); d != nil {
			<-d
			r.workflowLines()
		}
	}
	send("workflow.progress", map[string]any{"task_id": "w1", "row": map[string]any{"type": "workflow_phase", "index": 1, "title": "one"}})
	send("workflow.started", map[string]any{"task_id": "w1", "call_id": "c1", "name": "w", "description": "probe", "status": "running"})
	row(1, "start", 0, "")
	row(1, "start", 1, "")
	if d := time.Until(r.cc.tasks.wfWait["w1"].due()); d < time.Second {
		t.Errorf("an agent with a slot and no id yet is due in %v", d)
	}
	row(1, "start", 1, "x1")
	moment()
	row(2, "start", 0, "")
	moment()
	row(1, "done", 1, "x1")
	row(2, "start", 1, "")
	row(2, "start", 1, "x2")
	moment()
	row(2, "done", 1, "x2")
	row(3, "start", 0, "")
	row(3, "start", 1, "x3")
	send("workflow.ended", map[string]any{"task_id": "w1", "status": "completed"})

	var got []string
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m struct {
			Subtype  string           `json:"subtype"`
			Desc     string           `json:"description"`
			Progress []map[string]any `json:"workflow_progress"`
		}
		if json.Unmarshal([]byte(l), &m) != nil || m.Subtype != "task_progress" && m.Subtype != "task_updated" {
			continue
		}
		line := m.Subtype + " " + m.Desc
		for _, p := range m.Progress {
			if p["type"] == "workflow_phase" {
				line += " " + p["title"].(string)
				continue
			}
			line += fmt.Sprintf(" %v:%v:%v", p["index"], p["state"], p["attempt"] != nil)
		}
		got = append(got, line)
	}
	want := []string{
		"task_progress a1 one 1:start:true",
		"task_progress a2 one 1:start:true 2:start:false",
		"task_progress a2 one 1:done:true 2:start:true",
		"task_progress a2 one 1:done:true 2:done:true",
		"task_progress a3 one 1:done:true 2:done:true 3:start:true",
		"task_updated ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestWorkflowEndBeforeItsRows: the end of a run comes before the last
// row of its agent (parity run oddend/wfphase on a busy machine: the
// line of the agent's end was lost).
func TestWorkflowEndBeforeItsRows(t *testing.T) {
	var out bytes.Buffer
	f := daemonlink.NewFake()
	calls := 0
	agent := func(state string) map[string]any {
		return map[string]any{"type": "workflow_agent", "index": 1, "label": "x", "state": state, "attempt": 1, "agentId": "x1"}
	}
	f.Handle("workflow.get", func(any) (any, error) {
		calls++
		return map[string]any{"workflow": map[string]any{"task_id": "w1", "status": "completed", "progress": []any{agent("done")}}}, nil
	})
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
	send := func(typ string, p map[string]any) {
		e := f.Event(typ, p)
		s.Apply(e)
		r.ccTask(s, e)
	}
	send("workflow.started", map[string]any{"task_id": "w1", "call_id": "c1", "name": "w", "status": "running"})
	send("workflow.progress", map[string]any{"task_id": "w1", "row": agent("start")})
	send("workflow.ended", map[string]any{"task_id": "w1", "status": "completed", "agent_count": 1})
	send("workflow.progress", map[string]any{"task_id": "w1", "row": agent("done")}) // too late: not again
	var got []string
	for _, m := range ndjson(t, out.String()) {
		l := m["subtype"].(string)
		if rows, _ := m["workflow_progress"].([]any); len(rows) == 1 {
			l += " " + rows[0].(map[string]any)["state"].(string)
		}
		if l != "background_tasks_changed" {
			got = append(got, l)
		}
	}
	const want = "task_started, task_progress start, task_progress done, task_updated, task_notification"
	if g := strings.Join(got, ", "); g != want || calls != 1 {
		t.Errorf("%d lookups, lines:\n got %s\nwant %s", calls, g, want)
	}
}
