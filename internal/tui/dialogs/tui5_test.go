package dialogs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TUI-5 panes: /tasks, /agents, /loop, /goal and /peers.

var tui5Sizes = [][2]int{{120, 40}, {80, 24}, {60, 20}, {40, 12}}

func bgSession(t *testing.T) *state.Session {
	t.Helper()
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	s.SetConn(state.Conn{State: state.ConnConnected})
	seq := int64(0)
	ev := func(typ string, p any) {
		seq++
		raw, _ := json.Marshal(p)
		s.Apply(state.Event{Envelope: events.Envelope{Type: typ, Sequence: seq, SessionID: "ses-1", OccurredAt: now.Add(-time.Minute), Payload: raw}})
	}
	ev("process.started", map[string]any{"process_id": "p1", "command": "npm run dev -- --port 5173 --host 0.0.0.0 --strictPort", "started_by": "agent"})
	ev("process.started", map[string]any{"process_id": "p2", "command": "make lint"})
	ev("process.exited", map[string]any{"process_id": "p2", "reason": "exited", "exit_code": 2})
	ev("monitor.started", map[string]any{"monitor_id": "m1", "process_id": "p3", "description": "CI status"})
	ev("subagent.started", map[string]any{"child_session_id": "c1", "description": "Review the diff", "subagent_type": "reviewer", "background": true})
	ev("schedule.created", map[string]any{"schedule_id": "s1", "schedule": map[string]any{"id": "s1", "prompt": "check the deploy and report", "interval_ms": 600000, "enabled": true, "run_count": 2}})
	ev("schedule.created", map[string]any{"schedule_id": "s2", "schedule": map[string]any{"id": "s2", "prompt": "nightly summary", "cron": "0 2 * * *", "enabled": false}})
	return s
}

func TestTasksPaneSizesAndKeys(t *testing.T) {
	s := bgSession(t)
	e := env(s, "process_logs")
	for _, sz := range tui5Sizes {
		d := NewTasks()
		checkWidth(t, d.View(e, sz[0], sz[1]), sz[0])
	}
	d := NewTasks()
	out := plain(d.View(e, 80, 24))
	for _, want := range []string{"5 background tasks", "Shells", "npm run dev", "Monitors", "CI status", "Background agents", "Review the diff", "Scheduled", "Earlier in this session (1)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if m, ok := act(t, e, d, key("x")).(TaskStopIntent); !ok || m.Kind != TaskShell || m.ID != "p1" {
		t.Fatalf("x: %#v", m)
	}
	if m, ok := act(t, e, d, key("enter")).(TaskLogsIntent); !ok || m.ProcessID != "p1" {
		t.Fatalf("enter: %#v", m)
	}
	d.SetLogs("p1", "ready on :5173\n", 0, 15, 15, false, "")
	out = plain(d.View(e, 80, 24))
	if !strings.Contains(out, "ready on :5173") || !strings.Contains(out, "Status:") {
		t.Fatalf("detail:\n%s", out)
	}
	for _, sz := range tui5Sizes {
		checkWidth(t, d.View(e, sz[0], sz[1]), sz[0])
	}
}

func TestTasksPaneLogsGateClosed(t *testing.T) {
	s := bgSession(t)
	e := env(s)
	d := NewTasks()
	if m := act(t, e, d, key("enter")); m != nil {
		t.Fatalf("enter asked for logs with the gate closed: %#v", m)
	}
	if out := plain(d.View(e, 80, 24)); !strings.Contains(out, "output needs daemon process logs") {
		t.Fatalf("detail:\n%s", out)
	}
}

