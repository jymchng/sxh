package agents_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// D346-09 (Claude Code 2.1.346: "subagents no longer end early, without
// a result, after starting a Monitor, nor lose their task when
// resumed"). A background child starts a Monitor and ends its turn: its
// run stays alive while the monitor runs (subagent.waiting, no
// completion), the monitor's notices continue the same run, and the run
// ends once, with a result. A SendMessage then resumes the child: its
// request still carries the task it was given and what it did.
func TestChildWithMonitorEndsOnceAndKeepsItsTaskWhenResumed(t *testing.T) {
	h := start(t)
	// The monitor reports only once the child waits on it (the test
	// opens the gate): a slow first turn must not outlast it.
	gate := filepath.Join(t.TempDir(), "gate")
	cmd := fmt.Sprintf("until [ -e %s ]; do sleep 0.1; done; echo MON-LINE; sleep 1", gate)
	mon, _ := json.Marshal(map[string]any{"command": cmd, "description": "watch the log", "timeout_ms": 60000})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "watcher", "WATCHER task-marker-7", true)),
			text("started"),
		}},
		{Name: "child", Match: "^WATCHER", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "m1", Name: "Monitor", Args: mon}),
			text("watching"),
		}},
		{Name: "event", Match: "<summary>Monitor ", Then: "repeat_last", Steps: []fake.ScriptStep{text("monitor reported")}},
		{Name: "resumed", Match: "The coordinator sent a message", Steps: []fake.ScriptStep{text("resumed with the task")}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "approver")
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")

	// The child's Monitor call may ask first; the parent's approver allows it.
	approved := false
	h.eventually("subagent.waiting", func() bool {
		if kids := h.children(sid); !approved && len(kids) == 1 {
			if evs := h.events(kids[0], "permission.requested"); len(evs) > 0 {
				if id, _ := payload(evs[0])["approval_id"].(string); id != "" {
					if _, err := h.c.Approve(h.ctx, id, ""); err == nil {
						approved = true
					}
				}
			}
		}
		return len(h.events(sid, "subagent.waiting")) == 1
	})
	if n := len(h.events(sid, "subagent.completed")); n != 0 {
		t.Fatalf("the run finished while its monitor runs (%d completions)", n)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(40 * time.Second)
	for len(h.events(sid, "subagent.completed")) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the run did not finish after its monitor ended")
		}
		time.Sleep(50 * time.Millisecond)
	}
	done := payload(h.events(sid, "subagent.completed")[0])
	if done["status"] != "completed" || done["result_preview"] != "monitor reported" || done["run"].(float64) != 1 {
		t.Fatalf("completed %v", done)
	}
	if n := len(h.events(sid, "subagent.started")); n != 1 {
		t.Fatalf("%d subagent.started, want 1 (the monitor's notices continue the run)", n)
	}
	if len(h.d.Fake().RequestsFor("event")) == 0 {
		t.Fatal("the monitor's notice never reached the child")
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(h.events(sid, "subagent.completed")); n != 1 {
		t.Fatalf("%d completions, want 1", n)
	}

	// Resumed by a message: the task and the earlier work are still there.
	child := h.children(sid)[0]
	res, err := h.c.SendMessage(h.ctx, child, "report again", client.SendMessageOptions{FromSessionID: sid, Wake: boolp(true)})
	if err != nil || res.Outcome != "resumed" || res.TurnID == "" {
		t.Fatalf("resume: %v %+v", err, res)
	}
	h.waitTurn(child, res.TurnID, "COMPLETED")
	r := h.req("resumed", 0)
	all := requestText(r)
	for _, want := range []string{"WATCHER task-marker-7", "watching", "monitor reported"} {
		if !strings.Contains(all, want) {
			t.Fatalf("the resumed child's request lacks %q:\n%s", want, all)
		}
	}
	h.eventually("second completion", func() bool {
		c := h.events(sid, "subagent.completed")
		return len(c) == 2 && payload(c[1])["status"] == "completed" && payload(c[1])["result_preview"] == "resumed with the task"
	})
}

// S346-04 (Claude Code 2.1.346, live): a monitor that a synchronous
// subagent starts is stopped at that subagent's final response. The
// Monitor result says so (data ends_with_final_response, Claude Code's
// endsWithFinalResponse) and the run ends with its result at once.
func TestMonitorOfASynchronousChildEndsWithItsFinalResponse(t *testing.T) {
	h := start(t)
	mon, _ := json.Marshal(map[string]any{"command": "sleep 60", "description": "watch the log", "timeout_ms": 120000})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "watcher", "FGWATCH the log", false)),
			text("got it"),
		}},
		{Name: "child", Match: "^FGWATCH", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "m1", Name: "Monitor", Args: mon}),
			text("not waiting"),
		}},
	}})
	// A foreground subagent needs a headless session (-p): interactive
	// sessions run every subagent in the background.
	sid := h.headlessSession("p", "approver")
	turn := h.submit(sid, "spawn")
	approved := false
	h.eventually("the child's final response", func() bool {
		if kids := h.children(sid); !approved && len(kids) == 1 {
			if evs := h.events(kids[0], "permission.requested"); len(evs) > 0 {
				if id, _ := payload(evs[0])["approval_id"].(string); id != "" {
					if _, err := h.c.Approve(h.ctx, id, ""); err == nil {
						approved = true
					}
				}
			}
		}
		return len(h.events(sid, "subagent.completed")) == 1
	})
	h.waitTurn(sid, turn, "COMPLETED")
	child := h.children(sid)[0]
	got := requestWithResults(h.req("child", 1))
	want := "You will be notified on each event only while you are still working: it is stopped when you give your final response, so do not end your turn to wait for it. If you need its result, wait for it first with a foreground Bash command, such as `until <check>; do sleep 2; done`, and then reply."
	if !strings.Contains(got, "Monitor started (task ") || !strings.Contains(got, want) {
		t.Fatalf("the Monitor result of a synchronous child:\n%s", got)
	}
	h.eventually("the monitor is stopped", func() bool {
		evs := h.events(child, "monitor.ended")
		return len(evs) == 1 && payload(evs[0])["reason"] == "stopped"
	})
	if done := payload(h.events(sid, "subagent.completed")[0]); done["status"] != "completed" || done["result_preview"] != "not waiting" {
		t.Fatalf("completed %v", done)
	}
	found := false
	for _, it := range h.items(child) {
		if raw, _ := json.Marshal(it); strings.Contains(string(raw), `"ends_with_final_response":true`) {
			found = true
		}
	}
	if !found {
		t.Fatal("the Monitor result data lacks ends_with_final_response")
	}
}

// requestWithResults is requestText with the tool results' contents.
func requestWithResults(r providers.Request) string {
	var b strings.Builder
	b.WriteString(requestText(r))
	for _, m := range r.Messages {
		for _, blk := range m.Blocks {
			if tr, ok := blk.(providers.ToolResultBlock); ok {
				b.WriteString("\n" + tr.Content)
			}
		}
	}
	return b.String()
}
