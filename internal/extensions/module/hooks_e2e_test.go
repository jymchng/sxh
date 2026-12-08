package extmodule_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func hookList(specs ...config.HookSpec) config.HookList { return config.HookList(specs) }

// TestHookBlocksToolCall: a PreToolUse hook exiting 2 denies the call
// before it runs; the model receives the reason as the tool result and
// the denial is a durable hook.executed event every client sees. A hook
// over its timeout is killed and the call continues; PostToolUse
// context reaches the model.
func TestHookBlocksToolCall(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{
		files: map[string]string{"secret.txt": "TOP-SECRET-CONTENT"},
		configure: func(c *config.Config) {
			c.Hooks.PreToolUse = hookList(
				config.HookSpec{Matcher: "Read", Command: `echo "reading is not allowed here" >&2; exit 2`},
				config.HookSpec{Matcher: "Glob", Command: "sleep 30", Timeout: config.Duration(time.Second)},
			)
			c.Hooks.PostToolUse = hookList(
				config.HookSpec{Matcher: "Glob|Grep", Command: `echo '{"additionalContext":"POST-HOOK-NOTE"}'`},
			)
			c.Tools.OptIn = []string{"Glob"}
		},
	})
	ctx := context.Background()
	sid := e.session(e.c, "controller")

	hl, err := e.c.HooksList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	// Events are names from Claude Code 2.1.337's list (35); sxh fires
	// those it has, DirectoryAdded (since /add-dir), TaskCreated and
	// TaskCompleted among them.
	if len(hl.Hooks) != 3 || len(hl.Events) < 18 || !slices.Contains(hl.Events, "DirectoryAdded") || !slices.Contains(hl.Events, "TaskCreated") || !slices.Contains(hl.Events, "TaskCompleted") {
		t.Fatalf("hooks.list = %+v", hl)
	}
	if h := hl.Hooks[0]; h.Event != "PreToolUse" || h.Matcher != "Read" || h.Scope != "user" || h.Source != "config:hooks" || h.TimeoutMS != 60000 {
		t.Fatalf("hook[0] = %+v", h)
	}
	if hl.Hooks[1].TimeoutMS != 1000 {
		t.Fatalf("hook[1] timeout = %d", hl.Hooks[1].TimeoutMS)
	}

	// 1. Blocked call.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"secret.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	last := reqText(reqs[len(reqs)-1])
	if !strings.Contains(last, "reading is not allowed here") {
		t.Fatalf("model did not get the hook reason: %s", last)
	}
	if strings.Contains(last, "TOP-SECRET-CONTENT") {
		t.Fatal("blocked tool ran anyway")
	}
	evs := e.events(sid, "hook.executed")
	if len(evs) != 1 {
		t.Fatalf("hook.executed = %v", evs)
	}
	ev := evs[0]
	if ev["event"] != "PreToolUse" || ev["blocked"] != true || ev["tool"] != "Read" || ev["call_id"] != "c1" ||
		ev["exit_code"] != float64(2) || !strings.Contains(ev["message"].(string), "reading is not allowed") || ev["scope"] != "user" {
		t.Fatalf("hook.executed = %v", ev)
	}

	// 2. Timed-out hook: killed after 1s, the call continues.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c2", Tool: "Glob", Args: json.RawMessage(`{"pattern":"*.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	start := time.Now()
	if tr := e.run(e.c, sid, "list"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("hook timeout not enforced: turn took %s", d)
	}
	reqs = e.d.Fake().Requests()
	last = reqText(reqs[len(reqs)-1])
	if !strings.Contains(last, "secret.txt") {
		t.Fatalf("tool did not run after the hook timed out: %s", last)
	}
	if !strings.Contains(last, "POST-HOOK-NOTE") {
		t.Fatalf("PostToolUse context missing: %s", last)
	}
	evs = e.events(sid, "hook.executed")
	if len(evs) != 3 {
		t.Fatalf("hook.executed = %v", evs)
	}
	to := evs[1]
	if to["timed_out"] != true || to["blocked"] != false || to["exit_code"] != float64(-1) || to["duration_ms"].(float64) > 10000 {
		t.Fatalf("timed-out hook = %v", to)
	}
	if post := evs[2]; post["event"] != "PostToolUse" || post["blocked"] != false {
		t.Fatalf("post hook = %v", post)
	}
}

