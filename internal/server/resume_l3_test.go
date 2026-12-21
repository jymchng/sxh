package server_test

// L3 tests, against the real sxh-daemon binary, of turns that survive a
// planned restart whose drain expires and a crash (ARCH-18, feature
// turn_resume), and of the crash-loop cap.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// resumeScript drives a turn "long ..." through shell calls that each
// write a marker file and then sleep, one per model response, before
// the final text. Rule steps are chosen from the conversation itself,
// so a restarted daemon's fresh fake provider continues where the turn
// is.
func resumeScript(calls int, sleep string) string {
	steps := []map[string]any{}
	for i := 1; i <= calls; i++ {
		steps = append(steps, map[string]any{"tool_calls": []map[string]any{{
			"id": fmt.Sprintf("c%d", i), "name": "Bash",
			"args": map[string]any{"command": fmt.Sprintf("echo started > c%d.marker; sleep %s; echo ran >> c%d.done", i, sleep, i), "description": fmt.Sprintf("step %d", i)},
		}}})
	}
	steps = append(steps, map[string]any{"text": []string{"TURN DONE after {{n}} model calls"}})
	raw, _ := json.Marshal(map[string]any{
		"rules":        []map[string]any{{"name": "long", "match": "^long", "steps": steps}},
		"on_exhausted": "echo",
	})
	return string(raw)
}

// allowAll lets the scripted shell calls run without approvals.
const allowAll = `"permissions":{"defaultEffect":"allow","rules":[]}`

func waitFile(t *testing.T, path string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s did not appear within %s", path, within)
}

