package state

import (
	"strings"
	"testing"
	"time"
)

// TUI-5 mirrors: background work (BE-E1) and subagents/messages (BE-E2).

func load(t *testing.T, items ...Item) *Session {
	t.Helper()
	s := New()
	s.Load(Snapshot{Session: SessionInfo{ID: "ses_1"}, Items: items,
		Turns: []Turn{{ID: "t1", SessionID: "ses_1", Status: TurnRunning}}})
	return s
}

func TestBackgroundProcessLifecycle(t *testing.T) {
	call := item("i1", "t1", ItemToolCall, 1, obj{"call_id": "c1", "name": "Bash", "arguments": obj{"command": "make slow"}})
	s := load(t, call)
	rev := s.Item("i1").Rev
	ch := s.Apply(durable(1, "process.started", obj{"process_id": "prc_1", "session_id": "ses_1", "command": "make slow", "call_id": "c1", "started_by": "agent"}))
	b := s.Background()
	p := b.Process("prc_1")
	if p == nil || !p.Running() || p.CallID != "c1" || b.ProcessForCall("c1") != p {
		t.Fatalf("process not mirrored: %+v", p)
	}
	if len(ch.Items) != 1 || s.Item("i1").Rev == rev {
		t.Fatalf("call item not touched: %+v", ch)
	}
	if b.RunningShells() != 1 {
		t.Fatalf("running shells = %d", b.RunningShells())
	}
	s.Apply(ephemeral(2, "process.output", obj{"process_id": "prc_1", "stream": "stdout", "offset": 0, "chunk": "tick 1\n"}))
	s.Apply(ephemeral(3, "process.output", obj{"process_id": "prc_1", "stream": "stdout", "offset": 7, "chunk": "tick 2\n"}))
	if p.Tail != "tick 1\ntick 2\n" || p.TailFrom != 0 || p.OutputBytes != 14 {
		t.Fatalf("tail = %q from %d bytes %d", p.Tail, p.TailFrom, p.OutputBytes)
	}
	s.Apply(durable(2, "process.exited", obj{"process_id": "prc_1", "reason": "exited", "exit_code": 0, "duration_ms": 4000}))
	if p.Running() || p.Status != ProcExited || p.ExitCode == nil || *p.ExitCode != 0 || p.EndedAt == nil {
		t.Fatalf("exit not applied: %+v", p)
	}
	// A late start never resurrects an ended process.
	s.Apply(durable(3, "process.started", obj{"process_id": "prc_1", "command": "make slow"}))
	if p.Running() {
		t.Fatal("late start resurrected the process")
	}
}

func TestBackgroundTailCap(t *testing.T) {
	s := load(t)
	s.Apply(durable(1, "process.started", obj{"process_id": "p", "command": "yes"}))
	line := make([]byte, 1023)
	for i := range line {
		line[i] = 'y'
	}
	chunk := string(line) + "\n"
	for i := 0; i < 40; i++ {
		s.Apply(ephemeral(int64(i), "process.output", obj{"process_id": "p", "offset": i * 1024, "chunk": chunk}))
	}
	p := s.Background().Process("p")
	if len(p.Tail) > ProcessTailCap || p.TailFrom+int64(len(p.Tail)) != 40*1024 {
		t.Fatalf("tail %d bytes from %d", len(p.Tail), p.TailFrom)
	}
}

