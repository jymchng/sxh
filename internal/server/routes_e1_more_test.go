package server_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// toolScript scripts one rule: the turn whose input matches match makes
// one tool call, then answers done.
func toolScript(name, match string, call fake.ToolCall, extra ...fake.Rule) *fake.Script {
	return &fake.Script{Rules: append([]fake.Rule{{
		Name: name, Match: match,
		Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{call}}, {Text: []string{"done"}}},
	}}, extra...)}
}

func (e *e1) monitors() []client.Monitor {
	e.t.Helper()
	list, err := e.c.MonitorList(context.Background(), client.MonitorListOptions{SessionID: e.sid})
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

func (e *e1) waitMonitor(state string) client.Monitor {
	e.t.Helper()
	var got client.Monitor
	waitUntil(e.t, 10*time.Second, "a monitor "+state, func() bool {
		for _, m := range e.monitors() {
			if m.State == state {
				got = m
				return true
			}
		}
		return false
	})
	return got
}

func TestE1MonitorBatchesMatchingLinesIntoTurns(t *testing.T) {
	e := startE1(t, nil)
	e.d.Fake().SetScript(toolScript("mon", "^watch it", toolCall("call_m1", "Monitor", map[string]any{
		"description": "hits",
		"command":     "for i in 1 2 3; do echo hit$i; echo miss$i; done; sleep 0.3",
		"pattern":     "^hit",
	})))
	e.submit("watch it")
	m := e.waitMonitor("ended")
	if m.EndReason != "stream_ended" || m.Pattern != "^hit" || m.Command == "" || m.ProcessID == "" || m.FiredCount < 1 {
		t.Fatalf("monitor: %+v", m)
	}
	e.waitIdle()
	var inputs []string
	for _, tr := range e.turnsFrom("monitor") {
		// A monitor notice queued behind another one is taken into it
		// (a task notification, BG-29): it ends delivered_mid_turn.
		if tr.Status != turn.Completed && (tr.Status != turn.Cancelled || tr.Error != "delivered_mid_turn") {
			t.Fatalf("monitor turn %s is %s (%s)", tr.ID, tr.Status, tr.Error)
		}
		inputs = append(inputs, tr.Input)
	}
	all := strings.Join(inputs, "\n")
	for _, want := range []string{"hit1", "hit2", "hit3", "<summary>Monitor \"hits\" stream ended</summary>", m.ID} {
		if !strings.Contains(all, want) {
			t.Fatalf("monitor turns lack %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "miss") {
		t.Fatalf("a filtered line reached the agent:\n%s", all)
	}
	// Batching: fewer turns than lines.
	if len(inputs) > 4 {
		t.Fatalf("%d monitor turns for 3 lines and an end", len(inputs))
	}
	n := e.eventTypes("monitor.started", "monitor.event", "monitor.ended")
	if n["monitor.started"] != 1 || n["monitor.event"] < 1 || n["monitor.ended"] != 1 {
		t.Fatalf("durable monitor events: %v", n)
	}
}

func TestE1MonitorFilterAndDeadline(t *testing.T) {
	e := startE1(t, nil)
	e.d.Fake().SetScript(toolScript("mon", "^watch quietly", toolCall("call_m1", "Monitor", map[string]any{
		"description": "never", "command": "while true; do echo tick; sleep 0.05; done",
		"pattern": "NEVER", "deadline_seconds": 1,
	})))
	e.submit("watch quietly")
	m := e.waitMonitor("expired")
	if m.EndReason != "expired" || m.FiredCount != 0 || m.LineCount != 0 {
		t.Fatalf("expired monitor: %+v", m)
	}
	e.waitSourceTurn("monitor", m.ID, "[Monitor expired after 1s with no events delivered. Re-arm it if you still need the watch")
	// Lines that do not match started no turn: the expiry is the only one.
	if mt := e.turnsFrom("monitor"); len(mt) != 1 || strings.Contains(mt[0].Input, "tick") {
		t.Fatalf("monitor turns: %d", len(mt))
	}
	// Stopping the command is asynchronous (signal, then the exit is
	// recorded), so wait for it rather than reading the row once.
	deadline := time.Now().Add(10 * time.Second)
	for {
		p, err := e.c.ProcessGet(context.Background(), m.ProcessID)
		if err != nil || p.StartedBy != "monitor" {
			t.Fatalf("the monitor's command: %+v %v", p, err)
		}
		if !p.Running() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the monitor's command is still running after expiry: %+v", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestE1MonitorStopByUserIsSilentUntilTheNextUserTurn(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(toolScript("mon", "^watch long", toolCall("call_m1", "Monitor", map[string]any{
		"description": "long", "command": "sleep 30",
	})))
	e.submit("watch long")
	m := e.waitMonitor("active")
	obs := e.d.Client(t)
	if _, err := obs.SessionAttach(ctx, e.sid, "observer"); err != nil {
		t.Fatal(err)
	}
	if _, err := obs.MonitorStop(ctx, m.ID); err == nil || !strings.Contains(err.Error(), "controller role required") {
		t.Fatalf("observer monitor.stop must be denied: %v", err)
	}
	stopped, err := e.c.MonitorStop(ctx, m.ID)
	if err != nil || stopped.State != "stopped" {
		t.Fatalf("monitor.stop: %+v %v", stopped, err)
	}
	waitUntil(t, 5*time.Second, "the monitor's command to stop", func() bool {
		p, err := e.c.ProcessGet(ctx, m.ProcessID)
		return err == nil && !p.Running()
	})
	e.assertQuiet(400*time.Millisecond, "monitor.stop")
	e.submit("status?")
	if e.noticeItems() != 1 || !strings.Contains(e.lastRequest(), m.ID) {
		t.Fatalf("the stop notice did not reach the next user turn: %q", e.lastRequest())
	}
}

