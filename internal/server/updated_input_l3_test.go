package server_test

import (
	"context"
	"slices"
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
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "ask"}}
	})
	ctx := context.Background()
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "run", Match: "^run it",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_u", "Bash", map[string]any{"command": "env echo ORIGINAL"})}},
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

// PERM-05: the amended input is evaluated again; an input a deny rule
// covers is refused although the approval was given, and the original
// command does not run either.
func TestApproveUpdatedInputDenied(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{
			{Tools: []string{"Bash"}, Resources: []string{"echo FORBIDDEN*"}, Effect: "deny"},
			{Tools: []string{"Bash"}, Effect: "ask"},
		}
	})
	ctx := context.Background()
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "run", Match: "^run it",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_u", "Bash", map[string]any{"command": "env echo ORIGINAL"})}},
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
	if err := apr.Do(ctx, "permission.approve", map[string]any{"approval_id": pending[0].ID, "updated_input": map[string]any{"command": "echo FORBIDDEN now"}}, nil); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	reqs := e.d.Fake().Requests()
	last := reqs[len(reqs)-1]
	var results []string
	for _, m := range last.Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok {
				if !r.IsError {
					t.Errorf("the amended call ran: %q", r.Content)
				}
				results = append(results, r.Content)
			}
		}
	}
	all := strings.Join(results, "\n")
	if len(results) != 1 || strings.Contains(all, "FORBIDDEN now\n") || strings.Contains(all, "ORIGINAL") || !strings.Contains(all, "denied") {
		t.Fatalf("the denied amended input was not refused:\n%s", all)
	}
	caps, err := e.c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, "permission_amend") {
		t.Errorf("permission_amend is not advertised: %v", err)
	}
}