func TestBackgroundMonitorsAndUserStopMark(t *testing.T) {
	s := load(t, userItem("u1", "t1", 1, "watch it"))
	s.Apply(durable(1, "monitor.started", obj{"monitor_id": "mon_1", "process_id": "prc_9", "description": "ticker"}))
	s.Apply(durable(2, "process.started", obj{"process_id": "prc_9", "command": "tick.sh", "started_by": "monitor"}))
	b := s.Background()
	if b.ActiveMonitors() != 1 || b.RunningShells() != 0 || b.MonitorOfProcess("prc_9") == nil {
		t.Fatalf("monitor not mirrored: monitors=%d shells=%d", b.ActiveMonitors(), b.RunningShells())
	}
	s.Apply(durable(3, "monitor.event", obj{"monitor_id": "mon_1", "lines": []string{"a", "b"}, "fired_count": 1}))
	if m := b.Monitor("mon_1"); m.FiredCount != 1 || m.LineCount != 2 {
		t.Fatalf("event not counted: %+v", m)
	}
	b.NoteUserStop("mon_1")
	ch := s.Apply(durable(4, "monitor.ended", obj{"monitor_id": "mon_1", "reason": "stopped", "state": "stopped", "fired_count": 1, "line_count": 2}))
	marks := b.MarksFor("t1")
	if len(marks) != 1 || marks[0].Kind != MarkTaskStopped || marks[0].Text != "ticker" || marks[0].Detail != "user" {
		t.Fatalf("marks = %+v", marks)
	}
	if len(ch.Items) == 0 {
		t.Fatal("the turn's last item was not touched")
	}
	if b.Monitor("mon_1").Active() || b.ActiveMonitors() != 0 {
		t.Fatal("monitor still active")
	}
}

func TestBackgroundMonitorEndStates(t *testing.T) {
	for reason, want := range map[string]string{"stream_ended": MonEnded, "script_failed": MonFailed, "expired": MonExpired, "lost": MonFailed} {
		s := load(t)
		s.Apply(durable(1, "monitor.ended", obj{"monitor_id": "m", "reason": reason}))
		if got := s.Background().Monitor("m").State; got != want {
			t.Errorf("%s: state %q, want %q", reason, got, want)
		}
	}
}

func TestBackgroundSchedulesAndGoal(t *testing.T) {
	s := load(t, userItem("u1", "t1", 1, "go"))
	s.Apply(durable(1, "schedule.created", obj{"schedule_id": "sch_1", "schedule": obj{"id": "sch_1", "prompt": "check CI", "interval_ms": 300000, "enabled": true}}))
	s.Apply(durable(2, "schedule.fired", obj{"schedule_id": "sch_1", "turn_id": "t2", "run_count": 2}))
	s.Apply(durable(3, "schedule.updated", obj{"schedule_id": "sch_1", "changed": obj{"enabled": false}}))
	sc := s.Background().Schedule("sch_1")
	if sc == nil || sc.RunCount != 2 || sc.Enabled || !sc.Live() {
		t.Fatalf("schedule = %+v", sc)
	}
	s.Apply(durable(4, "schedule.ended", obj{"schedule_id": "sch_1", "reason": "expired"}))
	if sc.Live() {
		t.Fatal("ended schedule still live")
	}

	s.Apply(durable(5, "goal.set", obj{"condition": "tests pass", "max_iterations": 20}))
	g := s.Background().Goal()
	if g == nil || g.Condition != "tests pass" {
		t.Fatalf("goal = %+v", g)
	}
	s.Apply(durable(6, "goal.evaluated", obj{"turn_id": "t1", "met": false, "reason": "2 tests fail", "iteration": 1}))
	if g.Evaluations != 1 || g.LastReason != "2 tests fail" {
		t.Fatalf("evaluation not applied: %+v", g)
	}
	s.Apply(durable(7, "goal.achieved", obj{"turn_id": "t1", "condition": "tests pass", "turns": 2, "duration_ms": 65000}))
	if s.Background().Goal() != nil || !s.Background().LastGoal().Achieved {
		t.Fatal("goal not ended as achieved")
	}
	marks := s.Background().MarksFor("t1")
	if len(marks) != 2 || marks[0].Kind != MarkGoalNotMet || marks[1].Kind != MarkGoalAchieved || marks[1].DurationMs != 65000 || marks[1].Turns != 2 || marks[0].Condition != "tests pass" || marks[0].Reason != "2 tests fail" {
		t.Fatalf("marks = %+v", marks)
	}
	// Replays of the same events add nothing.
	s.Apply(durable(7, "goal.achieved", obj{"turn_id": "t1"}))
	if len(s.Background().MarksFor("t1")) != 2 {
		t.Fatal("duplicate mark")
	}
}