func TestE1CommandMonitorFollowsShellPermission(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "deny"}}
	})
	ctx := context.Background()
	// A command monitor is a shell command: denied with Bash.
	e.d.Fake().SetScript(toolScript("mon", "^watch cmd", toolCall("call_m1", "Monitor", map[string]any{
		"description": "cmd", "command": "sleep 30",
	})))
	e.submit("watch cmd")
	if reqs := e.d.Fake().RequestsFor("mon"); !strings.Contains(requestText(reqs[1]), "denied by permission policy") {
		t.Fatalf("command monitor result: %q", requestText(reqs[1]))
	}
	if len(e.monitors()) != 0 {
		t.Fatal("a denied monitor was created")
	}
	// Watching an existing process runs nothing new: allowed.
	p, err := e.c.ProcessStart(ctx, e.sid, "sleep 30", client.ProcessStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(toolScript("mon2", "^watch proc", toolCall("call_m2", "Monitor", map[string]any{
		"description": "proc", "process_id": p.ID,
	})))
	e.submit("watch proc")
	if m := e.waitMonitor("active"); m.ProcessID != p.ID || m.Command != "" {
		t.Fatalf("process monitor: %+v", m)
	}
}

func TestE1ScheduleRunNowFiresAndEnds(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	sch, err := e.c.ScheduleCreate(ctx, e.sid, "loop-check", client.ScheduleCreateOptions{IntervalMS: 300, RunNow: true, MaxRuns: 2})
	if err != nil {
		t.Fatal(err)
	}
	if sch.LastTurnID == "" || sch.RunCount != 1 || sch.Kind != "recurring" || sch.CreatedBy != "user" {
		t.Fatalf("run_now schedule: %+v", sch)
	}
	first := e.waitTurn(sch.LastTurnID, "COMPLETED")
	if first.Metadata["source"] != "schedule" || !strings.Contains(first.Input, "loop-check") {
		t.Fatalf("first run: %+v", first)
	}
	waitUntil(t, 10*time.Second, "the schedule to end", func() bool {
		got, err := e.c.ScheduleGet(ctx, sch.ID)
		return err == nil && got.EndReason == "completed" && got.RunCount == 2
	})
	e.waitIdle()
	if n := len(e.turnsFrom("schedule")); n != 2 {
		t.Fatalf("%d schedule turns, want 2", n)
	}
	if n := e.eventTypes("schedule.created", "schedule.fired", "schedule.ended"); n["schedule.created"] != 1 || n["schedule.fired"] != 2 || n["schedule.ended"] != 1 {
		t.Fatalf("durable schedule events: %v", n)
	}
	if live, _ := e.c.ScheduleList(ctx, e.sid, false); len(live) != 0 {
		t.Fatalf("ended schedule still listed as live: %+v", live)
	}
	if all, _ := e.c.ScheduleList(ctx, e.sid, true); len(all) != 1 {
		t.Fatalf("include_ended: %+v", all)
	}
}

