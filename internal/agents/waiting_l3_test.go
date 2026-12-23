package agents_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// AGENT-11: a background child that ends its turn while a shell it
// started still runs stays alive (one durable subagent.waiting in the
// parent, session.tree shows `waiting on 1 shell`). The
// shell's exit notice continues the same run, which then finishes once:
// one subagent.started, one subagent.completed; the parent's model gets
// Claude Code's waiting notice, then the completion notice.
func TestChildWaitsOnItsShellThenFinishesOnce(t *testing.T) {
	h := start(t)
	sh, _ := json.Marshal(map[string]any{"command": "env sleep 2", "description": "Wait for the build", "run_in_background": true})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "builder", "BUILDER go", true)),
			text("started"),
		}},
		{Name: "child", Match: "^BUILDER", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "s1", Name: "Bash", Args: sh}),
			text("build started"),
		}},
		{Name: "exit", Match: "Background command", Steps: []fake.ScriptStep{text("build finished")}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "approver")
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")

	// Blocked on approval first: the tree says which tool and since when.
	var apID string
	h.eventually("child approval in the tree", func() bool {
		root, err := h.c.SessionTree(h.ctx, sid)
		if err != nil || len(root.Children) != 1 {
			return false
		}
		c := root.Children[0]
		if c.PendingApprovals != 1 || c.ApprovalTool != "Bash" || c.ApprovalSince == nil {
			return false
		}
		evs := h.events(c.SessionID, "permission.requested")
		if len(evs) == 0 {
			return false
		}
		apID, _ = payload(evs[0])["approval_id"].(string)
		return apID != ""
	})
	if _, err := h.c.Approve(h.ctx, apID, ""); err != nil {
		t.Fatal(err)
	}
	h.eventually("subagent.waiting", func() bool { return len(h.events(sid, "subagent.waiting")) == 1 })
	w := payload(h.events(sid, "subagent.waiting")[0])
	if w["shells"].(float64) != 1 || w["activity"] != "waiting on 1 shell" || w["since"] == "" {
		t.Fatalf("waiting payload %v", w)
	}
	if n := len(h.events(sid, "subagent.completed")); n != 0 {
		t.Fatalf("the run finished while its shell runs (%d completions)", n)
	}
	root, err := h.c.SessionTree(h.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	c := root.Children[0]
	if c.Status != "running" || c.Waiting == nil || c.Waiting.Shells != 1 || !strings.HasPrefix(c.Activity, "waiting on 1 shell") || c.EndedAt != nil {
		t.Fatalf("tree child while waiting: %+v (waiting %+v)", c, c.Waiting)
	}

	// The shell exits: its notice continues the run, which then ends.
	deadline := time.Now().Add(20 * time.Second)
	for len(h.events(sid, "subagent.completed")) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the run did not finish after its shell exited")
		}
		time.Sleep(50 * time.Millisecond)
	}
	done := payload(h.events(sid, "subagent.completed")[0])
	if done["status"] != "completed" || done["result_preview"] != "build finished" || done["run"].(float64) != 1 {
		t.Fatalf("completed %v", done)
	}
	if n := len(h.events(sid, "subagent.started")); n != 1 {
		t.Fatalf("%d subagent.started, want 1 (the exit notice continues the run)", n)
	}
	// Claude Code notifies the parent's model twice: the waiting notice
	// (interim result, its own note), then the end of the run.
	h.eventually("two notifications", func() bool { return len(h.d.Fake().RequestsFor("notice")) >= 2 })
	var notices []string
	for _, r := range h.d.Fake().RequestsFor("notice") {
		notices = append(notices, r.Messages[len(r.Messages)-1].Text())
	}
	child := h.children(sid)[0]
	if n := notices[0]; !strings.Contains(n, "<task-id>"+child+"</task-id>\n<tool-use-id>c1</tool-use-id>\n<output-file>"+outputFileOf(n)+"</output-file>\n<status>completed</status>\n<summary>Agent \"builder\" is waiting on its own background work</summary>\n<note>This agent stopped with background work of its own still running. It may resume on its own when that work completes or reports, and the same task-id notifies again if it does; the result below may be interim.</note>\n<result>build started</result>\n<usage><subagent_tokens>") {
		t.Fatalf("waiting notice %q", n)
	}
	if n := notices[len(notices)-1]; !strings.Contains(n, "\" finished</summary>\n<note>A task-notification fires each time") || !strings.Contains(n, "<result>build finished</result>") {
		t.Fatalf("final notice %q", n)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(h.events(sid, "subagent.completed")); n != 1 {
		t.Fatalf("%d completions", n)
	}
	root, _ = h.c.SessionTree(h.ctx, sid)
	if c := root.Children[0]; c.Waiting != nil || c.EndedAt == nil || c.Status != "completed" {
		t.Fatalf("tree child after: %+v", c)
	}
}

