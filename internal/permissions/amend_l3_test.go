package permissions_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// PERM-05: permission.approve {updated_input} runs the call with the
// amended input after a schema check and a policy re-check; a denied
// amendment leaves the approval pending; the approval keeps the original
// input and records the amended one, and the model is told what ran.
func TestL3ApproveAmendedInput(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	ws := filepath.Join(d.Dir, "ws")
	d.Fake().SetSteps(shellStep("c1", "echo original > out.txt"), text("done"))
	c := d.Client(t)
	sid := newSession(t, d, c, ws, "approver")

	caps, err := c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !caps.Has("permission_amend") {
		t.Fatalf("permission_amend not advertised: %v", caps.Features)
	}

	// A deny rule the amendment must respect.
	if _, err := c.PermissionRuleAdd(ctx, sid, client.ScopeSession, client.RuleSpec{ToolPattern: "execute_shell", ResourcePattern: "rm *"}, "deny"); err != nil {
		t.Fatal(err)
	}
	tr := submit(t, c, sid, "run")
	a := pendingApproval(t, c, sid)

	for _, bad := range []struct {
		input string
		want  string
	}{
		{`"just a string"`, "JSON object"},
		{`{"description":"no command"}`, `"command" is required`},
		{`{"command":42}`, `"command" must be string`},
		{`{"command":"echo x","bogus":1}`, `"bogus" is not allowed`},
		{`{"command":"rm -rf out"}`, "denied by policy"},
	} {
		_, err := c.PermissionApprove(ctx, a.ID, client.ApproveOptions{UpdatedInput: json.RawMessage(bad.input)})
		if rpcCode(err) != -32602 || !strings.Contains(err.Error(), bad.want) {
			t.Fatalf("amend %s: %v (want %q)", bad.input, err, bad.want)
		}
	}
	if _, err := c.PermissionApprove(ctx, a.ID, client.ApproveOptions{Scope: client.ScopeSession,
		UpdatedInput: json.RawMessage(`{"command":"echo amended > out.txt"}`)}); rpcCode(err) != -32602 {
		t.Fatalf("amend with scope: %v", err)
	}
	if _, err := c.PermissionDeny(ctx, "nope", ""); err == nil {
		t.Fatal("deny of an unknown approval succeeded")
	}
	if got, _ := c.PermissionGet(ctx, a.ID); got == nil || got.State != "PENDING" {
		t.Fatalf("refused amendments decided the approval: %+v", got)
	}

	got, err := c.PermissionApprove(ctx, a.ID, client.ApproveOptions{UpdatedInput: json.RawMessage(`{"command": "echo amended > out.txt"}`)})
	if err != nil || got.State != "APPROVED" {
		t.Fatalf("approve amended: %v %+v", err, got)
	}
	var applied map[string]any
	_ = json.Unmarshal(got.Applied, &applied)
	am, _ := applied["amended_input"].(map[string]any)
	if am["command"] != "echo amended > out.txt" || applied["amended_resource"] != "echo amended > out.txt" {
		t.Fatalf("applied = %s", got.Applied)
	}
	if !strings.Contains(string(got.Input), "echo original") {
		t.Fatalf("original input lost: %s", got.Input)
	}
	waitTurn(t, d, sid, tr, "COMPLETED")
	b, err := os.ReadFile(filepath.Join(ws, "out.txt"))
	if err != nil || strings.TrimSpace(string(b)) != "amended" {
		t.Fatalf("out.txt = %q %v", b, err)
	}
	res := toolResult(t, d.Fake(), "c1")
	if res.IsError || !strings.Contains(res.Content, "The user edited this tool call before approving it") ||
		!strings.Contains(res.Content, "echo amended") {
		t.Fatalf("model result = %+v", res)
	}
	approved := replay(t, c, sid, "permission.approved")
	if len(approved) != 1 || !strings.Contains(approved[0].Payload["resource"].(string), "echo original") {
		t.Fatalf("permission.approved = %+v", approved)
	}
	ap, _ := approved[0].Payload["applied"].(map[string]any)
	if ap == nil || ap["amended_input"] == nil {
		t.Fatalf("permission.approved applied = %+v", approved[0].Payload)
	}
	started := replay(t, c, sid, "tool.execution.started")
	if len(started) != 1 || started[0].Payload["amended_input"] == nil || started[0].Payload["resource"] != "echo amended > out.txt" {
		t.Fatalf("tool.execution.started = %+v", started)
	}

	// An unchanged input is a plain approval.
	d.Fake().SetSteps(shellStep("c2", "echo same"), text("done"))
	tr2 := submit(t, c, sid, "again")
	a2 := pendingApproval(t, c, sid)
	got2, err := c.PermissionApprove(ctx, a2.ID, client.ApproveOptions{UpdatedInput: json.RawMessage(`{"command":"echo same"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got2.Applied), "amended_input") {
		t.Fatalf("unchanged input recorded as amended: %s", got2.Applied)
	}
	waitTurn(t, d, sid, tr2, "COMPLETED")
}