func TestE1SchedulePauseUpdateDelete(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	sch, err := e.c.ScheduleCreate(ctx, e.sid, "p1", client.ScheduleCreateOptions{IntervalMS: 300})
	if err != nil {
		t.Fatal(err)
	}
	off, prompt := false, "p2"
	upd, err := e.c.ScheduleUpdate(ctx, sch.ID, &off, &prompt)
	if err != nil || upd.Enabled || upd.Prompt != "p2" {
		t.Fatalf("update: %+v %v", upd, err)
	}
	e.assertQuiet(700*time.Millisecond, "paused schedule")
	del, err := e.c.ScheduleDelete(ctx, sch.ID)
	if err != nil || del.ID != sch.ID {
		t.Fatalf("delete: %+v %v", del, err)
	}
	if _, err := e.c.ScheduleGet(ctx, sch.ID); rpcCode(err) != -32001 {
		t.Fatalf("get after delete: %v", err)
	}
	if _, err := e.c.ScheduleCreate(ctx, e.sid, "x", client.ScheduleCreateOptions{IntervalMS: 50}); err == nil {
		t.Fatal("an interval below schedules.min_interval was accepted")
	}
}

func TestE1ScheduleWakeupTool(t *testing.T) {
	e := startE1(t, nil)
	e.d.Fake().SetScript(toolScript("wake", "^remind me", toolCall("call_w1", "ScheduleWakeup", map[string]any{
		"delay_seconds": 1, "prompt": "wake-check",
	})))
	e.submit("remind me")
	tr := e.waitSourceTurn("schedule", "wake-check")
	if tr.Metadata["trigger"] != "ScheduleWakeup" {
		t.Fatalf("wake-up turn metadata: %v", tr.Metadata)
	}
	list, err := e.c.ScheduleList(context.Background(), e.sid, true)
	if err != nil || len(list) != 1 || list[0].CreatedBy != "agent" || list[0].Kind != "once" {
		t.Fatalf("wake-up schedule: %+v %v", list, err)
	}
	waitUntil(t, 5*time.Second, "the one-shot to complete", func() bool {
		s, err := e.c.ScheduleGet(context.Background(), list[0].ID)
		return err == nil && s.EndReason == "completed"
	})
}

// judge scripts the goal evaluator (its system prompt says it is
// "evaluating a stop-condition hook") to always answer verdict.
func judge(met bool, reason string) fake.Rule {
	v, _ := json.Marshal(map[string]any{"ok": met, "reason": reason})
	return fake.Rule{Name: "judge", MatchSystem: "evaluating a stop-condition hook", Then: "repeat_last",
		Steps: []fake.ScriptStep{{Text: []string{string(v)}, Usage: &fake.UsageSpec{Input: 40, Output: 9}}}}
}

