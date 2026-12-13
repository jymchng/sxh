package agents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// D346-12 (Claude Code 2.1.346: "an edit that waits for your approval
// being rejected when another agent finishes"): a background subagent
// that finishes while the parent's Write waits for approval leaves the
// approval pending; approving it then runs the Write.
func TestPendingApprovalSurvivesAnotherAgentFinishing(t *testing.T) {
	h := start(t)
	write, _ := json.Marshal(map[string]any{"file_path": filepath.Join(h.ws, "approved.txt"), "content": "ok"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "side job", "SIDECHILD go", true)),
			calls(fake.ToolCall{ID: "w1", Name: "Write", Args: write}),
			text("done"),
		}},
		{Name: "child", Match: "^SIDECHILD", Steps: []fake.ScriptStep{{Text: []string{"child report"}, Hold: "side-child"}}},
		{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "launch")

	var pending client.Approval
	h.eventually("the Write's approval", func() bool {
		list, err := h.c.PermissionList(h.ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"})
		if err != nil || len(list) == 0 {
			return false
		}
		pending = list[0]
		return true
	})
	if pending.Tool != "Write" {
		t.Fatalf("pending approval = %+v", pending)
	}
	// The other agent finishes while the approval waits.
	h.d.Fake().Release("side-child")
	children := h.children(sid)
	if len(children) != 1 {
		t.Fatalf("children = %v", children)
	}
	h.waitTurn(children[0], h.lastTurn(children[0]), "COMPLETED")
	time.Sleep(300 * time.Millisecond)
	got, err := h.c.PermissionGet(h.ctx, pending.ID)
	if err != nil || got.State != "PENDING" {
		t.Fatalf("approval after the other agent finished = %+v, %v", got, err)
	}
	if _, err := h.c.PermissionApprove(h.ctx, pending.ID, client.ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, tid, "COMPLETED")
	if b, err := os.ReadFile(filepath.Join(h.ws, "approved.txt")); err != nil || string(b) != "ok" {
		t.Fatalf("the approved Write did not run: %v", err)
	}
}