func TestBackgroundSeeds(t *testing.T) {
	s := load(t)
	code := 2
	s.SeedProcesses([]Process{{ID: "p1", Command: "a", Status: ProcRunning}, {ID: "p2", Command: "b", Status: ProcExited, ExitCode: &code}})
	s.SeedMonitors([]Monitor{{ID: "m1", ProcessID: "p3", Description: "d", State: MonActive}})
	s.SeedSchedules([]Schedule{{ID: "s1", Prompt: "x", Enabled: true}})
	s.SeedGoal(&Goal{Condition: "c"})
	b := s.Background()
	if len(b.Processes()) != 2 || b.RunningShells() != 1 || len(b.Monitors()) != 1 || len(b.Schedules()) != 1 || b.Goal() == nil {
		t.Fatalf("seed incomplete")
	}
	for _, k := range []string{"processes", "monitors", "schedules", "goal"} {
		if !b.Seeded[k] {
			t.Errorf("%s not marked seeded", k)
		}
	}
}

func TestSubagentLifecycle(t *testing.T) {
	call := item("i1", "t1", ItemToolCall, 1, obj{"call_id": "c1", "name": "Agent", "arguments": obj{"description": "Count lines"}})
	s := load(t, call)
	s.Apply(durable(1, "subagent.started", obj{"child_session_id": "ses_c", "call_id": "c1", "turn_id": "t1", "description": "Count lines", "subagent_type": "Explore", "background": true, "model": "m1", "run": 1}))
	a := s.Agents()
	c := a.ForCall("c1")
	if c == nil || !c.Live() || c.TypeName() != "Explore" || a.Running() != 1 || a.RunningBackground() != 1 {
		t.Fatalf("child = %+v", c)
	}
	s.Apply(ephemeral(2, "subagent.progress", obj{"child_session_id": "ses_c", "activity": "Reading long.txt", "tool": "Read", "tokens": 1200}))
	if c.Activity != "Reading long.txt" || c.Tokens != 1200 || len(c.ToolCalls) != 1 {
		t.Fatalf("progress = %+v", c)
	}
	// PROMPT-21: the progress label titles the task row while it runs.
	if c.RowLabel() != "Count lines" {
		t.Fatalf("row label before a summary = %q", c.RowLabel())
	}
	s.Apply(ephemeral(2, "subagent.summary", obj{"child_session_id": "ses_c", "summary": "Counting lines in long.txt"}))
	if c.RowLabel() != "Counting lines in long.txt" || c.Label() != "Count lines" {
		t.Fatalf("row label %q, label %q", c.RowLabel(), c.Label())
	}
	s.Apply(durable(2, "subagent.attention", obj{"child_session_id": "ses_c", "kind": "approval", "state": "requested", "approval_id": "ap_1", "tool": "Bash"}))
	if len(a.OpenAttention()) != 1 {
		t.Fatal("attention not open")
	}
	s.Apply(durable(3, "subagent.attention", obj{"child_session_id": "ses_c", "kind": "approval", "state": "resolved", "approval_id": "ap_1"}))
	if len(a.OpenAttention()) != 0 {
		t.Fatal("attention not resolved")
	}
	s.Apply(durable(4, "message.sent", obj{"message_id": "m1", "to_session_id": "ses_c", "outcome": "queued"}))
	if c.Queued != 1 {
		t.Fatalf("queued = %d", c.Queued)
	}
	s.Apply(durable(5, "message.received", obj{"message_id": "m2", "from_session_id": "ses_c", "queued_messages": 1}))
	if !c.Unread || a.QueuedIn() != 1 {
		t.Fatal("received message not counted")
	}
	s.MarkChildRead("ses_c")
	s.Apply(durable(6, "subagent.completed", obj{"child_session_id": "ses_c", "call_id": "c1", "status": "completed", "result_preview": "400 lines", "usage": obj{"input_tokens": 1000, "output_tokens": 500, "model_calls": 3}, "duration_ms": 15000}))
	if c.Live() || c.ResultPrev != "400 lines" || c.Usage.Total() != 1500 || c.Unread || a.Running() != 0 {
		t.Fatalf("completed = %+v", c)
	}
}