// AGENT-20: the parent hears how many background shells a child runs
// (ephemeral subagent.shells), when one starts and when it ends, so the
// footer's pill counts a subagent's shells as Claude Code does.
func TestChildShellsReportedToParent(t *testing.T) {
	h := start(t)
	sh, _ := json.Marshal(map[string]any{"command": "env sleep 1", "description": "Short wait", "run_in_background": true})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "builder", "BUILDER go", true)),
			text("started"),
		}},
		{Name: "child", Match: "^BUILDER", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "s1", Name: "Bash", Args: sh}),
			text("build started"),
		}},
		{Name: "exit", Match: "Background command", Steps: []fake.ScriptStep{text("build finished")}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "approver")
	st, err := h.c.Subscribe(h.ctx, sid, 0, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Unsubscribe()
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")
	var apID string
	h.eventually("child approval", func() bool {
		for _, c := range h.children(sid) {
			if evs := h.events(c, "permission.requested"); len(evs) > 0 {
				apID, _ = payload(evs[0])["approval_id"].(string)
			}
		}
		return apID != ""
	})
	if _, err := h.c.Approve(h.ctx, apID, ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	var seen []float64
	progressCmd, toolUse, output := false, false, false
	for len(seen) < 2 {
		env, ok := st.Next(ctx)
		if !ok {
			t.Fatalf("subagent.shells seen %v, want [1 0]", seen)
		}
		if env.Type == "subagent.progress" {
			var p struct {
				Command    string `json:"command"`
				CallID     string `json:"call_id"`
				Background bool   `json:"background"`
				ToolUse    string `json:"tool_use"`
				Output     int64  `json:"output_tokens"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			// AGENT-08: the call as the agent detail's Progress lists
			// it; REND-14: the child's output so far.
			toolUse = toolUse || (p.ToolUse == "Bash(env sleep 1)" && p.CallID == "s1")
			output = output || p.Output > 0
			if p.Command == "env sleep 1" && p.CallID == "s1" && p.Background {
				progressCmd = true
			}
			continue
		}
		if env.Type != "subagent.shells" {
			continue
		}
		var p struct {
			Child     string  `json:"child_session_id"`
			Shells    float64 `json:"shells"`
			Processes []struct {
				ID      string `json:"id"`
				Command string `json:"command"`
				Name    string `json:"name"`
			} `json:"processes"`
		}
		if json.Unmarshal(env.Payload, &p) != nil || p.Child == "" || len(p.Processes) != int(p.Shells) {
			t.Fatalf("payload %s", env.Payload)
		}
		if p.Shells == 1 && (p.Processes[0].Command != "env sleep 1" || p.Processes[0].ID == "" || p.Processes[0].Name != "Short wait") {
			t.Fatalf("payload %s", env.Payload)
		}
		seen = append(seen, p.Shells)
	}
	if !progressCmd {
		t.Fatal("no subagent.progress with the shell call's command")
	}
	if !toolUse || !output {
		t.Fatalf("subagent.progress: tool_use %v, output_tokens %v", toolUse, output)
	}
	if seen[0] != 1 || seen[1] != 0 {
		t.Fatalf("subagent.shells %v, want [1 0]", seen)
	}
}

// As Claude Code 2.1.337: a background command a foreground subagent
// started ends with that subagent's run; the run finishes at once
// instead of waiting on it.
func TestForegroundChildShellEndsWithItsRun(t *testing.T) {
	h := start(t)
	sh, _ := json.Marshal(map[string]any{"command": "env sleep 60", "description": "Watch the logs", "run_in_background": true})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "watcher", "WATCHER go", false)),
			text("done"),
		}},
		{Name: "child", Match: "^WATCHER", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "s1", Name: "Bash", Args: sh}),
			text("watching"),
		}},
		{Name: "notice", Match: "Background command|<summary>", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.headlessSession("p", "approver")
	tid := h.submit(sid, "spawn")
	var apID, child string
	h.eventually("the child's Bash approval", func() bool {
		kids := h.children(sid)
		if len(kids) != 1 {
			return false
		}
		child = kids[0]
		evs := h.events(child, "permission.requested")
		if len(evs) == 0 {
			return false
		}
		apID, _ = payload(evs[0])["approval_id"].(string)
		return apID != ""
	})
	if _, err := h.c.Approve(h.ctx, apID, ""); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, tid, "COMPLETED")
	if n := len(h.events(sid, "subagent.waiting")); n != 0 {
		t.Fatalf("a foreground run waited on its shell (%d waiting events)", n)
	}
	h.eventually("one completion", func() bool { return len(h.events(sid, "subagent.completed")) == 1 })
	h.eventually("the shell stopped", func() bool {
		ps, err := h.c.ProcessList(context.Background(), client.ProcessListOptions{SessionID: child})
		if err != nil {
			return false
		}
		for _, p := range ps {
			if p.Running() {
				return false
			}
		}
		return len(ps) == 1
	})
}

// outputFileOf is the output file a notice names.
func outputFileOf(notice string) string {
	_, rest, _ := strings.Cut(notice, "<output-file>")
	f, _, _ := strings.Cut(rest, "</output-file>")
	return f
}