func TestGoalPane(t *testing.T) {
	s := bgSession(t)
	e := env(s, "goals")
	d := NewGoal()
	if out := plain(d.View(e, 80, 24)); !strings.Contains(out, "No goal set") {
		t.Fatalf("no goal:\n%s", out)
	}
	raw, _ := json.Marshal(map[string]any{"condition": "all tests pass", "max_iterations": 10})
	s.Apply(state.Event{Envelope: events.Envelope{Type: "goal.set", Sequence: 8, SessionID: "ses-1", OccurredAt: now.Add(-2 * time.Minute), Payload: raw}})
	raw, _ = json.Marshal(map[string]any{"turn_id": "t1", "met": false, "reason": "3 tests fail"})
	s.Apply(state.Event{Envelope: events.Envelope{Type: "goal.evaluated", Sequence: 9, SessionID: "ses-1", OccurredAt: now, Payload: raw}})
	out := plain(d.View(e, 80, 24))
	// Claude Code 2.1.337: `running <largest unit> · <N> turns · <tokens>
	// tokens`, each only when known and above zero. The evaluator reported
	// no usage here, so the token count is unknown and left out.
	for _, want := range []string{"Goal active", "running 2m", "Goal:        all tests pass", "Last check:  3 tests fail", "/goal clear to stop this goal early", "esc to close"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "tokens") {
		t.Errorf("an unknown token count is shown:\n%s", out)
	}
	for _, sz := range tui5Sizes {
		checkWidth(t, d.View(e, sz[0], sz[1]), sz[0])
	}

	// A goal set and counted live: turns since goal.set and evaluator usage.
	s2 := bgSession(t)
	apply := func(_ int64, typ string, at time.Time, payload map[string]any) {
		raw, _ := json.Marshal(payload)
		s2.Apply(state.Event{Envelope: events.Envelope{Type: typ, Sequence: s2.Cursor() + 1, SessionID: "ses-1", OccurredAt: at, Payload: raw}})
	}
	apply(20, "goal.set", now.Add(-90*time.Second), map[string]any{"condition": "lint is clean"})
	apply(21, "turn.started", now.Add(-89*time.Second), map[string]any{"turn_id": "g1"})
	apply(22, "usage.recorded", now.Add(-60*time.Second), map[string]any{"turn_id": "g1", "input_tokens": 1500, "output_tokens": 300})
	apply(23, "goal.evaluated", now.Add(-50*time.Second), map[string]any{"turn_id": "g1", "met": false, "reason": "2 warnings", "iteration": 1,
		"usage": map[string]any{"input_tokens": 180, "output_tokens": 20}})
	out = plain(NewGoal().View(env(s2, "goals"), 80, 24))
	if !strings.Contains(out, "running 1m · 1 turn · 320 tokens") {
		t.Errorf("live goal header:\n%s", out)
	}
	apply(24, "goal.cleared", now.Add(-10*time.Second), map[string]any{"condition": "lint is clean", "reason": "turn_failed", "iterations": 1})
	out = plain(NewGoal().View(env(s2, "goals"), 80, 24))
	// A cleared goal leaves no state behind (only an achieved one shows).
	for _, want := range []string{"No goal set", "/goal <condition> to set one"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	apply(25, "goal.set", now.Add(-5*time.Minute), map[string]any{"condition": "docs build"})
	apply(26, "goal.achieved", now, map[string]any{"condition": "docs build", "duration_ms": 125000, "turns": 3})
	out = plain(NewGoal().View(env(s2, "goals"), 80, 24))
	for _, want := range []string{"Goal", "2m · 3 turns", "✔ Goal achieved", "docs build", "/goal <condition> to set another goal"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// Paused: no running time, the model's reason and Claude Code's footer.
	s3 := bgSession(t)
	raw, _ = json.Marshal(map[string]any{"condition": "ship it"})
	s3.Apply(state.Event{Envelope: events.Envelope{Type: "goal.set", Sequence: s3.Cursor() + 1, SessionID: "ses-1", OccurredAt: now.Add(-time.Minute), Payload: raw}})
	raw, _ = json.Marshal(map[string]any{"condition": "ship it", "reason": "needs your API key", "cause": "model"})
	s3.Apply(state.Event{Envelope: events.Envelope{Type: "goal.paused", Sequence: s3.Cursor() + 1, SessionID: "ses-1", OccurredAt: now, Payload: raw}})
	out = plain(NewGoal().View(env(s3, "goals"), 80, 24))
	for _, want := range []string{"Goal paused", "The model's reason:  needs your API key", "Your next message continues the goal, and /goal clear ends it."} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "running") {
		t.Errorf("a paused goal shows its running time:\n%s", out)
	}
	// Paused for another cause: the notice's words, and the last check
	// (Claude Code 2.1.354, live).
	s4 := bgSession(t)
	ev := func(typ string, at time.Time, payload map[string]any) {
		raw, _ := json.Marshal(payload)
		s4.Apply(state.Event{Envelope: events.Envelope{Type: typ, Sequence: s4.Cursor() + 1, SessionID: "ses-1", OccurredAt: at, Payload: raw}})
	}
	ev("goal.set", now.Add(-time.Minute), map[string]any{"condition": "say hi"})
	ev("goal.evaluated", now, map[string]any{"met": false, "reason": "No second greeting yet", "usage": map[string]any{"output_tokens": 10}})
	ev("goal.paused", now, map[string]any{"condition": "say hi", "reason": "No second greeting yet", "cause": "goal_check_capped",
		"notice": "Goal paused · goal checks kept finding it unmet this turn · send a message to continue"})
	out = plain(NewGoal().View(env(s4, "goals"), 80, 24))
	if want := "  Goal:        say hi\n  Reason:      goal checks kept finding it unmet this turn\n  Last check:  No second greeting yet\n\n  /goal clear to stop this goal early"; !strings.Contains(out, want) {
		t.Errorf("missing\n%s\nin\n%s", want, out)
	}
	// Ended by its own limit.
	ev("goal.achieved", now, map[string]any{"condition": "say hi", "duration_ms": 1902, "turns": 2, "unfinished": true, "reason": "The 2 turn limit ended it."})
	out = plain(NewGoal().View(env(s4, "goals"), 80, 24))
	if want := "  1s · 2 turns · 10 tokens\n\n  ⚠ Goal ended by its own stop rule\n    say hi\n\n  Reason: The 2 turn limit ended it.\n\n  /goal <condition> to set another goal"; !strings.Contains(out, want) {
		t.Errorf("missing\n%s\nin\n%s", want, out)
	}
}

// /list-agents prints Claude Code 2.1.337's listing (_na).
func TestListAgentsText(t *testing.T) {
	r := &PeersResult{
		Self:     &Peer{SessionID: "ses-1", Name: "main", Addr: "main"},
		Parent:   &Peer{SessionID: "ses-0", Name: "lead", Addr: "lead", Relation: "parent", Status: "idle", Workspace: "/src/a", CreatedAt: now.Add(-2 * time.Hour)},
		Children: []Peer{{SessionID: "ses-c", Name: "explore-1", Addr: "explore-1", Relation: "child", Status: "running", SubagentType: "Explore", CreatedAt: now.Add(-5 * time.Minute)}},
		Peers:    []Peer{{SessionID: "ses-9", Name: "Docs site", Addr: "docs-site", Ref: "ab12", Relation: "other", Status: "waiting", CreatedAt: now.Add(-30 * time.Second)}},
	}
	want := "This session: main (the name other sessions use to message it)\n\n" +
		"Subagents (1):\n  [running]  ·  explore-1  ·  Explore  ·  started 5m ago\n\n" +
		"Other sxh sessions (2):\n  [idle]  ·  lead  ·  /src/a  ·  started 2h ago\n  [waiting]  ·  docs-site [ab12]  ·  (unknown directory)  ·  started 30s ago"
	if got := ListAgentsText(r, now); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := ListAgentsText(&PeersResult{Self: &Peer{SessionID: "ses-1", Addr: "main"}}, now); got != "This session: main (the name other sessions use to message it)\n\nNo subagents, teammates or other sxh sessions \u2014 no other session is running on this machine right now; peer messaging itself is available." {
		t.Fatalf("empty %q", got)
	}
	if got := ListAgentsText(nil, now); !strings.HasPrefix(got, "(the session list on this machine could not be read just now") {
		t.Fatalf("failure %q", got)
	}
}

// runAll flattens a batch result into messages.
func runAll(m tea.Msg) []tea.Msg {
	if b, ok := m.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			if c != nil {
				out = append(out, runAll(c())...)
			}
		}
		return out
	}
	if m == nil {
		return nil
	}
	return []tea.Msg{m}
}

