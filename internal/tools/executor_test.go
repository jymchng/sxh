package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/observability"
)

type stubTool struct {
	deny bool
	fail bool
	hang bool

	calls atomic.Int32
}

func (s *stubTool) Definition() Definition {
	return Definition{Name: "stub", Description: "test tool", InputSchema: json.RawMessage(`{"type":"object"}`)}
}

func (s *stubTool) Execute(ctx context.Context, _ json.RawMessage) (Result, error) {
	s.calls.Add(1)
	switch {
	case s.hang:
		<-ctx.Done()
		return Result{}, ctx.Err()
	case s.fail:
		return Result{}, errors.New("kaboom")
	default:
		return Result{Output: "stub ok", Data: map[string]any{"n": 1}}, nil
	}
}

type stubGate struct {
	approve bool
	err     error
	reason  string
	calls   atomic.Int32
}

func (g *stubGate) Check(_ context.Context, _ CheckRequest) (bool, string, error) {
	g.calls.Add(1)
	if g.err != nil {
		return false, "", g.err
	}
	if g.reason != "" {
		return g.approve, g.reason, nil
	}
	return g.approve, "stub decision", nil
}

// A read-only command the policy let run without a rule says so in its
// result (allowed_by: Claude Code's reason_type subcommandResults); a
// rule's allow does not.
func TestExecutorAllowedByReadOnly(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(&stubTool{})
	exec := NewExecutor(reg, &stubGate{approve: true, reason: ReadOnlyAllowReason}, time.Second, observability.NewNopLogger(), nil)
	res, err := exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
	if err != nil || res.Data[DataAllowedBy] != "read_only" {
		t.Fatalf("read-only: %v %+v", err, res.Data)
	}
	exec.SetGate(&stubGate{approve: true})
	res, _ = exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
	if _, ok := res.Data[DataAllowedBy]; ok {
		t.Fatalf("no reason to name: %+v", res.Data)
	}
	// An allow rule's allow says "rule" (feature tool_allowed_by_rule:
	// Claude Code's reason_type rule); a hook's allow is no rule.
	exec.SetGate(&stubGate{approve: true, reason: "matched cli settings rule Read"})
	res, _ = exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
	if res.Data[DataAllowedBy] != "rule" {
		t.Fatalf("rule: %+v", res.Data)
	}
	for _, reason := range []string{"allowed by PreToolUse hook", `matched config rule "Read"`, "default policy"} {
		exec.SetGate(&stubGate{approve: true, reason: reason})
		res, _ = exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
		if _, ok := res.Data[DataAllowedBy]; ok {
			t.Fatalf("%s: %+v", reason, res.Data)
		}
	}
}

func TestExecutorHappyPathAndAudit(t *testing.T) {
	reg := NewRegistry()
	tool := &stubTool{}
	if err := reg.Register(tool); err != nil {
		t.Fatal(err)
	}
	var audits []string
	exec := NewExecutor(reg, nil, 2*time.Second, observability.NewNopLogger(), nil)
	exec.Audit = func(eventType, sessionID, turnID, toolName string, meta map[string]any) {
		audits = append(audits, eventType)
	}
	exec.SetGate(&stubGate{approve: true})
	res, err := exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
	if err != nil || res.IsError || res.Output != "stub ok" {
		t.Fatalf("execute: %v %+v", err, res)
	}
	if res.Duration <= 0 || res.Data["tool"] != "stub" {
		t.Fatalf("metadata: %+v", res.Data)
	}
	if len(audits) != 2 || audits[0] != "tool.execution.started" || audits[1] != "tool.execution.completed" {
		t.Fatalf("audits: %v", audits)
	}
}

