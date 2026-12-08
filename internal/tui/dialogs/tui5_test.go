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

func TestSchedulesPane(t *testing.T) {
	s := bgSession(t)
	e := env(s, "schedules")
	d := NewSchedules()
	for _, sz := range tui5Sizes {
		checkWidth(t, d.View(e, sz[0], sz[1]), sz[0])
	}
	out := plain(d.View(e, 80, 24))
	for _, want := range []string{"check the deploy", "every 10m", "nightly summary", "paused"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if m, ok := act(t, e, d, key(" ")).(ScheduleIntent); !ok || m.Op != "pause" || m.ID == "" {
		t.Fatalf("space: %#v", m)
	}
	if m, ok := act(t, e, d, key("x")).(ScheduleIntent); !ok || m.Op != "delete" {
		t.Fatalf("x: %#v", m)
	}
	empty := state.New()
	empty.Load(state.Snapshot{Session: state.SessionInfo{ID: "x"}})
	if out := plain(NewSchedules().View(env(empty, "schedules"), 80, 24)); !strings.Contains(out, "/loop") {
		t.Fatalf("empty schedules:\n%s", out)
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
	for _, want := range []string{"Goal active", "running 2m", "Goal: all tests pass", "Last check: 3 tests fail", "/goal clear to stop this goal early", "Esc to close"} {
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
	if !strings.Contains(out, "running 1m · 1 turn · 2k tokens") {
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
	raw, _ = json.Marshal(map[string]any{"condition": "ship it", "reason": "needs your API key"})
	s3.Apply(state.Event{Envelope: events.Envelope{Type: "goal.paused", Sequence: s3.Cursor() + 1, SessionID: "ses-1", OccurredAt: now, Payload: raw}})
	out = plain(NewGoal().View(env(s3, "goals"), 80, 24))
	for _, want := range []string{"Goal paused", "The model's reason: needs your API key", "Your next message continues the goal, and /goal clear ends it."} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "running") {
		t.Errorf("a paused goal shows its running time:\n%s", out)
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

func TestAgentsPane(t *testing.T) {
	s := bgSession(t)
	e := env(s, "session_tree", "agent_definitions")
	d := NewAgents(true, true)
	d.SetTree(&state.TreeNode{SessionID: "ses-1", Children: []state.TreeNode{
		{SessionID: "c1", Kind: "subagent", Status: state.AgentRunning, Description: "Review the diff", SubagentType: "reviewer",
			Children: []state.TreeNode{{SessionID: "g1", Kind: "subagent", Status: "completed", Description: "nested"}}},
	}}, "")
	d.SetDefinitions(&AgentDefinitions{Definitions: []AgentDefinition{{Name: "reviewer", Description: "Reviews diffs", Source: "project"}}}, "")
	out := plain(d.View(e, 80, 24))
	for _, want := range []string{"In this session", "Review the diff", "nested", "Definitions", "Reviews diffs"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	for _, sz := range tui5Sizes {
		checkWidth(t, d.View(e, sz[0], sz[1]), sz[0])
	}
	if m, ok := act(t, e, d, key("x")).(TaskStopIntent); !ok || m.ID != "c1" || m.Kind != TaskAgent {
		t.Fatalf("x: %#v", m)
	}
	if m, ok := act(t, e, d, key("enter")).(TaskViewAgentIntent); !ok || m.ChildID != "c1" {
		t.Fatalf("enter: %#v", m)
	}
	closed := NewAgents(false, false)
	if out := plain(closed.View(env(s), 80, 24)); !strings.Contains(out, "needs daemon subagent support (session_tree)") {
		t.Fatalf("closed gates:\n%s", out)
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