func TestSeedTree(t *testing.T) {
	s := load(t)
	s.SeedTree(TreeNode{SessionID: "ses_1", Children: []TreeNode{
		{SessionID: "c1", Kind: "subagent", Status: "running", Description: "a", SubagentType: "Explore", ParentCallID: "k1", QueuedMessages: 2,
			Children: []TreeNode{{SessionID: "g1", Kind: "subagent", Status: "running"}}},
		{SessionID: "c2", Kind: "subagent", Status: "completed", Description: "b"},
		{SessionID: "x", Kind: "primary"},
	}})
	a := s.Agents()
	if len(a.All()) != 2 || a.Running() != 1 || a.Get("c1").Descendants != 1 || a.Get("c1").Queued != 2 || a.ForCall("k1") == nil {
		t.Fatalf("tree seed: %+v", a.All())
	}
}

// TestSeedTreeNested: the agents below the children are kept from
// session.tree (the panel's tree while one is viewed, AGENT-37).
func TestSeedTreeNested(t *testing.T) {
	s := load(t)
	s.SeedTree(TreeNode{SessionID: "ses_1", Children: []TreeNode{
		{SessionID: "c1", Kind: "subagent", Status: "running", Children: []TreeNode{
			{SessionID: "g2", Kind: "subagent", Status: "running", CreatedAt: at(5)},
			{SessionID: "g1", Kind: "subagent", Status: "running", CreatedAt: at(3), Description: "first",
				Children: []TreeNode{{SessionID: "h1", Kind: "subagent", Status: "running"}}},
		}},
	}})
	a := s.Agents()
	if len(a.All()) != 1 || a.Get("g1") != nil {
		t.Fatalf("children: %+v", a.All())
	}
	below := a.Below("c1")
	if len(below) != 2 || below[0].ChildID != "g1" || below[0].Descendants != 1 || below[1].ChildID != "g2" {
		t.Fatalf("below c1: %+v", below)
	}
	if got := a.PathTo("h1"); strings.Join(got, ">") != "c1>g1>h1" {
		t.Fatalf("path to h1: %v", got)
	}
	if got := a.PathTo("c1"); strings.Join(got, ">") != "c1" || a.PathTo("nope") != nil {
		t.Fatalf("path to c1: %v", got)
	}
	if a.Lookup("g1").Description != "first" || a.Lookup("c1") == nil {
		t.Fatal("lookup")
	}
	root := TreeNode{SessionID: "r", Children: []TreeNode{{SessionID: "c", Children: []TreeNode{{SessionID: "g"}}}}}
	if n := root.Subtree("g"); n == nil || n.SessionID != "g" || root.Subtree("x") != nil {
		t.Fatal("subtree")
	}
}

func TestInboundDecode(t *testing.T) {
	it := item("i", "t1", ItemInbound, 1, obj{"message_id": "m", "from_label": "Explore", "relation": "child", "text": "hi"})
	m := it.Inbound()
	if m.FromLabel != "Explore" || m.Text != "hi" || m.Relation != "child" {
		t.Fatalf("inbound = %+v", m)
	}
}