func TestE1GoalAchieved(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{judge(true, "the output shows it")}})
	g, err := e.c.GoalSet(ctx, e.sid, "the build is green", 0)
	if err != nil {
		t.Fatal(err)
	}
	if g.TurnID == "" || g.Condition != "the build is green" || g.MaxIterations != 0 || g.SetBy == "" {
		t.Fatalf("goal.set: %+v", g)
	}
	e.waitTurn(g.TurnID, "COMPLETED")
	waitUntil(t, 10*time.Second, "the goal to be achieved", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		return err == nil && cur == nil
	})
	e.assertQuiet(300*time.Millisecond, "achieved goal")
	if n := len(e.turns()); n != 1 {
		t.Fatalf("%d turns, want 1", n)
	}
	evs, err := e.d.App.EventsReplay(ctx, e.sid, 0, 1000, []string{"goal.set", "goal.evaluated", "goal.achieved"})
	if err != nil || len(evs) != 3 {
		t.Fatalf("goal events: %d %v", len(evs), err)
	}
	var ev struct {
		Met      bool             `json:"met"`
		Provider string           `json:"provider"`
		Model    string           `json:"model"`
		Usage    map[string]int64 `json:"usage"`
	}
	if err := json.Unmarshal(evs[1].Payload, &ev); err != nil || !ev.Met || ev.Provider != "fake" || ev.Model == "" || ev.Usage["output_tokens"] != 9 {
		t.Fatalf("goal.evaluated: %s %v", evs[1].Payload, err)
	}
	if reqs := e.d.Fake().RequestsFor("judge"); len(reqs) != 1 || !strings.Contains(requestText(reqs[0]), "the build is green") || !strings.Contains(requestText(reqs[0]), "\"hook_event_name\":\"Stop\"") || len(reqs[0].Messages) < 3 || len(reqs[0].Tools) != 0 {
		t.Fatalf("evaluator requests: %d", len(reqs))
	}
}

func TestE1GoalContinuesUntilTheIterationCap(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{judge(false, "no evidence yet")}})
	g, err := e.c.GoalSet(ctx, e.sid, "tests pass", 2)
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 15*time.Second, "the goal to be cleared", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		return err == nil && cur == nil
	})
	e.waitIdle()
	e.assertQuiet(300*time.Millisecond, "cleared goal")
	kinds := map[string]int{}
	for _, tr := range e.turns() {
		kinds[tr.Metadata["trigger"]]++
	}
	if kinds["goal_start"] != 1 || kinds["goal_continue"] != 2 || len(e.turns()) != 3 {
		t.Fatalf("goal turns: %v (start turn %s)", kinds, g.TurnID)
	}
	cont := e.waitSourceTurn("system", "Stop hook feedback:\n[tests pass]: no evidence yet")
	if !strings.Contains(cont.Input, "It carries no message, answer or approval from the user.") {
		t.Fatalf("continuation input: %q", cont.Input)
	}
	evs, err := e.d.App.EventsReplay(ctx, e.sid, 0, 1000, []string{"goal.evaluated", "goal.cleared"})
	if err != nil || len(evs) != 4 || evs[3].Type != "goal.cleared" || !strings.Contains(string(evs[3].Payload), "max_iterations") {
		t.Fatalf("goal events: %v %v", evs, err)
	}
}

func TestE1GoalClearByUser(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	// Hold the goal's first turn until the clear has landed: otherwise,
	// under load, that turn and a "not yet" verdict can complete before
	// the clear and legitimately start a continuation.
	e.d.Fake().SetScript(&fake.Script{
		Rules:    []fake.Rule{judge(false, "not yet")},
		Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"working"}, Hold: "goal-turn"}}, Then: "repeat_last"},
	})
	if cleared, err := e.c.GoalClear(ctx, e.sid); err != nil || cleared {
		t.Fatalf("clear without a goal: %v %v", cleared, err)
	}
	if _, err := e.c.GoalSet(ctx, e.sid, "", 0); rpcCode(err) != -32602 {
		t.Fatalf("empty condition: %v", err)
	}
	g, err := e.c.GoalSet(ctx, e.sid, "never", 50)
	if err != nil {
		t.Fatal(err)
	}
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := e.d.Fake().WaitHeld(hctx, "goal-turn"); err != nil {
		t.Fatalf("goal turn did not reach the model: %v", err)
	}
	if cleared, err := e.c.GoalClear(ctx, e.sid); err != nil || !cleared {
		t.Fatalf("clear: %v %v", cleared, err)
	}
	e.d.Fake().Release("goal-turn")
	e.waitTurn(g.TurnID, "COMPLETED")
	e.waitIdle()
	e.assertQuiet(300*time.Millisecond, "cleared goal")
	if len(e.turns()) != 1 {
		t.Fatalf("%d turns after clearing the goal", len(e.turns()))
	}
}