func TestExecutorDenialAndGateError(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(&stubTool{})
	gate := &stubGate{approve: false}
	exec := NewExecutor(reg, gate, time.Second, observability.NewNopLogger(), nil)
	res, err := exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{"path":"/x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !contains(res.Output, "denied by permission policy") {
		t.Fatalf("denial: %+v", res)
	}
	if gate.calls.Load() != 1 {
		t.Fatal("gate must be consulted")
	}
	// The result says that the call was refused before it ran
	// (docs/protocol/turns.md, `refused`).
	if res.Data[DataRefused] != RefusedByPermission || !res.NotRun {
		t.Fatalf("denial data: %+v", res)
	}
	// Gate infrastructure failure.
	exec.SetGate(&stubGate{err: errors.New("gate down")})
	res, err = exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
	if err != nil || !res.IsError || !contains(res.Output, "permission check failed") {
		t.Fatalf("gate failure: %v %+v", err, res)
	}
	if _, ok := res.Data[DataRefused]; ok {
		t.Fatalf("a failed check is not a refusal: %+v", res)
	}
	// The auto mode classifier's refusal says so in auto_mode alone.
	exec.SetGate(&stubGate{reason: AutoDenialPrefix + "it deletes files"})
	res, _ = exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
	if _, ok := res.Data[DataRefused]; ok || res.Data[DataAutoMode] == nil || !res.IsError {
		t.Fatalf("classifier refusal: %+v", res)
	}
}

func TestExecutorUnknownToolAndFailure(t *testing.T) {
	reg := NewRegistry()
	exec := NewExecutor(reg, nil, time.Second, observability.NewNopLogger(), nil)
	res, err := exec.Execute(context.Background(), "", "", "", "ghost", json.RawMessage(`{}`))
	if err != nil || !res.IsError || !contains(res.Output, "Error: No such tool available: ") {
		t.Fatalf("unknown tool: %v %+v", err, res)
	}
	_ = reg.Register(&stubTool{fail: true})
	res, err = exec.Execute(context.Background(), "", "", "", "stub", json.RawMessage(`{}`))
	if err != nil || !res.IsError || !contains(res.Output, "kaboom") {
		t.Fatalf("tool failure: %v %+v", err, res)
	}
}

