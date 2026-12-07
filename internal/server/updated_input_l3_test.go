package server_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// CONF-148: permission.approve {updated_input} (feature
// approval_updated_input) runs the call with the approver's input, as
// Claude Code's updatedInput; a value that is not an object is refused.
func TestApproveUpdatedInput(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"execute_shell"}, Effect: "ask"}}
	})
	ctx := context.Background()
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "run", Match: "^run it",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_u", "Bash", map[string]any{"command": "echo ORIGINAL"})}},
			{Text: []string{"ran"}},
		},
	}}})
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "run it", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var pending []client.Approval
	waitUntil(t, 10*time.Second, "the approval request", func() bool {
		pending, _ = apr.PermissionList(ctx, client.ApprovalListOptions{SessionID: e.sid, State: "PENDING"})
		return len(pending) == 1
	})
	if err := apr.Do(ctx, "permission.approve", map[string]any{"approval_id": pending[0].ID, "updated_input": []int{1}}, nil); err == nil {
		t.Fatal("an updated_input that is not an object was accepted")
	}
	if err := apr.Do(ctx, "permission.approve", map[string]any{"approval_id": pending[0].ID, "updated_input": map[string]any{"command": "echo UPDATED"}}, nil); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	reqs := e.d.Fake().Requests()
	last := reqs[len(reqs)-1]
	var results []string
	for _, m := range last.Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok {
				results = append(results, r.Content)
			}
		}
	}
	all := strings.Join(results, "\n")
	if !strings.Contains(all, "UPDATED") || strings.Contains(all, "ORIGINAL") {
		t.Fatalf("the call did not run with the updated input:\n%s", all)
	}
}