// TestE1RestartNeverStartsATurn: work lost to a restart becomes held
// notices for the next user turn; no model turn starts on its own.
func TestE1RestartNeverStartsATurn(t *testing.T) {
	// "leave" keeps the process and its "running" row across the stop,
	// as after a crash.
	e := startE1(t, func(c *config.Config) {
		c.Processes.Shutdown = "leave"
		// The one-shot below never fires in the first run: it comes due
		// while the daemon is down (a refused run at shutdown is covered
		// by the scheduler's unit tests).
		c.Schedules.Tick = config.Duration(time.Hour)
	})
	ctx := context.Background()
	p, err := e.c.ProcessStart(ctx, e.sid, "sleep 30", client.ProcessStartOptions{Name: "srv", NotifyOnExit: true})
	if err != nil {
		t.Fatal(err)
	}
	once, err := e.c.ScheduleCreate(ctx, e.sid, "later", client.ScheduleCreateOptions{DelayMS: 300})
	if err != nil {
		t.Fatal(err)
	}
	// A turn parked in the provider keeps the session busy, so the exit
	// trigger of a second process waits in the queue.
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "hold", Match: "^hold",
		Steps: []fake.ScriptStep{{Hold: "g", Text: []string{"x"}}}}}})
	held, err := e.c.TurnSubmitWith(ctx, e.sid, "hold", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.d.Fake().WaitHeld(ctx, "g"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.ProcessStart(ctx, e.sid, "echo bye", client.ProcessStartOptions{NotifyOnExit: true}); err != nil {
		t.Fatal(err)
	}
	var queued string
	waitUntil(t, 5*time.Second, "the queued exit trigger", func() bool {
		for _, tr := range e.turnsFrom("system") {
			if tr.Status == turn.Queued {
				queued = tr.ID
			}
		}
		return queued != ""
	})

	e.d.Stop()
	if wait := time.Until(once.NextRunAt.Add(100 * time.Millisecond)); wait > 0 {
		time.Sleep(wait) // the one-shot comes due while the daemon is down
	}
	e.d.Restart(t)
	e.reconnect()

	e.assertQuiet(1200*time.Millisecond, "restart")
	for _, tr := range e.turns() {
		if tr.Status == turn.Running || tr.Status == turn.Queued || tr.Status == turn.Pending {
			t.Fatalf("turn %s (%s) is %s after the restart", tr.ID, tr.Metadata["source"], tr.Status)
		}
	}
	if tr, _ := e.d.App.TurnGet(ctx, e.sid, queued); tr.Status == turn.Completed {
		t.Fatal("the queued exit trigger ran after the restart")
	}
	if tr, _ := e.d.App.TurnGet(ctx, e.sid, held.ID); tr.Status == turn.Completed {
		t.Fatal("the interrupted turn completed")
	}
	lost, err := e.c.ProcessGet(ctx, p.ID)
	if err != nil || lost.Status != "lost" || !strings.Contains(lost.Detail, "daemon restart") {
		t.Fatalf("process after the restart: %+v %v", lost, err)
	}
	// Recover kills the orphan it can prove is its own.
	waitUntil(t, 5*time.Second, "the orphaned group to be killed", func() bool {
		return processGone(lost.PID)
	})
	sch, err := e.c.ScheduleGet(ctx, once.ID)
	if err != nil || sch.EndReason != "missed" || sch.RunCount != 0 {
		t.Fatalf("one-shot after the restart: %+v %v", sch, err)
	}

	// The next user turn carries everything, once.
	e.submit("I'm back")
	if e.noticeItems() != 1 {
		t.Fatalf("%d notice items", e.noticeItems())
	}
	got := e.lastRequest()
	for _, want := range []string{p.ID, once.ID, "bye"} {
		if !strings.Contains(got, want) {
			t.Fatalf("held notices lack %q:\n%s", want, got)
		}
	}
}

// BG-22: the model creates, lists and cancels recurring schedules of its
// own session (CronCreate, CronList, CronDelete); another session's
// schedule is unknown to it.
func TestE1RecurringScheduleTools(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "create", Match: "^every five minutes",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("c1", "CronCreate", map[string]any{"cron": "*/5 * * * *", "prompt": "check the build"})}},
			{ToolCalls: []fake.ToolCall{toolCall("c2", "CronCreate", map[string]any{"cron": "* * *", "prompt": "x"})}},
			{ToolCalls: []fake.ToolCall{toolCall("c3", "CronList", map[string]any{})}},
			{Text: []string{"scheduled"}},
		},
	}}})
	e.submit("every five minutes check the build")
	list, err := e.c.ScheduleList(ctx, e.sid, false)
	if err != nil || len(list) != 1 || list[0].Cron != "*/5 * * * *" || list[0].CreatedBy != "agent" || list[0].Kind != "recurring" || list[0].ExpiresAt == nil {
		t.Fatalf("schedules after CronCreate: %+v %v", list, err)
	}
	id := list[0].ID
	if got := e.lastRequest(); !strings.Contains(got, "Scheduled recurring job "+id+" (Every 5 minutes)") ||
		!strings.Contains(got, "Invalid cron expression '* * *'") || !strings.Contains(got, id+" — Every 5 minutes (recurring)") {
		t.Fatalf("tool results:\n%s", got)
	}

	other := e.newSession("other")
	foreign, err := e.c.ScheduleCreate(ctx, other, "theirs", client.ScheduleCreateOptions{IntervalMS: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "delete", Match: "^stop it",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("d1", "CronDelete", map[string]any{"id": foreign.ID})}},
			{ToolCalls: []fake.ToolCall{toolCall("d2", "CronDelete", map[string]any{"id": id})}},
			{Text: []string{"stopped"}},
		},
	}}})
	e.submit("stop it")
	if got := e.lastRequest(); !strings.Contains(got, "Cancelled job "+id+".") || !strings.Contains(got, "No scheduled job with id '"+foreign.ID+"'") {
		t.Fatalf("delete results:\n%s", got)
	}
	if _, err := e.c.ScheduleGet(ctx, id); rpcCode(err) != -32001 {
		t.Fatalf("deleted schedule still there: %v", err)
	}
	if _, err := e.c.ScheduleGet(ctx, foreign.ID); err != nil {
		t.Fatalf("another session's schedule was deleted: %v", err)
	}
}