// TestPromptAndSessionHooks: SessionStart context reaches the model; a
// UserPromptSubmit hook blocks a turn before the model is called; Stop
// hooks run at turn end.
func TestPromptAndSessionHooks(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{
			Command: `if grep -q forbidden; then echo "prompt rejected by policy" >&2; exit 2; fi`,
		})
		c.Hooks.SessionStart = hookList(config.HookSpec{
			Command: `echo SESSION-START-CONTEXT; sed -n 's/.*"source":"\([a-z]*\)".*/SOURCE-\1/p'`,
		})
		c.Hooks.Stop = hookList(config.HookSpec{Command: `cat > /dev/null; exit 0`})
	}})
	sid := e.session(e.c, "controller")

	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if txt := reqText(e.d.Fake().Requests()[0]); !strings.Contains(txt, "SESSION-START-CONTEXT") || !strings.Contains(txt, "SOURCE-startup") {
		t.Fatalf("SessionStart context did not reach the model: %s", txt)
	}

	tr := e.run(e.c, sid, "do the forbidden thing")
	if tr.Status != "CANCELLED" || !strings.Contains(tr.Error, "prompt rejected by policy") {
		t.Fatalf("blocked turn = %+v", tr)
	}
	if n := len(e.d.Fake().Requests()); n != 1 {
		t.Fatalf("blocked prompt reached the model (%d requests)", n)
	}

	var seen []string
	for _, ev := range e.events(sid, "hook.executed") {
		seen = append(seen, ev["event"].(string)+":"+map[bool]string{true: "blocked", false: "ok"}[ev["blocked"] == true])
	}
	want := []string{"SessionStart:ok", "UserPromptSubmit:ok", "Stop:ok", "UserPromptSubmit:blocked"}
	if strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("hook runs = %v, want %v", seen, want)
	}
	if m := e.events(sid, "hook.executed")[0]["matcher"]; m != "" {
		t.Fatalf("SessionStart matcher = %v", m)
	}

	// After a daemon restart the next turn runs SessionStart again with
	// source "resume".
	e.d.Restart(t)
	e.c = e.d.Client(t)
	if _, err := e.c.SessionAttach(context.Background(), sid, "controller"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"back"}})
	if tr := e.run(e.c, sid, "hello after restart"); tr.Status != "COMPLETED" {
		t.Fatalf("turn after restart = %+v", tr)
	}
	var starts int
	for _, ev := range e.events(sid, "hook.executed") {
		if ev["event"] == "SessionStart" {
			starts++
		}
	}
	if starts != 2 {
		t.Fatalf("SessionStart runs = %d, want 2", starts)
	}
	if txt := reqText(e.d.Fake().Requests()[0]); !strings.Contains(txt, "SOURCE-resume") {
		t.Fatalf("SessionStart after restart is not a resume: %s", txt)
	}
}

// TestNotificationHook: Notification hooks run when the session needs
// the user (an approval is requested), once per request.
func TestNotificationHook(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.Notification = hookList(config.HookSpec{Matcher: "permission_prompt", Command: `cat > /dev/null; echo notified`})
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "n1", Tool: "Bash", Args: json.RawMessage(`{"command":"echo hi"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if _, err := e.c.TurnSubmitWith(ctx, sid, "run it", client.SubmitOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Notification hook", func() bool { return len(e.events(sid, "hook.executed")) > 0 })
	ev := e.events(sid, "hook.executed")[0]
	if ev["event"] != "Notification" || ev["matcher"] != "permission_prompt" || ev["blocked"] != false || ev["exit_code"] != float64(0) {
		t.Fatalf("notification hook = %v", ev)
	}
	var pending struct {
		Approvals []struct {
			ID string `json:"id"`
		} `json:"approvals"`
	}
	if err := e.c.Do(ctx, "permission.list", map[string]any{"session_id": sid, "state": "PENDING"}, &pending); err != nil {
		t.Fatal(err)
	}
	if len(pending.Approvals) != 1 {
		t.Fatalf("pending approvals = %+v", pending)
	}
	if _, err := e.c.Deny(ctx, pending.Approvals[0].ID, "test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "turn end", func() bool {
		turns, err := e.d.App.TurnList(ctx, sid, 1)
		return err == nil && len(turns) == 1 && turns[0].Status.String() == "COMPLETED"
	})
	if n := len(e.events(sid, "hook.executed")); n != 1 {
		t.Fatalf("notification hook ran %d times", n)
	}
}
