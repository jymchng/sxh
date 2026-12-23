package server_test

// L3 tests of BE-E1 (processes, monitors, tool.background, schedules,
// goals) against a real daemon over the Unix socket.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

type e1 struct {
	t   *testing.T
	d   *daemontest.Daemon
	c   *client.Client
	sid string
	ws  string
}

// startE1 starts a daemon where Bash is allowed and schedules
// tick fast, creates a session and attaches a controller.
func startE1(t *testing.T, configure func(*config.Config)) *e1 {
	t.Helper()
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
		c.Schedules.Tick = config.Duration(50 * time.Millisecond)
		c.Schedules.MinInterval = config.Duration(200 * time.Millisecond)
		c.Monitors.BatchWindow = config.Duration(100 * time.Millisecond)
		c.Processes.StopGrace = config.Duration(time.Second)
		if configure != nil {
			configure(c)
		}
	}})
	e := &e1{t: t, d: d, ws: filepath.Join(d.Dir, "ws")}
	if err := os.MkdirAll(e.ws, 0o755); err != nil {
		t.Fatal(err)
	}
	e.c = d.Client(t)
	e.sid = e.newSession("e1")
	return e
}

func (e *e1) newSession(name string) string {
	e.t.Helper()
	ctx := context.Background()
	created, err := e.c.SessionCreate(ctx, name, e.ws, "")
	if err != nil {
		e.t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := e.c.SessionAttach(ctx, sid, "controller"); err != nil {
		e.t.Fatal(err)
	}
	return sid
}

// reconnect replaces the controller client after a daemon restart.
func (e *e1) reconnect() {
	e.t.Helper()
	e.c = e.d.Client(e.t)
	if _, err := e.c.SessionAttach(context.Background(), e.sid, "controller"); err != nil {
		e.t.Fatal(err)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (e *e1) turns() []*turn.Turn {
	e.t.Helper()
	list, err := e.d.App.TurnList(context.Background(), e.sid, 500)
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

// turnsFrom lists the session's turns of one input source.
func (e *e1) turnsFrom(source string) []*turn.Turn {
	var out []*turn.Turn
	for _, tr := range e.turns() {
		if tr.Metadata["source"] == source {
			out = append(out, tr)
		}
	}
	return out
}

func (e *e1) waitTurn(turnID, status string) *turn.Turn {
	e.t.Helper()
	var got *turn.Turn
	waitUntil(e.t, 30*time.Second, "turn "+turnID+" "+status, func() bool {
		tr, err := e.d.App.TurnGet(context.Background(), e.sid, turnID)
		got = tr
		return err == nil && tr.Status.String() == status
	})
	return got
}

// waitIdle waits until every turn of the session is terminal.
func (e *e1) waitIdle() {
	e.t.Helper()
	waitUntil(e.t, 10*time.Second, "an idle session", func() bool {
		for _, tr := range e.turns() {
			if !tr.Status.Terminal() {
				return false
			}
		}
		return true
	})
}

// waitSourceTurn waits for a completed turn of source whose input
// contains every part.
func (e *e1) waitSourceTurn(source string, parts ...string) *turn.Turn {
	e.t.Helper()
	var hit *turn.Turn
	waitUntil(e.t, 10*time.Second, source+" turn with "+strings.Join(parts, ", "), func() bool {
		for _, tr := range e.turnsFrom(source) {
			all := tr.Status == turn.Completed
			for _, p := range parts {
				all = all && strings.Contains(tr.Input, p)
			}
			if all {
				hit = tr
				return true
			}
		}
		return false
	})
	return hit
}

// submit runs a user turn to completion.
func (e *e1) submit(input string) *turn.Turn {
	e.t.Helper()
	tr, err := e.c.TurnSubmitWith(context.Background(), e.sid, input, client.SubmitOptions{Queue: true})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.waitTurn(tr.ID, "COMPLETED")
}

// requestText flattens a provider request: system prompt, message text
// and tool results.
func requestText(req providers.Request) string {
	var b strings.Builder
	b.WriteString(req.System)
	for _, m := range req.Messages {
		for _, blk := range m.Blocks {
			switch v := blk.(type) {
			case providers.TextBlock:
				b.WriteString("\n" + v.Text)
			case providers.ToolResultBlock:
				b.WriteString("\n" + v.Content)
			}
		}
	}
	return b.String()
}

func (e *e1) lastRequest() string {
	e.t.Helper()
	reqs := e.d.Fake().Requests()
	if len(reqs) == 0 {
		e.t.Fatal("no provider request")
	}
	return requestText(reqs[len(reqs)-1])
}

func (e *e1) eventTypes(types ...string) map[string]int {
	e.t.Helper()
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 5000, types)
	if err != nil {
		e.t.Fatal(err)
	}
	n := map[string]int{}
	for _, ev := range evs {
		n[ev.Type]++
	}
	return n
}

// noticeItems counts the context items that delivered held notices.
func (e *e1) noticeItems() int {
	e.t.Helper()
	items, err := e.d.App.ConversationList(context.Background(), e.sid, 0, 1000)
	if err != nil {
		e.t.Fatal(err)
	}
	n := 0
	for _, it := range items {
		if it.Type == conversation.Context && (strings.Contains(string(it.Content), "[sxh notices held since your last turn]") ||
			strings.Contains(string(it.Content), "It is delivered in the same turn as a genuine message from the user")) {
			n++
		}
	}
	return n
}

func toolCall(id, name string, args any) fake.ToolCall {
	raw, _ := json.Marshal(args)
	return fake.ToolCall{ID: id, Name: name, Args: raw}
}

// processGone reports whether pid no longer exists.
func processGone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// assertQuiet checks that no new turn starts for a while.
func (e *e1) assertQuiet(d time.Duration, why string) {
	e.t.Helper()
	before := len(e.turns())
	time.Sleep(d)
	if after := len(e.turns()); after != before {
		e.t.Fatalf("%s: %d new turn(s) started", why, after-before)
	}
}

func TestE1ProcessLifecycleLogsAndGroupStop(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	p, err := e.c.ProcessStart(ctx, e.sid, `printf 'a\nb\nc\n'; sleep 30 & echo $! > child.pid; wait`, client.ProcessStartOptions{Name: "srv"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Running() || p.StartedBy != "user" || p.Name != "srv" || p.PID <= 0 || p.Cwd != e.ws {
		t.Fatalf("started: %+v", p)
	}

	// Logs: whole, tail, paged by bytes.
	waitUntil(t, 5*time.Second, "the log", func() bool {
		l, err := e.c.ProcessLogs(ctx, p.ID, client.ProcessLogsOptions{})
		return err == nil && l.Chunk == "a\nb\nc\n"
	})
	tail, err := e.c.ProcessLogs(ctx, p.ID, client.ProcessLogsOptions{TailLines: 1})
	if err != nil || tail.Chunk != "c\n" || tail.EOF {
		t.Fatalf("tail: %+v %v", tail, err)
	}
	page, err := e.c.ProcessLogs(ctx, p.ID, client.ProcessLogsOptions{MaxBytes: 2})
	if err != nil || page.Chunk != "a\n" || page.NextOffset != 2 {
		t.Fatalf("page 1: %+v %v", page, err)
	}
	page, err = e.c.ProcessLogs(ctx, p.ID, client.ProcessLogsOptions{Offset: page.NextOffset})
	if err != nil || page.Chunk != "b\nc\n" || page.End != 6 {
		t.Fatalf("page 2: %+v %v", page, err)
	}

	list, err := e.c.ProcessList(ctx, client.ProcessListOptions{SessionID: e.sid})
	if err != nil || len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("list: %+v %v", list, err)
	}
	if list, _ := e.c.ProcessList(ctx, client.ProcessListOptions{SessionID: e.sid, Status: "exited"}); len(list) != 0 {
		t.Fatalf("status filter: %+v", list)
	}

	// Stop signals the whole process group: the backgrounded child dies.
	var child int
	waitUntil(t, 5*time.Second, "child.pid", func() bool {
		b, err := os.ReadFile(filepath.Join(e.ws, "child.pid"))
		child, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil && child > 0
	})
	stopped, err := e.c.ProcessStop(ctx, p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Running() || stopped.Detail != "stopped by user" {
		t.Fatalf("stopped: %+v", stopped)
	}
	waitUntil(t, 5*time.Second, "the child to die", func() bool {
		return errors.Is(syscall.Kill(child, 0), syscall.ESRCH)
	})
	l, err := e.c.ProcessLogs(ctx, p.ID, client.ProcessLogsOptions{})
	if err != nil || !l.EOF {
		t.Fatalf("logs after the end: %+v %v", l, err)
	}
	if n := e.eventTypes("process.started", "process.exited"); n["process.started"] != 1 || n["process.exited"] != 1 {
		t.Fatalf("durable events: %v", n)
	}
	// A user's own process without notify_on_exit starts no turn.
	e.assertQuiet(300*time.Millisecond, "user stop")
	if _, err := e.c.ProcessGet(ctx, "proc_missing"); rpcCode(err) != -32001 {
		t.Fatalf("unknown process: %v", err)
	}
}

func TestE1ProcessExitTriggerStartsATurn(t *testing.T) {
	e := startE1(t, nil)
	p, err := e.c.ProcessStart(context.Background(), e.sid, "echo done-xyz", client.ProcessStartOptions{NotifyOnExit: true})
	if err != nil {
		t.Fatal(err)
	}
	tr := e.waitSourceTurn("system", "<task-id>"+p.ID+"</task-id>", `Background command "echo done-xyz" completed (exit code 0)`)
	if tr.Metadata["trigger"] != "process_exit" {
		t.Fatalf("trigger metadata: %v", tr.Metadata)
	}
}

func TestE1ObserverCannotDriveProcessesSchedulesOrGoals(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	p, err := e.c.ProcessStart(ctx, e.sid, "sleep 30", client.ProcessStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sch, err := e.c.ScheduleCreate(ctx, e.sid, "tick", client.ScheduleCreateOptions{IntervalMS: 3_600_000})
	if err != nil {
		t.Fatal(err)
	}
	obs := e.d.Client(t)
	if _, err := obs.SessionAttach(ctx, e.sid, "observer"); err != nil {
		t.Fatal(err)
	}
	denied := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "controller role required") {
			t.Fatalf("observer %s must be denied: %v", what, err)
		}
	}
	_, err = obs.ProcessStart(ctx, e.sid, "true", client.ProcessStartOptions{})
	denied("process.start", err)
	_, err = obs.ProcessStop(ctx, p.ID, "")
	denied("process.stop", err)
	_, err = obs.ToolBackground(ctx, e.sid, "call_x")
	denied("tool.background", err)
	_, err = obs.ScheduleCreate(ctx, e.sid, "x", client.ScheduleCreateOptions{IntervalMS: 3_600_000})
	denied("schedule.create", err)
	off := false
	_, err = obs.ScheduleUpdate(ctx, sch.ID, &off, nil)
	denied("schedule.update", err)
	_, err = obs.ScheduleDelete(ctx, sch.ID)
	denied("schedule.delete", err)
	_, err = obs.GoalSet(ctx, e.sid, "tests pass", 0)
	denied("session.goal.set", err)
	_, err = obs.GoalClear(ctx, e.sid)
	denied("session.goal.clear", err)

	// Reads stay open to observers.
	if list, err := obs.ProcessList(ctx, client.ProcessListOptions{SessionID: e.sid}); err != nil || len(list) != 1 {
		t.Fatalf("observer process.list: %v %v", list, err)
	}
	if _, err := obs.ProcessLogs(ctx, p.ID, client.ProcessLogsOptions{}); err != nil {
		t.Fatal(err)
	}
	if list, err := obs.ScheduleList(ctx, e.sid, false); err != nil || len(list) != 1 {
		t.Fatalf("observer schedule.list: %v %v", list, err)
	}
	if g, err := obs.GoalGet(ctx, e.sid); err != nil || g != nil {
		t.Fatalf("observer goal.get: %v %v", g, err)
	}
	if p2, _ := e.c.ProcessGet(ctx, p.ID); !p2.Running() {
		t.Fatalf("the observer's denied stop stopped it: %+v", p2)
	}
}

func TestE1ToolBackgroundPromotesARunningShellCall(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "bg", Match: "^long job",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_bg1", "Bash", map[string]any{"command": "echo started; sleep 2.5; echo finished"})}},
			{Text: []string{"moved on"}},
		},
	}}})
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "long job", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var p *client.Process
	waitUntil(t, 5*time.Second, "tool.background to succeed", func() bool {
		p, err = e.c.ToolBackground(ctx, e.sid, "call_bg1")
		return err == nil
	})
	if !p.Promoted || !p.Running() || p.StartedBy != "agent" || p.CallID != "call_bg1" {
		t.Fatalf("promoted: %+v", p)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	if now, _ := e.c.ProcessGet(ctx, p.ID); !now.Running() {
		t.Fatal("the turn waited for the backgrounded command")
	}
	reqs := e.d.Fake().RequestsFor("bg")
	if len(reqs) != 2 || !strings.Contains(requestText(reqs[1]), "Command was manually backgrounded by user with ID: "+p.ID+". Output is being written to: ") {
		t.Fatalf("tool result: %q", requestText(reqs[len(reqs)-1]))
	}
	if _, err := e.c.ToolBackground(ctx, e.sid, "call_bg1"); rpcCode(err) != -32001 {
		t.Fatalf("second promotion: %v", err)
	}
	// The promoted process tells the agent when it exits.
	e.waitSourceTurn("system", p.ID, "finished")
}