// BG-26 over the socket: the checks keep finding the goal unmet while the
// agent uses no tool, past the cap: the goal pauses (goal.paused,
// goal.get paused), no continuation is sent, and the user's next turn
// resumes it (goal.resumed) and is evaluated.
func TestE1GoalPausedUntilTheUserReplies(t *testing.T) {
	t.Setenv("CLAUDE_CODE_STOP_HOOK_BLOCK_CAP", "1")
	e := startE1(t, nil)
	ctx := context.Background()
	unmet, _ := json.Marshal(map[string]any{"ok": false, "reason": "the agent asked which region to deploy to"})
	met, _ := json.Marshal(map[string]any{"ok": true, "reason": "deployed to eu-west"})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "judge-met", MatchSystem: "evaluating a stop-condition hook", Match: "eu-west", Then: "repeat_last",
			Steps: []fake.ScriptStep{{Text: []string{string(met)}}}},
		{Name: "judge", MatchSystem: "evaluating a stop-condition hook", Then: "repeat_last",
			Steps: []fake.ScriptStep{{Text: []string{string(unmet)}}}},
	}})
	g, err := e.c.GoalSet(ctx, e.sid, "the app is deployed", 0)
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(g.TurnID, "COMPLETED")
	waitUntil(t, 10*time.Second, "the goal to pause", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		return err == nil && cur != nil && cur.Paused
	})
	cur, _ := e.c.GoalGet(ctx, e.sid)
	if cur.PausedReason != "the agent asked which region to deploy to" || cur.PausedAt == nil {
		t.Fatalf("paused goal: %+v", cur)
	}
	e.assertQuiet(400*time.Millisecond, "paused goal")
	if n := len(e.turns()); n != 2 {
		t.Fatalf("%d turns while paused, want 2", n)
	}
	e.submit("eu-west")
	waitUntil(t, 10*time.Second, "the goal to be achieved", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		return err == nil && cur == nil
	})
	if n := e.eventTypes("goal.paused", "goal.resumed", "goal.achieved", "hook.stop_overridden"); n["hook.stop_overridden"] != 1 || n["goal.paused"] != 1 || n["goal.resumed"] != 1 || n["goal.achieved"] != 1 {
		t.Fatalf("goal events: %v", n)
	}
}