// The Background dialog of Claude Code 2.1.358 (live, captures
// cc-2.1.358/terminal-5 tasks-*): a shell by its command, the model by
// its display name, a running workflow under "Dynamic workflows" with
// its agents out of the agent list, finished agents under "Completed",
// headings in bold with an empty row between the groups, and the label
// column as wide as the widest label.
func TestTasksPaneGroupsOf2_1_358(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	seq := int64(0)
	ev := func(typ string, p any) {
		seq++
		raw, _ := json.Marshal(p)
		s.Apply(state.Event{Envelope: events.Envelope{Type: typ, Sequence: seq, SessionID: "ses-1", OccurredAt: now.Add(-time.Minute), Payload: raw}})
	}
	ev("process.started", map[string]any{"process_id": "p1", "command": "sleep 70", "name": "a long sleep"})
	ev("subagent.started", map[string]any{"child_session_id": "c1", "call_id": "k1", "description": "Slow helper", "subagent_type": "general-purpose", "background": true, "model": "claude-opus-5-6"})
	s.SeedWorkflows([]state.Workflow{{TaskID: "w1", RunID: "wf_1", Name: "ztuwf", Description: "a terminal workflow", Status: "running", StartedAt: now.Add(-20 * time.Second),
		Progress: []state.WorkflowRow{{Type: "workflow_agent", Index: 1, Label: "first", AgentID: "ag-1", State: "progress", Model: "claude-opus-5-6"}}}})
	e := env(s, "process_logs")
	d := NewTasks()
	want := strings.Join([]string{
		"  Background",
		"  3 background tasks",
		"",
		"    Shells",
		"  ❯ ● sleep 70      running",
		"",
		"    Background agents",
		"    ● Slow helper   running · Opus 5.6",
		"",
		"    Dynamic workflows",
		"    ● ztuwf         1 agent",
		"",
		"      Earlier in this session (0)",
		"",
		"  ↑/↓ to navigate · x to stop · enter to view · esc to close",
	}, "\n")
	rows := func() string {
		var out []string
		for _, l := range strings.Split(plain(d.View(e, 120, 40)), "\n")[1:] {
			out = append(out, strings.TrimRight(l, " "))
		}
		return strings.Join(out, "\n")
	}
	if got := rows(); got != want {
		t.Errorf("running:\n%s", got)
	}
	// The agent's row: f before enter; the workflow's opens its panel;
	// the empty "Earlier" row does not open.
	act(t, e, d, key("down"))
	if got := rows(); !strings.Contains(got, "  ❯ ● Slow helper   running · Opus 5.6\n") || !strings.HasSuffix(got, "  ↑/↓ to navigate · x to stop · f to foreground · enter to view · esc to close") {
		t.Errorf("agent row:\n%s", got)
	}
	act(t, e, d, key("down"))
	if m, ok := act(t, e, d, key("enter")).(TaskOpenWorkflowIntent); !ok || m.TaskID != "w1" {
		t.Errorf("enter on the workflow: %#v", m)
	}
	if m, ok := act(t, e, d, key("x")).(WorkflowStopIntent); !ok || m.TaskID != "w1" {
		t.Errorf("x on the workflow: %#v", m)
	}
	act(t, e, d, key("down"))
	act(t, e, d, key("enter"))
	if got := rows(); !strings.Contains(got, "\n  ❯   Earlier in this session (0)\n\n  ↑/↓ to navigate · esc to close") {
		t.Errorf("the empty Earlier row:\n%s", got)
	}
	// All done: the agent under "Completed", no count row, the shell
	// under "Earlier".
	ev("process.exited", map[string]any{"process_id": "p1", "reason": "exited", "exit_code": 0})
	ev("subagent.completed", map[string]any{"child_session_id": "c1", "status": "completed"})
	s.SeedWorkflows([]state.Workflow{{TaskID: "w1", RunID: "wf_1", Name: "ztuwf", Status: "completed", StartedAt: now.Add(-20 * time.Second)}})
	d = NewTasks()
	if got := rows(); !strings.HasPrefix(got, "  Background\n\n    Completed\n  ❯ ✔ Slow helper   done · Opus 5.6\n\n      Earlier in this session (1)\n") {
		t.Errorf("done:\n%s", got)
	}
}