func TestE1RunInBackgroundAndUserStopNotice(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "bg", Match: "^bg start",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_r1", "Bash", map[string]any{"command": "sleep 30", "run_in_background": true})}},
			{Text: []string{"started"}},
		},
	}}})
	e.submit("bg start")
	list, err := e.c.ProcessList(ctx, client.ProcessListOptions{SessionID: e.sid})
	if err != nil || len(list) != 1 || list[0].StartedBy != "agent" || !list[0].Running() || !list[0].NotifyOnExit {
		t.Fatalf("background process: %+v %v", list, err)
	}
	p := list[0]
	if reqs := e.d.Fake().RequestsFor("bg"); !strings.Contains(requestText(reqs[1]), p.ID) {
		t.Fatalf("the tool result does not name the process: %q", requestText(reqs[1]))
	}

	// A user stop of the agent's process starts no turn; the agent hears
	// about it at the start of the next user turn, once.
	if _, err := e.c.ProcessStop(ctx, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.assertQuiet(400*time.Millisecond, "user stop")
	e.submit("what now")
	got := e.lastRequest()
	// Claude Code's notice of a task the user stopped, in the frame of
	// a notification delivered with the user's message (BG-35).
	if !strings.Contains(got, "It is delivered in the same turn as a genuine message from the user") ||
		!strings.Contains(got, "<task-id>"+p.ID+"</task-id>") || !strings.Contains(got, "<status>killed</status>") ||
		!strings.Contains(got, "was stopped by the user</summary>") {
		t.Fatalf("held notice not delivered: %q", got)
	}
	e.submit("and now")
	if n := e.noticeItems(); n != 1 {
		t.Fatalf("held notices delivered as %d context items, want 1", n)
	}

	// process.stop {notice: false} (feature process_stop_quiet) holds
	// no notice.
	e.submit("bg start")
	list, err = e.c.ProcessList(ctx, client.ProcessListOptions{SessionID: e.sid, Status: "running"})
	if err != nil || len(list) != 1 {
		t.Fatalf("second background process: %+v %v", list, err)
	}
	if err := e.c.Do(ctx, "process.stop", map[string]any{"process_id": list[0].ID, "notice": false}, nil); err != nil {
		t.Fatal(err)
	}
	e.submit("quiet now")
	if got := e.lastRequest(); strings.Contains(got, "<task-id>"+list[0].ID+"</task-id>") {
		t.Fatalf("a quiet stop held a notice: %q", got)
	}
}