// While the session's background work runs, a turn end does not
// evaluate the goal (Claude Code 2.1.336 defers it): no "not met", no
// continuation. The turn the work's completion notice starts is
// evaluated as usual.
func TestE1GoalDeferredWhileBackgroundWorkRuns(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{judge(true, "bg-done is in the output"), {
		Name: "goal", Match: "A session-scoped Stop hook is now active with condition:",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_g1", "Bash", map[string]any{
				"command": "sleep 2; echo bg-done", "description": "slow job", "run_in_background": true,
			})}},
			{Text: []string{"started the job; waiting for it"}},
		},
	}}, Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"the job printed bg-done"}}}, Then: "repeat_last"}})
	g, err := e.c.GoalSet(ctx, e.sid, "the job printed bg-done", 0)
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(g.TurnID, "COMPLETED")
	waitUntil(t, 5*time.Second, "the evaluation to be deferred", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		return err == nil && cur != nil && cur.Deferred != nil
	})
	if evs, _ := e.d.App.EventsReplay(ctx, e.sid, 0, 1000, []string{"goal.evaluated"}); len(evs) != 0 {
		t.Fatalf("evaluated while background work ran: %d", len(evs))
	}
	waitUntil(t, 15*time.Second, "the goal to be achieved", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		return err == nil && cur == nil
	})
	evs, err := e.d.App.EventsReplay(ctx, e.sid, 0, 1000, []string{"goal.deferred", "goal.evaluated", "goal.achieved"})
	if err != nil || len(evs) != 3 || evs[0].Type != "goal.deferred" || evs[1].Type != "goal.evaluated" || !strings.Contains(string(evs[0].Payload), "sleep 2; echo bg-done") {
		t.Fatalf("goal events: %v %v", evs, err)
	}
	for _, tr := range e.turns() {
		if tr.Metadata["trigger"] == "goal_continue" || tr.Metadata["trigger"] == "goal_checkin" {
			t.Fatalf("unexpected %s turn", tr.Metadata["trigger"])
		}
	}
}