func waitTurnStatus(t *testing.T, d *realDaemon, sid, tid string, within time.Duration, want ...string) *client.Turn {
	t.Helper()
	deadline := time.Now().Add(within)
	var last *client.Turn
	for time.Now().Before(deadline) {
		c, err := client.DialUnix(context.Background(), d.sock, client.Options{ClientID: "resume-test"})
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			tr, err := c.TurnGet(ctx, sid, tid)
			cancel()
			_ = c.Close()
			if err == nil {
				last = tr
				for _, w := range want {
					if tr.Status == w {
						return tr
					}
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("turn %s did not reach %v within %s; last %+v", tid, want, within, last)
	return nil
}

// toolResults maps the call ids of a session's tool_result items to
// their model-visible output.
func toolResults(t *testing.T, c *client.Client, sid string) map[string]string {
	t.Helper()
	items, err := c.ConversationList(context.Background(), sid, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, it := range items {
		if it.Type != "tool_result" {
			continue
		}
		var r struct {
			CallID string `json:"call_id"`
			Output any    `json:"output"`
		}
		_ = json.Unmarshal(it.Content, &r)
		out[r.CallID] = fmt.Sprint(r.Output)
	}
	return out
}

func replayTypes(t *testing.T, c *client.Client, sid string, types ...string) []client.Envelope {
	t.Helper()
	page, err := c.EventsReplay(context.Background(), sid, 0, 1000, types...)
	if err != nil {
		t.Fatal(err)
	}
	return page.Events
}

func submitLong(t *testing.T, c *client.Client, sid string) string {
	t.Helper()
	tr, err := c.TurnSubmit(context.Background(), sid, "long task", "")
	if err != nil {
		t.Fatal(err)
	}
	return tr["id"].(string)
}

// A planned restart whose drain expires suspends the running turn and
// the new daemon resumes it: the shell call the restart cut off is
// reported to the model as interrupted, and the turn completes.
// sessionEndedText is agent.SessionEndedText: what a call cut by a
// daemon restart records (Claude Code 2.1.353's marker).
const sessionEndedText = "[Tool call interrupted: the session ended before this call's result was recorded, so its outcome is unknown. Check whether it took effect before relying on it or running it again.]"

func TestTurnSurvivesPlannedRestart(t *testing.T) {
	d := newRealDaemonWith(t, allowAll+`,"workers":{"respawnDelay":"100ms"}`, resumeScript(1, "4"))
	oldPID := d.start()
	c := d.control(t)
	sid, _ := d.session(t, c, "rs")
	ws := filepath.Join(d.dir, "rs")
	tid := submitLong(t, c, sid)
	waitFile(t, filepath.Join(ws, "c1.marker"), 15*time.Second)

	if err := c.Do(context.Background(), "runtime.restart", map[string]any{"drain_ms": 300}, nil); err != nil {
		t.Fatalf("runtime.restart: %v", err)
	}
	d.waitPID(func(pid int) bool { return pid != oldPID }, 60*time.Second)
	tr := waitTurnStatus(t, d, sid, tid, 30*time.Second, "COMPLETED", "FAILED", "INTERRUPTED", "CANCELLED")
	if tr.Status != "COMPLETED" || !strings.Contains(tr.Result, "TURN DONE after 2 model calls") {
		t.Fatalf("resumed turn = %+v", tr)
	}
	c2 := d.control(t)
	if res := toolResults(t, c2, sid)["c1"]; res != sessionEndedText { // Claude Code 2.1.353's text for a call whose session ended under it
		t.Fatalf("c1 result = %q", res)
	}
	if s := replayTypes(t, c2, sid, client.EventTurnSuspended); len(s) != 1 {
		t.Fatalf("turn.suspended events = %+v", s)
	}
	r := replayTypes(t, c2, sid, client.EventTurnResumed)
	if len(r) != 1 || !strings.Contains(string(r[0].Payload), `"reason":"restart"`) {
		t.Fatalf("turn.resumed events = %+v", r)
	}
	if n := replayTypes(t, c2, sid, client.EventTurnInterrupted); len(n) != 0 {
		t.Fatalf("turn.interrupted after a planned restart: %+v", n)
	}
}

// After kill -9 the next daemon resumes the running turn: the shell call
// that was running is reported as interrupted and not run again.
func TestTurnSurvivesCrash(t *testing.T) {
	d := newRealDaemonWith(t, allowAll+`,"workers":{"respawnDelay":"100ms"}`, resumeScript(1, "30"))
	pid := d.start()
	c := d.control(t)
	sid, _ := d.session(t, c, "cr")
	ws := filepath.Join(d.dir, "cr")
	tid := submitLong(t, c, sid)
	waitFile(t, filepath.Join(ws, "c1.marker"), 15*time.Second)

	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-d.done
	d.start()
	tr := waitTurnStatus(t, d, sid, tid, 30*time.Second, "COMPLETED", "FAILED", "INTERRUPTED", "CANCELLED")
	if tr.Status != "COMPLETED" || tr.Metadata["resume_count"] != "1" {
		t.Fatalf("resumed turn = %+v", tr)
	}
	c2 := d.control(t)
	if res := toolResults(t, c2, sid)["c1"]; res != sessionEndedText {
		t.Fatalf("c1 result = %q", res)
	}
	r := replayTypes(t, c2, sid, client.EventTurnResumed)
	if len(r) != 1 || !strings.Contains(string(r[0].Payload), `"reason":"crash"`) || !strings.Contains(string(r[0].Payload), `"interrupted_calls":["c1"]`) {
		t.Fatalf("turn.resumed events = %+v", r)
	}
	if _, err := os.Stat(filepath.Join(ws, "c1.done")); err == nil {
		t.Fatal("the interrupted shell call completed or ran again")
	}
}

// A crash loop ends: as Claude Code 2.1.351 gives up on a worker that
// crashed within 5 s of its start three times in a row, a turn lost
// three times in a row within 5 s of its resume is interrupted with a
// notice instead of being resumed again (hubfollow; the cap of 20
// starts is tests/resilience TestCrashRecoveryInterruptsSafelyAndFlushesOutbox's).
func TestTurnCrashLoopIsCapped(t *testing.T) {
	d := newRealDaemonWith(t, allowAll+`,"workers":{"respawnDelay":"100ms"}`, resumeScript(3, "30"))
	pid := d.start()
	c := d.control(t)
	sid, _ := d.session(t, c, "cl")
	ws := filepath.Join(d.dir, "cl")
	tid := submitLong(t, c, sid)
	for i := 1; i <= 3; i++ {
		waitFile(t, filepath.Join(ws, fmt.Sprintf("c%d.marker", i)), 20*time.Second)
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		<-d.done
		pid = d.start()
	}
	tr := waitTurnStatus(t, d, sid, tid, 30*time.Second, "COMPLETED", "FAILED", "INTERRUPTED", "CANCELLED")
	if tr.Status != "INTERRUPTED" || tr.Metadata["interrupted_by"] != "daemon_crash" ||
		!strings.Contains(tr.Error, "Interrupted · sxh-daemon stopped unexpectedly within 5s of resuming this turn, 3 times in a row") {
		t.Fatalf("turn after a crash loop = %+v", tr)
	}
	c2 := d.control(t)
	if r := replayTypes(t, c2, sid, client.EventTurnResumed); len(r) != 2 {
		t.Fatalf("turn.resumed events = %d, want 2", len(r))
	}
	in := replayTypes(t, c2, sid, client.EventTurnInterrupted)
	if len(in) != 1 || !strings.Contains(string(in[0].Payload), `"interrupted_by":"daemon_crash"`) {
		t.Fatalf("turn.interrupted = %+v", in)
	}
	// The session is free again.
	attachSock(t, c2, sid, "controller")
	if _, err := c2.TurnSubmit(context.Background(), sid, "hello again", ""); err != nil {
		t.Fatalf("submit after the crash loop: %v", err)
	}
}

// bgScript makes the turn "bg <n>" start a background shell (the model's
// Bash with run_in_background) and finish; notices are echoed.
const bgScript = `{"rules":[{"name":"bg","match":"^bg","steps":[
  {"tool_calls":[{"id":"c1","name":"Bash","args":{"command":"echo bg-start; sleep 3; echo bg-done","description":"bg job","run_in_background":true}}]},
  {"text":["started"]}]}],"on_exhausted":"echo"}`

// startShells starts, in session sid, a background shell from the model
// and a user "!" command moved to the background (Ctrl+B), and returns
// their process ids once both run.
func startShells(t *testing.T, d *realDaemon, c *client.Client, sid string) (agentProc, userProc string) {
	t.Helper()
	ctx := context.Background()
	tr, err := c.TurnSubmit(ctx, sid, "bg job", "")
	if err != nil {
		t.Fatal(err)
	}
	waitTurnStatus(t, d, sid, tr["id"].(string), 20*time.Second, "COMPLETED")
	list, err := c.ProcessList(ctx, client.ProcessListOptions{SessionID: sid})
	if err != nil || len(list) == 0 {
		t.Fatalf("process.list: %v %+v", err, list)
	}
	for _, p := range list {
		if p.StartedBy == "agent" && p.Running() {
			agentProc = p.ID
		}
	}
	key := fmt.Sprintf("bang-%d", time.Now().UnixNano())
	go func() {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		_, _ = c.SessionShell(sctx, sid, "echo user-start; sleep 4; echo user-done", client.ShellOptions{IdempotencyKey: key})
	}()
	deadline := time.Now().Add(15 * time.Second)
	for userProc == "" && time.Now().Before(deadline) {
		if p, err := c.SessionShellBackground(ctx, sid, "", key); err == nil && p != nil {
			userProc = p.ID
		}
		time.Sleep(50 * time.Millisecond)
	}
	if agentProc == "" || userProc == "" {
		t.Fatalf("background shells: agent %q user %q", agentProc, userProc)
	}
	return agentProc, userProc
}

// checkShellsFinished waits until the processes ended on their own with
// their whole output and their completion notices became turns.
func checkShellsFinished(t *testing.T, d *realDaemon, sid string, procs map[string]string) {
	t.Helper()
	ctx := context.Background()
	raw, _ := os.ReadFile(d.log)
	for id := range procs {
		if !strings.Contains(string(raw), `"msg":"procs: background process adopted from the previous daemon","process":"`+id+`"`) {
			t.Fatalf("process %s was not adopted by the new daemon", id)
		}
	}
	c := d.control(t)
	for id, want := range procs {
		var p *client.Process
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := c.ProcessGet(ctx, id)
			if err == nil && !cur.Running() {
				p = cur
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if p == nil || p.Status != "exited" || p.ExitCode == nil || *p.ExitCode != 0 {
			t.Fatalf("process %s after the restart: %+v", id, p)
		}
		logs, err := c.ProcessLogs(ctx, id, client.ProcessLogsOptions{})
		if err != nil || !strings.Contains(logs.Chunk, want) {
			t.Fatalf("process %s logs: %v %+v", id, err, logs)
		}
		deadline = time.Now().Add(30 * time.Second)
		found := false
		for !found && time.Now().Before(deadline) {
			turns, _ := c.TurnList(ctx, sid, 50)
			for _, tr := range turns {
				if tr.Metadata["process_id"] == id && tr.Metadata["trigger"] == "process_exit" && strings.Contains(tr.Input, "<task-id>"+id+"</task-id>") {
					found = true
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !found {
			t.Fatalf("no completion notice turn for %s", id)
		}
	}
}

// Background shells, from the model and from a user "!" command, keep
// running across a planned restart: the new daemon adopts them, their
// output and completion notices arrive, and stop works on an adopted
// shell (ARCH-19).
func TestShellsSurvivePlannedRestart(t *testing.T) {
	d := newRealDaemonWith(t, allowAll, bgScript)
	oldPID := d.start()
	c := d.control(t)
	sid, _ := d.session(t, c, "sh")
	agentProc, userProc := startShells(t, d, c, sid)
	long, err := c.ProcessStart(context.Background(), sid, "sleep 60", client.ProcessStartOptions{Name: "long"})
	if err != nil {
		t.Fatal(err)
	}
	var caps map[string]any
	if err := c.Do(context.Background(), "runtime.capabilities", nil, &caps); err != nil || !strings.Contains(fmt.Sprint(caps["features"]), "shell_adopt") || !strings.Contains(fmt.Sprint(caps["features"]), "turn_resume") {
		t.Fatalf("capabilities: %v %v", err, caps["features"])
	}

	if err := c.Do(context.Background(), "runtime.restart", map[string]any{"drain_ms": 1000}, nil); err != nil {
		t.Fatalf("runtime.restart: %v", err)
	}
	d.waitPID(func(pid int) bool { return pid != oldPID }, 60*time.Second)
	checkShellsFinished(t, d, sid, map[string]string{agentProc: "bg-done", userProc: "user-done"})

	c2 := d.control(t)
	attachSock(t, c2, sid, "controller")
	p, err := c2.ProcessStop(context.Background(), long.ID, "")
	if err != nil || p.Status != "killed" {
		t.Fatalf("stop an adopted shell: %v %+v", err, p)
	}
}

// After kill -9 the next daemon adopts the background shells the same
// way.
func TestShellsSurviveCrash(t *testing.T) {
	d := newRealDaemonWith(t, allowAll, bgScript)
	pid := d.start()
	c := d.control(t)
	sid, _ := d.session(t, c, "shc")
	agentProc, userProc := startShells(t, d, c, sid)
	long, err := c.ProcessStart(context.Background(), sid, "sleep 60", client.ProcessStartOptions{Name: "long"})
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-d.done
	d.start()
	checkShellsFinished(t, d, sid, map[string]string{agentProc: "bg-done", userProc: "user-done"})

	c2 := d.control(t)
	attachSock(t, c2, sid, "controller")
	p, err := c2.ProcessStop(context.Background(), long.ID, "")
	if err != nil || p.Status != "killed" {
		t.Fatalf("stop an adopted shell: %v %+v", err, p)
	}
}