func TestExecutorTimeout(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(&stubTool{hang: true})
	exec := NewExecutor(reg, nil, 60*time.Millisecond, observability.NewNopLogger(), nil)
	res, err := exec.Execute(context.Background(), "", "", "", "stub", json.RawMessage(`{}`))
	if err != nil || !res.IsError || !contains(res.Output, "timed out") {
		t.Fatalf("timeout: %v %+v", err, res)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// previewTool is a stub that previews its call.
type previewTool struct{ stubTool }

func (p *previewTool) Preview(_ context.Context, input json.RawMessage) map[string]any {
	return map[string]any{"edit": map[string]any{"path": "f"}}
}

// A Previewer's value is published as tool.preview before the permission
// check and stays with a denied call's result.
func TestExecutorPreviewEventAndDeniedData(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(&previewTool{})
	gate := &stubGate{approve: false}
	exec := NewExecutor(reg, gate, time.Second, observability.NewNopLogger(), nil)
	var events []map[string]any
	var gateCallsAtEmit int32
	exec.Emit = func(sessionID, eventType string, payload map[string]any) {
		if eventType == PreviewEvent {
			gateCallsAtEmit = gate.calls.Load()
			events = append(events, payload)
		}
	}
	res, err := exec.ExecuteCall(context.Background(), Call{SessionID: "ses", TurnID: "trn", CallID: "c1", Name: "stub", Input: json.RawMessage(`{}`)})
	if err != nil || !res.IsError {
		t.Fatalf("denied call: %v %+v", err, res)
	}
	if len(events) != 1 || events[0]["call_id"] != "c1" || events[0]["turn_id"] != "trn" || events[0]["tool"] != "stub" || events[0]["preview"] == nil {
		t.Fatalf("tool.preview = %v", events)
	}
	if gateCallsAtEmit != 0 {
		t.Fatal("tool.preview must precede the permission check")
	}
	if res.Data["edit"] == nil {
		t.Fatalf("denied result lost the preview: %+v", res.Data)
	}
	// An approved call publishes the preview too; its data is the tool's.
	gate.approve = true
	res, err = exec.ExecuteCall(context.Background(), Call{SessionID: "ses", TurnID: "trn", CallID: "c2", Name: "stub", Input: json.RawMessage(`{}`)})
	if err != nil || res.IsError || len(events) != 2 || res.Data["edit"] != nil {
		t.Fatalf("approved call: %v %+v (%d events)", err, res, len(events))
	}
}

type slowGate struct{ wait time.Duration }

func (g slowGate) Check(context.Context, CheckRequest) (bool, string, error) {
	time.Sleep(g.wait)
	return true, "stub decision", nil
}

// Result.Ran is the tool's own time: the wait for the permission check
// (a person's answer to a prompt) is in Duration only.
func TestExecutorRanLeavesOutThePermissionWait(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(&stubTool{}); err != nil {
		t.Fatal(err)
	}
	exec := NewExecutor(reg, nil, time.Minute, observability.NewNopLogger(), nil)
	const wait = 150 * time.Millisecond
	exec.SetGate(slowGate{wait})
	res, err := exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
	if err != nil || res.IsError {
		t.Fatalf("execute: %v %+v", err, res)
	}
	if res.Ran <= 0 || res.Duration-res.Ran < wait {
		t.Fatalf("Duration %s, Ran %s: the %s of the check should be in Duration only", res.Duration, res.Ran, wait)
	}
}

// HEAD-44: what a result says of its call for print mode's
// tool_result_meta: a command whose parts each have a rule
// (allowed_by rule_parts: Claude Code's subcommandResults), a call a
// PreToolUse hook allowed, where a rule allows it too (hook), an input
// a hook changed (input_changed), and the validator's issue list of an
// input the schema refuses (input_issues).
func TestExecutorResultDecisionData(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(&stubTool{})
	ctx := context.Background()
	exec := NewExecutor(reg, &stubGate{approve: true, reason: "matched cli settings rule Bash(echo *)" + RulesOfPartsSuffix}, time.Second, observability.NewNopLogger(), nil)
	res, _ := exec.Execute(ctx, "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
	if res.Data[DataAllowedBy] != "rule_parts" {
		t.Fatalf("parts: %+v", res.Data)
	}
	hook := WithHookDecision(ctx, &HookDecision{Decision: "allow", Hook: "PreToolUse:stub"})
	for _, reason := range []string{"matched cli settings rule stub", "allowed by PreToolUse hook"} {
		exec.SetGate(&stubGate{approve: true, reason: reason})
		res, _ = exec.Execute(hook, "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
		if res.Data[DataAllowedBy] != "hook" {
			t.Fatalf("hook allow, %s: %+v", reason, res.Data)
		}
	}
	// A person's answer, and a hook that only asked, are no hook allow.
	exec.SetGate(&stubGate{approve: true, reason: "decided by user: ok"})
	if res, _ = exec.Execute(hook, "ses", "trn", "agent", "stub", json.RawMessage(`{}`)); res.Data[DataAllowedBy] == "hook" {
		t.Fatalf("answered by a person: %+v", res.Data)
	}
	ask := WithHookDecision(ctx, &HookDecision{Decision: "ask", Hook: "PreToolUse:stub"})
	if res, _ = exec.Execute(ask, "ses", "trn", "agent", "stub", json.RawMessage(`{}`)); res.Data[DataAllowedBy] == "hook" {
		t.Fatalf("hook ask: %+v", res.Data)
	}
	if _, ok := res.Data[DataInputChanged]; ok {
		t.Fatalf("input not changed: %+v", res.Data)
	}
	if res, _ = exec.Execute(WithHookChanged(ctx), "ses", "trn", "agent", "stub", json.RawMessage(`{}`)); res.Data[DataInputChanged] != true {
		t.Fatalf("input changed: %+v", res.Data)
	}
}

type strictTool struct{ stubTool }

func (s *strictTool) Definition() Definition {
	return Definition{Name: "strict", InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)}
}

func TestExecutorInputIssues(t *testing.T) {
	reg := NewRegistry()
	_ = reg.Register(&strictTool{})
	exec := NewExecutor(reg, &stubGate{approve: true}, time.Second, observability.NewNopLogger(), nil)
	res, _ := exec.Execute(context.Background(), "ses", "trn", "agent", "strict", json.RawMessage(`{"bogus":1}`))
	issues, _ := res.Data[DataInputIssues].(string)
	if !res.IsError || !strings.Contains(res.Output, "The required parameter `path` is missing") {
		t.Fatalf("output: %+v", res)
	}
	for _, want := range []string{"InputValidationError: [", `"expected": "string"`, `"code": "unrecognized_keys"`, `Unrecognized key: \"bogus\"`} {
		if !strings.Contains(issues, want) {
			t.Fatalf("issues lack %q:\n%s", want, issues)
		}
	}
	res, _ = exec.Execute(context.Background(), "ses", "trn", "agent", "strict", json.RawMessage(`{"path":"a"}`))
	if _, ok := res.Data[DataInputIssues]; ok || res.IsError {
		t.Fatalf("fitting input: %+v", res)
	}
}