// OWN-120: a goal's deferral state is stored with the goal. After a
// daemon restart goal.get still reports the deferred evaluation, with
// the run's start as it was, and the idle check-in is armed again
// (before, the restarted daemon knew of no deferral and armed nothing).
func TestE1GoalDeferralSurvivesRestart(t *testing.T) {
	e := startE1(t, func(c *config.Config) { c.Processes.Shutdown = "leave" })
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{judge(false, "the job has not printed yet"), {
		Name: "goal", Match: "A session-scoped Stop hook is now active with condition:",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_g1", "Bash", map[string]any{
				"command": "sleep 60; echo bg-done", "description": "slow job", "run_in_background": true,
			})}},
			{Text: []string{"started the job; waiting for it"}},
		},
	}}, Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"still waiting"}}}, Then: "repeat_last"}})
	g, err := e.c.GoalSet(ctx, e.sid, "the job printed bg-done", 0)
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(g.TurnID, "COMPLETED")
	var before *client.GoalDeferred
	waitUntil(t, 5*time.Second, "the evaluation to be deferred", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		if err == nil && cur != nil && cur.Deferred != nil && cur.Deferred.NextCheckinAt != nil {
			before = cur.Deferred
		}
		return before != nil
	})
	e.d.Stop()
	e.d.Restart(t)
	e.reconnect()
	cur, err := e.c.GoalGet(ctx, e.sid)
	if err != nil || cur == nil || cur.Deferred == nil {
		t.Fatalf("goal after the restart: %+v, %v", cur, err)
	}
	if d := cur.Deferred; !d.Since.Equal(before.Since) || d.Checkins != 0 || d.IdleCheckins != 0 || d.NextCheckinAt == nil {
		t.Fatalf("deferral after the restart: %+v, before %+v", d, before)
	}
	// The check-in is due 30 minutes after the run began, as before the
	// restart (the timer is armed again for what is left of it).
	if at, want := *cur.Deferred.NextCheckinAt, before.Since.Add(30*time.Minute); at.Sub(want).Abs() > 5*time.Second {
		t.Fatalf("next check-in at %s, want about %s", at, want)
	}
	if _, err := e.c.GoalClear(ctx, e.sid); err != nil {
		t.Fatal(err)
	}
}

// The owner's report: a goal turn that launched a background agent and
// went idle must not be evaluated (and woken with "not met") while the
// agent runs; the agent's completion notice turn is evaluated.
func TestE1GoalDeferredWhileBackgroundAgentRuns(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{judge(true, "the agent reported"), {
		Name: "child", Match: "^Survey the repo",
		Steps: []fake.ScriptStep{{Text: []string{"survey done"}, Hold: "child-turn"}},
	}, {
		Name: "goal", Match: "A session-scoped Stop hook is now active with condition:",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_a1", "Agent", map[string]any{
				"description": "Survey", "prompt": "Survey the repo", "run_in_background": true,
			})}},
			{Text: []string{"launched the survey agent"}},
		},
	}}, Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"the survey agent reported"}}}, Then: "repeat_last"}})
	g, err := e.c.GoalSet(ctx, e.sid, "the survey agent reported", 0)
	if err != nil {
		t.Fatal(err)
	}
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := e.d.Fake().WaitHeld(hctx, "child-turn"); err != nil {
		t.Fatalf("the agent did not start: %v", err)
	}
	e.waitTurn(g.TurnID, "COMPLETED")
	waitUntil(t, 5*time.Second, "the evaluation to be deferred", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		return err == nil && cur != nil && cur.Deferred != nil
	})
	e.assertQuiet(300*time.Millisecond, "deferred goal")
	if evs, _ := e.d.App.EventsReplay(ctx, e.sid, 0, 1000, []string{"goal.evaluated"}); len(evs) != 0 {
		t.Fatalf("evaluated while the agent ran: %d", len(evs))
	}
	evs, _ := e.d.App.EventsReplay(ctx, e.sid, 0, 1000, []string{"goal.deferred"})
	if len(evs) != 1 || !strings.Contains(string(evs[0].Payload), `"kind":"subagent"`) || !strings.Contains(string(evs[0].Payload), `"text":"Survey"`) {
		t.Fatalf("goal.deferred: %v", evs)
	}
	e.d.Fake().Release("child-turn")
	waitUntil(t, 15*time.Second, "the goal to be achieved", func() bool {
		cur, err := e.c.GoalGet(ctx, e.sid)
		return err == nil && cur == nil
	})
	if evs, _ := e.d.App.EventsReplay(ctx, e.sid, 0, 1000, []string{"goal.evaluated"}); len(evs) != 1 {
		t.Fatalf("evaluations: %d", len(evs))
	}
}