// TestGoalTokensAndElapsed: the goal's tokens are the usage of the turns
// since goal.set plus the evaluator's (schedules.md "Goals"), and only
// when the mirror saw every record since goal.set.
func TestGoalTokensAndElapsed(t *testing.T) {
	s := New()
	s.Apply(durable(20, "turn.started", obj{"turn_id": "t0"})) // before the goal
	s.Apply(durable(21, "goal.set", obj{"condition": "tests pass"}))
	s.Apply(durable(22, "usage.recorded", obj{"turn_id": "t0", "input_tokens": 9000, "output_tokens": 900}))
	s.Apply(durable(23, "turn.started", obj{"turn_id": "t1"}))
	s.Apply(durable(24, "usage.recorded", obj{"turn_id": "t1", "input_tokens": 100, "output_tokens": 10}))
	g := s.Background().Goal()
	if !g.TokensKnown || g.Tokens != 110 || g.TurnCount() != 1 {
		t.Fatalf("goal = %+v", g)
	}
	if el, ok := g.Elapsed(at(30)); !ok || el != at(30).Sub(at(21)) {
		t.Fatalf("elapsed %v %v", el, ok)
	}
	s.Apply(durable(25, "goal.evaluated", obj{"turn_id": "t1", "met": true, "reason": "ok", "usage": obj{"input_tokens": 5, "output_tokens": 1}}))
	s.Apply(durable(26, "goal.achieved", obj{"turn_id": "t1", "condition": "tests pass", "turns": 1, "duration_ms": 4000}))
	last := s.Background().LastGoal()
	if !last.TokensKnown || last.Tokens != 116 || last.TurnCount() != 1 {
		t.Fatalf("ended goal = %+v", last)
	}
	if el, ok := last.Elapsed(at(99)); !ok || el != 4*time.Second {
		t.Fatalf("achieved elapsed %v %v", el, ok)
	}
	marks := s.Background().MarksFor("t1")
	if len(marks) != 1 || !marks[0].TokensKnown || marks[0].Tokens != 116 {
		t.Fatalf("marks = %+v", marks)
	}

	// A goal read with goal.get has no token count, and usage adds none.
	s2 := New()
	s2.SeedGoal(&Goal{Condition: "docs build", Iterations: 2, SetAt: at(1)})
	s2.Apply(durable(30, "usage.recorded", obj{"turn_id": "t9", "input_tokens": 50, "output_tokens": 5}))
	if g := s2.Background().Goal(); g.TokensKnown || g.Tokens != 0 || g.TurnCount() != 3 {
		t.Fatalf("seeded goal = %+v", g)
	}

	// Joined midway (goal.set before the cursor): no tokens, no elapsed.
	s3 := New()
	s3.Apply(durable(40, "goal.evaluated", obj{"turn_id": "t2", "met": false, "reason": "not yet", "iteration": 1, "usage": obj{"input_tokens": 5, "output_tokens": 1}}))
	g3 := s3.Background().Goal()
	if g3.TokensKnown {
		t.Fatalf("midway goal claims tokens: %+v", g3)
	}
	if _, ok := g3.Elapsed(at(50)); ok {
		t.Fatal("midway goal claims an elapsed time")
	}

	// An evaluator call that reports no usage makes the count unknown.
	s4 := New()
	s4.Apply(durable(50, "goal.set", obj{"condition": "x"}))
	s4.Apply(durable(51, "goal.evaluated", obj{"turn_id": "t3", "met": false, "reason": "no", "iteration": 1}))
	if s4.Background().Goal().TokensKnown {
		t.Fatal("tokens known without the evaluator's usage")
	}
	// An evaluator error spends nothing to count.
	s5 := New()
	s5.Apply(durable(60, "goal.set", obj{"condition": "x"}))
	s5.Apply(durable(61, "goal.evaluated", obj{"turn_id": "t3", "error": "provider down"}))
	if !s5.Background().Goal().TokensKnown {
		t.Fatal("an evaluator error made the count unknown")
	}
}

// BG-26: goal.paused marks the goal paused (footer `◎ /goal paused`);
// goal.resumed clears it.
func TestGoalPausedAndResumed(t *testing.T) {
	s := load(t, userItem("u1", "t1", 1, "go"))
	s.Apply(durable(2, "goal.set", obj{"condition": "deploy"}))
	s.Apply(durable(3, "goal.paused", obj{"turn_id": "t1", "condition": "deploy", "reason": "needs the API key"}))
	g := s.Background().Goal()
	if g == nil || !g.Paused || g.LastReason != "needs the API key" {
		t.Fatalf("paused goal = %+v", g)
	}
	s.Apply(durable(4, "goal.resumed", obj{"turn_id": "t2", "condition": "deploy"}))
	if g := s.Background().Goal(); g == nil || g.Paused {
		t.Fatalf("resumed goal = %+v", g)
	}
}
