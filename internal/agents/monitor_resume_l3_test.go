package agents_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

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
	mon, _ := json.Marshal(map[string]any{"command": "sleep 2; echo MON-LINE; sleep 1", "description": "watch the log", "timeout_ms": 60000, "persistent": false})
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

	// The child's Monitor call asks first; the parent's approver allows it.
	var apID string
	h.eventually("the child's approval", func() bool {
		kids := h.children(sid)
		if len(kids) != 1 {
			return false
		}
		evs := h.events(kids[0], "permission.requested")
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
	if n := len(h.events(sid, "subagent.completed")); n != 0 {
		t.Fatalf("the run finished while its monitor runs (%d completions)", n)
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