func TestE1AgentProcessToolsStayInTheirSession(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	mine, err := e.c.ProcessStart(ctx, e.sid, "echo out-1; echo out-2; sleep 30", client.ProcessStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	other := e.newSession("other")
	theirs, err := e.c.ProcessStart(ctx, other, "sleep 30", client.ProcessStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "output", func() bool {
		l, err := e.c.ProcessLogs(ctx, mine.ID, client.ProcessLogsOptions{})
		return err == nil && strings.Contains(l.Chunk, "out-2")
	})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "tools", Match: "^use tools",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("c3", "TaskStop", map[string]any{"process_id": theirs.ID})}},
			{ToolCalls: []fake.ToolCall{toolCall("c4", "TaskStop", map[string]any{"task_id": mine.ID})}},
			{Text: []string{"done"}},
		},
	}}})
	e.submit("use tools")
	reqs := e.d.Fake().RequestsFor("tools")
	if len(reqs) != 3 {
		t.Fatalf("%d requests", len(reqs))
	}
	result := func(i int) string { // the newest tool result of request i
		msgs := reqs[i].Messages
		for j := len(msgs) - 1; j >= 0; j-- {
			for _, b := range msgs[j].Blocks {
				if tr, ok := b.(providers.ToolResultBlock); ok {
					return tr.Content
				}
			}
		}
		return ""
	}
	if r := result(1); r != "<tool_use_error>No task found with ID: "+theirs.ID+"</tool_use_error>" {
		t.Fatalf("another session's process was stoppable: %q", r)
	}
	if r := result(2); !strings.HasPrefix(r, `{"message":"Successfully stopped task: `+mine.ID+" (") || !strings.Contains(r, `"task_type":"local_bash","command":"`) {
		t.Fatalf("TaskStop task_id: %q", r)
	}
	if p, _ := e.c.ProcessGet(ctx, theirs.ID); !p.Running() {
		t.Fatal("the agent stopped another session's process")
	}
	p, err := e.c.ProcessGet(ctx, mine.ID)
	if err != nil || p.Running() || p.Detail != "stopped by agent" {
		t.Fatalf("TaskStop: %+v %v", p, err)
	}
	// The agent stopped it itself: no turn, no notice.
	e.assertQuiet(300*time.Millisecond, "agent stop")
	e.submit("next")
	if e.noticeItems() != 0 {
		t.Fatal("a notice was held for the agent's own stop")
	}
}

// Background work is daemon-owned: a client leaving stops nothing, and a
// new client sees it running.
func TestE1ProcessesSurviveClientExit(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	p, err := e.c.ProcessStart(ctx, e.sid, "sleep 30", client.ProcessStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.c.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	e.reconnect()
	got, err := e.c.ProcessGet(ctx, p.ID)
	if err != nil || !got.Running() || got.PID != p.PID {
		t.Fatalf("after the client left: %+v %v", got, err)
	}
	if processGone(p.PID) {
		t.Fatal("the process died with its client")
	}
}
