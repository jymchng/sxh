package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// tui3Features are the BE-A, BE-D1, BE-D2 and BE-E2 capability strings.
var tui3Features = []string{
	"session_configure", "permission_modes", "permission_grants", "permission_rules", "permission_blocked",
	"questions", "plan_mode", "plan_files", "workspace_trust", "todos", "mcp",
}

// withCaps opens the given feature gates on the fixture.
func withCaps(f *fixture, features ...string) {
	c := daemonlink.CapabilitiesFrom("0.1.0", nil, features)
	f.link.Caps = c
	f.m.o.Caps = c
}

// rpc returns the params of the n-th Call to method.
func rpcParams(t *testing.T, f *fixture, method string, n int) map[string]any {
	t.Helper()
	calls := f.link.CallsTo(method)
	if len(calls) <= n {
		t.Fatalf("%s called %d times, want > %d (calls: %v)", method, len(calls), n, f.link.Calls())
	}
	b, _ := json.Marshal(calls[n].Args[0])
	var p map[string]any
	_ = json.Unmarshal(b, &p)
	return p
}

func (f *fixture) configChanged(mode string) {
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": mode}, "by": "cli"}))
}

func configured(f *fixture) []string {
	var out []string
	for _, c := range f.link.CallsTo("session.configure") {
		out = append(out, fmt.Sprint(c.Args[1].(map[string]any)["permission_mode"]))
	}
	return out
}

// KEY-02, PERM-08: shift+tab asks the daemon; the footer changes only on
// session.config_changed; fast presses cycle from the pending target.
func TestModeCycleWaitsForDaemon(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.key("shift+tab")
	if got := configured(f); strings.Join(got, ",") != "acceptEdits" {
		t.Fatalf("configure = %v", got)
	}
	if strings.Contains(f.screen(), "accept edits on") {
		t.Fatal("footer changed before session.config_changed")
	}
	f.key("shift+tab")
	f.configChanged("acceptEdits")
	if !strings.Contains(f.screen(), "⏵⏵ accept edits on (shift+tab to cycle)") {
		t.Fatalf("footer:\n%s", f.screen())
	}
	f.configChanged("plan")
	if !strings.Contains(f.screen(), "⏸ plan mode on (shift+tab to cycle)") {
		t.Fatalf("plan footer:\n%s", f.screen())
	}
	// Without a launch flag bypass is not in the cycle and this daemon
	// has no auto mode: default follows plan (Claude Code with auto mode
	// disabled: manual → accept edits → plan → manual).
	f.key("shift+tab")
	if got := configured(f); strings.Join(got, ",") != "acceptEdits,plan,default" {
		t.Fatalf("configure = %v (default follows plan)", got)
	}
	f.configChanged("default")
	// Claude Code 2.1.337 shows the default mode too (COMP-38).
	if s := f.screen(); !strings.Contains(s, "⏸ manual mode on · ? for shortcuts") {
		t.Fatalf("default footer:\n%s", s)
	}
}

// PERM-08: bypass is in the cycle after a launch flag (as in Claude
// Code); a refusal (-32004) is shown, not applied, and the cycle moves on
// to default so Shift+Tab never sticks on plan.
func TestModeCycleBypassAndRefusal(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.m.o.BypassInCycle = true
	f.configChanged("plan")
	// Only the bypass request is refused: run the key's command with the
	// error set, then feed its result back with the error cleared.
	f.link.SetError(&daemonlink.RPCError{Method: "session.configure", Code: daemonlink.CodeDenied, Message: "denied"})
	_, cmd := f.m.Update(keyMsg("shift+tab"))
	var results []tea.Msg
	var collect func(tea.Cmd)
	collect = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				collect(c)
			}
		case nil:
		default:
			results = append(results, msg)
		}
	}
	collect(cmd)
	f.link.SetError(nil)
	for _, msg := range results {
		f.send(msg)
	}
	if got := configured(f); strings.Join(got, ",") != "bypassPermissions,default" {
		t.Fatalf("configure = %v, want bypassPermissions then default after a refusal", got)
	}
	if s := f.screen(); !strings.Contains(s, "sxh-daemon does not allow bypass permissions for this client") {
		t.Fatalf("refusal:\n%s", s)
	}
	f.configChanged(ModeBypass)
	// Bypass carries the cycle hint, as every mode but the default one
	// (COMP-38).
	if s := f.screen(); !strings.Contains(s, "⏵⏵ bypass permissions on (shift+tab to cycle)") {
		t.Fatalf("bypass footer:\n%s", s)
	}
}

// PERM-01 (gate closed): without permission_modes the key explains why.
func TestModeCycleGateClosed(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.key("shift+tab")
	if s := f.screen(); !strings.Contains(s, "permission modes needs daemon support (permission_modes)") {
		t.Fatalf("screen:\n%s", s)
	}
	if len(f.link.CallsTo("session.configure")) != 0 {
		t.Fatal("configure sent without the gate")
	}
}

// CMD-10, PLAN-01: /plan <text> enters plan mode, then sends the text.
func TestPlanCommand(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.typeText("/plan add mod() to calc.py")
	f.key("enter")
	if got := configured(f); strings.Join(got, ",") != "plan" {
		t.Fatalf("configure = %v", got)
	}
	if len(f.link.CallsTo("turn.submit")) != 0 {
		t.Fatal("submitted before plan mode was on")
	}
	f.configChanged("plan")
	subs := f.link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[1] != "add mod() to calc.py" {
		t.Fatalf("submit = %+v", subs)
	}
	// Claude Code 2.1.341 (live): no "Planning: <file>" row, the footer
	// says plan mode is on.
	if s := f.screen(); strings.Contains(s, "Planning") || !strings.Contains(s, "plan mode on") {
		t.Fatalf("plan mode display:\n%s", s)
	}
}

func planRequested(f *fixture, id string) {
	payload := map[string]any{"plan": "# Plan: Add mod()\n\nAdd `mod(a, b)` under div(), then extend the tests.\n", "plan_path": "/home/dev/.local/share/sxh/plans/ses-1.md"}
	call := f.ev("message.created", map[string]any{"item_id": "it-p", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-p", "turn-1", state.ItemToolCall, 10, map[string]any{"call_id": "cp", "name": "ExitPlanMode", "arguments": payload})
	content := map[string]any{"interaction_id": id, "call_id": "cp", "kind": "plan", "state": "PENDING", "plan": payload["plan"], "plan_path": payload["plan_path"]}
	pi := f.ev("message.created", map[string]any{"item_id": "it-pi", "turn_id": "turn-1", "type": state.ItemPlan})
	pi.Item = item("it-pi", "turn-1", state.ItemPlan, 11, content)
	req := f.ev("interaction.requested", map[string]any{"interaction_id": id, "session_id": "ses-1", "turn_id": "turn-1",
		"call_id": "cp", "kind": "plan", "item_id": "it-pi", "state": "PENDING", "payload": payload, "required_role": "approver"})
	f.emit(call, pi, req)
}

// PLAN-04, PLAN-03: the plan pane opens, answers with interaction.answer,
// closes on the answer event and leaves the plan in the transcript.
func TestPlanInteractionFlow(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.configChanged("plan")
	f.link.CallFn = func(method string, params, result any) error { return nil }
	planRequested(f, "int-1")
	s := f.screen()
	if !strings.Contains(s, "Ready to code?") || !strings.Contains(s, "❯ 1. Yes, auto-accept edits") {
		t.Fatalf("plan pane:\n%s", s)
	}
	f.key("1")
	p := rpcParams(t, f, "interaction.answer", 0)
	ans, _ := p["answer"].(map[string]any)
	if p["interaction_id"] != "int-1" || ans["approved"] != true || ans["next_mode"] != "acceptEdits" || p["idempotency_key"] == "" {
		t.Fatalf("answer = %v", p)
	}
	if !strings.Contains(f.screen(), "Sending answer…") {
		t.Fatalf("no sending state:\n%s", f.screen())
	}
	content := map[string]any{"interaction_id": "int-1", "call_id": "cp", "kind": "plan", "state": "ANSWERED",
		"plan":   "# Plan: Add mod()\n\nAdd `mod(a, b)` under div(), then extend the tests.\n",
		"answer": map[string]any{"approved": true, "next_mode": "acceptEdits"}, "answered_by": f.link.ClientID()}
	upd := f.ev("message.updated", map[string]any{"item_id": "it-pi", "turn_id": "turn-1", "type": state.ItemPlan})
	upd.Item = item("it-pi", "turn-1", state.ItemPlan, 11, content)
	f.emit(upd, f.ev("interaction.answered", map[string]any{"interaction_id": "int-1", "kind": "plan", "state": "ANSWERED",
		"answer": content["answer"], "answered_by": f.link.ClientID()}))
	f.configChanged("acceptEdits")
	s = f.screen()
	if strings.Contains(s, "Ready to code?") || !strings.Contains(s, "● Approved sxh's plan\n  ⎿ \u00a0Plan saved to: ") || !strings.Contains(s, "\n     Plan: Add mod()\n") {
		t.Fatalf("after approval:\n%s", s)
	}
}

// PLAN-03: ctrl+g fetches the plan for $EDITOR; an edited plan is saved
// with plan.update and shown in the pane.
func TestPlanEditSavesThroughDaemon(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error {
		if method == "plan.get" {
			return json.Unmarshal([]byte(`{"path":"/p/ses-1.md","content":"old plan","exists":true}`), result)
		}
		return nil
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "true")
	planRequested(f, "int-1")
	f.key("ctrl+g")
	if len(f.link.CallsTo("plan.get")) == 0 {
		t.Fatal("ctrl+g did not fetch the plan")
	}
	f.send(planEditedMsg{iid: "int-1", orig: "old plan", got: "# New plan\n\nDo less."})
	p := rpcParams(t, f, "plan.update", 0)
	if p["session_id"] != "ses-1" || p["content"] != "# New plan\n\nDo less." {
		t.Fatalf("plan.update = %v", p)
	}
	if s := f.screen(); !strings.Contains(s, "New plan") || !strings.Contains(s, "Do less.") {
		t.Fatalf("pane not refreshed:\n%s", s)
	}
	f.send(planEditedMsg{iid: "int-1", orig: "x", got: "x"})
	if len(f.link.CallsTo("plan.update")) != 1 {
		t.Fatal("unchanged plan was saved")
	}
}

func questionRequested(f *fixture, id string, sid string) {
	payload := map[string]any{"questions": []map[string]any{{
		"question": "Should I name the file gamma.txt or delta.txt?", "header": "Filename",
		"options": []map[string]any{{"label": "gamma.txt", "description": "Use gamma.txt as the filename."},
			{"label": "delta.txt", "description": "Use delta.txt as the filename."}},
	}}}
	f.emit(f.ev("interaction.requested", map[string]any{"interaction_id": id, "session_id": sid, "turn_id": "turn-1",
		"call_id": "cq", "kind": "question", "state": "PENDING", "payload": payload, "required_role": "controller"}))
}

// PLAN-06: a question pane answers through the daemon and closes on the
// answer event; a conflict closes it with "already answered".
func TestQuestionInteractionFlow(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error { return nil }
	questionRequested(f, "int-q", "ses-1")
	if s := f.screen(); !strings.Contains(s, "Ask · Filename") || !strings.Contains(s, "3. Type something else") {
		t.Fatalf("question pane:\n%s", s)
	}
	f.key("2")
	p := rpcParams(t, f, "interaction.answer", 0)
	b, _ := json.Marshal(p["answer"])
	if string(b) != `{"answers":{"Should I name the file gamma.txt or delta.txt?":"delta.txt"}}` {
		t.Fatalf("answer = %s", b)
	}
	f.emit(f.ev("interaction.answered", map[string]any{"interaction_id": "int-q", "kind": "question", "state": "ANSWERED", "answered_by": "laptop"}))
	if s := f.screen(); strings.Contains(s, "Ask · Filename") || !strings.Contains(s, "Question answered by laptop") {
		t.Fatalf("after answer:\n%s", s)
	}

	f.link.CallFn = func(method string, params, result any) error {
		return &daemonlink.RPCError{Method: method, Code: daemonlink.CodeConflict, Message: "already resolved"}
	}
	questionRequested(f, "int-q2", "ses-1")
	f.key("1")
	if s := f.screen(); strings.Contains(s, "Ask · Filename") || !strings.Contains(s, "Question was already answered") {
		t.Fatalf("conflict:\n%s", s)
	}
}

// PLAN-06: a request made before attach is seeded from interaction.list;
// a restart cancellation closes the pane with its reason.
func TestInteractionSeedAndRestartCancel(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.link.CallFn = func(method string, params, result any) error {
		if method != "interaction.list" {
			return nil
		}
		return json.Unmarshal([]byte(`{"interactions":[{"id":"int-s","session_id":"ses-1","kind":"question","state":"PENDING",
			"required_role":"controller","payload":{"questions":[{"question":"Proceed?","header":"Go","options":[{"label":"yes"},{"label":"no"}]}]}}]}`), result)
	}
	withCaps(f, tui3Features...)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if s := f.screen(); !strings.Contains(s, "Proceed?") {
		t.Fatalf("seeded question not shown:\n%s", s)
	}
	f.emit(f.ev("interaction.cancelled", map[string]any{"interaction_id": "int-s", "kind": "question", "state": "CANCELLED",
		"reason": "daemon restart", "cancelled_by": "system"}))
	if s := f.screen(); strings.Contains(s, "Proceed?") || !strings.Contains(s, "Question cancelled · daemon restart") {
		t.Fatalf("after restart:\n%s", s)
	}
}

// PERM-09: shift+tab in an edit prompt approves with then_mode.
func TestPermissionThenModeDecision(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error { return nil }
	editRequested(f)
	if s := f.screen(); !strings.Contains(s, "2. Yes, and switch to accept edits") {
		t.Fatalf("pane:\n%s", s)
	}
	f.key("shift+tab")
	p := rpcParams(t, f, "permission.approve", 0)
	if p["approval_id"] != "ap-1" || p["then_mode"] != "acceptEdits" {
		t.Fatalf("approve = %v", p)
	}
	if len(f.link.CallsTo("session.configure")) != 0 {
		t.Fatal("then_mode must not configure the session itself")
	}
}

func editRequested(f *fixture) {
	runningTurn(f)
	call := f.ev("message.created", map[string]any{"item_id": "it-5", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-5", "turn-1", state.ItemToolCall, 5, map[string]any{"call_id": "c2", "name": "Edit", "arguments": map[string]any{
		"path": "calc.py", "old_string": "def div(a, b):\n    return a / b\n",
		"new_string": "def div(a, b):\n    return a / b\n\n\ndef mod(a, b):\n    if b == 0:\n        raise ZeroDivisionError(\"mod by zero\")\n    return a % b\n"}})
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Edit", "call_id": "c2",
		"state": "PENDING", "expires_at": fixedNow.Add(10 * time.Minute).UnixNano(), "title": "Edit file", "risk": "low",
		"then_modes":    []string{"acceptEdits"},
		"grant_options": []map[string]any{{"scope": "once", "label": "Yes"}, {"scope": "session", "label": "Yes, allow all edits during this session", "rule": map[string]any{"tool_pattern": "Edit"}}}})
	f.emit(call, perm)
}

// PERM-18: a child's approval (subagent.attention) opens an attributed
// pane in the root session and is decided after attaching to the child.
func TestChildApprovalFromAttention(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.ApprovalFn = func(id string) (state.Approval, error) {
		return state.Approval{ID: id, SessionID: "ses-child", TurnID: "t-c", Tool: "Bash", Resource: "go test ./...",
			State: state.ApprovalPending, ExpiresAt: fixedNow.Add(time.Hour)}, nil
	}
	f.link.CallFn = func(method string, params, result any) error { return nil }
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "ses-child", "subagent_type": "Explore"}))
	f.emit(f.ev("subagent.attention", map[string]any{"child_session_id": "ses-child", "event": "permission.requested",
		"kind": "approval", "state": "requested", "approval_id": "ap-c", "tool": "Bash", "summary": "go test ./..."}))
	s := f.screen()
	if !strings.Contains(s, "Bash command · from the Explore agent") || !strings.Contains(s, "go test ./...") {
		t.Fatalf("child pane:\n%s", s)
	}
	f.key("1")
	att := f.link.CallsTo("session.attach")
	if len(att) == 0 || att[len(att)-1].Args[0] != "ses-child" || att[len(att)-1].Args[1] != daemonlink.RoleApprover {
		t.Fatalf("attach = %+v", att)
	}
	if p := rpcParams(t, f, "permission.approve", 0); p["approval_id"] != "ap-c" {
		t.Fatalf("approve = %v", p)
	}
	if len(f.link.CallsTo("session.detach")) == 0 {
		t.Fatal("child attachment not dropped")
	}
	if s := f.screen(); strings.Contains(s, "from the Explore agent") {
		t.Fatalf("pane still open:\n%s", s)
	}
	// Footer pill while it waits; it goes away on resolved.
	if s := f.screen(); !strings.Contains(s, "1 request waiting") {
		t.Fatalf("no waiting pill:\n%s", s)
	}
	f.emit(f.ev("subagent.attention", map[string]any{"child_session_id": "ses-child", "kind": "approval", "state": "resolved", "approval_id": "ap-c"}))
	if s := f.screen(); strings.Contains(s, "request waiting") {
		t.Fatalf("pill after resolve:\n%s", s)
	}
}

// LAUNCH-08: a project MCP server asks once; the choice goes to
// mcp.approve.
func TestMCPApprovalFlow(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error { return nil }
	f.emit(f.ev("mcp.server_approval_required", map[string]any{"server": "github", "workspace": "/home/dev/src/calc",
		"transport": "stdio", "summary": "npx -y @modelcontextprotocol/server-github", "source": ".mcp.json"}))
	if s := f.screen(); !strings.Contains(s, "New MCP server found in this project: github") {
		t.Fatalf("mcp pane:\n%s", s)
	}
	f.key("2") // no numbers (Claude Code 2.1.341): a digit chooses nothing
	if n := len(f.link.CallsTo("mcp.approve")); n != 0 {
		t.Fatalf("a digit approved: %d calls", n)
	}
	f.key("up")
	f.key("enter")
	p := rpcParams(t, f, "mcp.approve", 0)
	if p["session_id"] != "ses-1" || p["name"] != "github" || p["approved"] != true || p["all"] != true {
		t.Fatalf("mcp.approve = %v", p)
	}
	if s := f.screen(); strings.Contains(s, "New MCP server") || !strings.Contains(s, "MCP servers of this project approved") {
		t.Fatalf("after:\n%s", s)
	}
}

// PLAN-08, KEY-04: session.todos seeds the list; ctrl+t hides and shows
// it; the footer names the key.
func TestTodosSeedToggle(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.link.CallFn = func(method string, params, result any) error {
		if method == "session.todos" {
			return json.Unmarshal([]byte(`{"todos":[{"id":"1","content":"Read README and message critic","status":"pending"},
				{"id":"2","content":"Write the summary","status":"pending"}],"item_id":"it-t","turn_id":"turn-0"}`), result)
		}
		return nil
	}
	withCaps(f, tui3Features...)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	s := f.screen()
	if !strings.Contains(s, "  0/2 tasks done\n  ◻ Read README and message critic") || !strings.Contains(s, "ctrl+t to hide tasks") {
		t.Fatalf("idle todos:\n%s", s)
	}
	f.key("ctrl+t")
	if s := f.screen(); strings.Contains(s, "tasks done") || !strings.Contains(s, "ctrl+t to show tasks") {
		t.Fatalf("hidden:\n%s", s)
	}
	f.key("ctrl+t")
	runningTurn(f)
	f.emit(f.ev("todo.updated", map[string]any{"turn_id": "turn-1", "item_id": "it-t2", "todos": []map[string]any{
		{"id": "1", "content": "Read README and message critic", "status": "completed"},
		{"id": "2", "content": "Write the summary", "active_form": "Writing the summary", "status": "in_progress"}}}))
	if s := f.screen(); !strings.Contains(s, "  ⎿ \u00a0✔ Read README and message critic\n     ◼ Write the summary") {
		t.Fatalf("under spinner:\n%s", s)
	}
}

// PLAN-08: once every task is completed the list is cleared, as in Claude
// Code, so finished tasks no longer show under the spinner of later turns
// (owner report: "completely done tasks kept showing up"). The Update
// Todos block in the transcript is not affected.
func TestTodosClearedWhenAllCompleted(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	runningTurn(f)
	// A daemon from before the rule still sends the finished list.
	f.emit(f.ev("todo.updated", map[string]any{"turn_id": "turn-1", "item_id": "it-t3", "todos": []map[string]any{
		{"id": "1", "content": "Have a subagent implement trig functions", "status": "completed"},
		{"id": "2", "content": "Review combined subagent changes", "status": "completed"}}}))
	if s := f.screen(); strings.Contains(s, "✔ Have a subagent") || strings.Contains(s, "tasks done") || strings.Contains(s, "to hide tasks") {
		t.Fatalf("a finished list must not show:\n%s", s)
	}
	if l := state.Todos(f.m.s); len(l.Todos) != 0 || !l.Known {
		t.Fatalf("list = %+v", l)
	}
}

// KEY-04 gate closed.
func TestTodosGateClosed(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.key("ctrl+t")
	if s := f.screen(); !strings.Contains(s, "the todo list needs daemon support (todos)") {
		t.Fatalf("screen:\n%s", s)
	}
}

// CMD-09, PERM-13: /permissions loads the daemon's rules and removes one.
func TestPermissionsCommand(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = permissionsCallFn
	f.typeText("/permissions")
	f.key("enter")
	s := f.screen()
	if !strings.Contains(s, "Bash(npm test *) · workspace") || strings.Contains(s, "Mode: default") {
		t.Fatalf("/permissions:\n%s", s)
	}
	f.key("down") // the header has the focus first (Claude Code 2.1.341)
	f.key("down")
	f.key("down")
	f.key("enter")
	f.key("enter")
	if p := rpcParams(t, f, "permission.rules.remove", 0); p["rule_id"] != "grt_1" || p["session_id"] != "ses-1" {
		t.Fatalf("remove = %v", p)
	}
	if n := len(f.link.CallsTo("permission.rules.list")); n < 2 {
		t.Fatalf("rules not reloaded after remove (%d lists)", n)
	}
	f.key("left") // Recently blocked
	if s := f.screen(); !strings.Contains(s, "Bash(rm -rf build) · plan mode") {
		t.Fatalf("blocked tab:\n%s", s)
	}
}

func permissionsCallFn(method string, params, result any) error {
	switch method {
	case "permission.rules.list":
		return json.Unmarshal([]byte(`{"session_id":"ses-1","mode":"default","mode_source":"session","rules":[
			{"id":"config:0","source":"config","tool_pattern":"*","tool_effects":["write"],"effect":"ask","removable":false},
			{"id":"config:1","source":"config","tool_pattern":"Read","effect":"allow","removable":false},
			{"id":"grt_1","source":"workspace","tool_pattern":"Bash","resource_pattern":"npm test *","effect":"allow","removable":true,"workspace_path":"/home/dev/src/calc"},
			{"id":"grt_2","source":"session","tool_pattern":"Bash","resource_pattern":"git push *","effect":"deny","removable":true}],
			"protected":{"dirs":[".git",".sxh"],"files":[".bashrc"]}}`), result)
	case "permission.blocked.list":
		return json.Unmarshal([]byte(`{"blocked":[{"tool":"Bash","resource":"rm -rf build","mode":"plan","title":"Bash command"}]}`), result)
	}
	return nil
}

// CMD-54: /approvals lists requests of other sessions and opens one.
func TestApprovalsCommand(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.List = []state.SessionInfo{{ID: "ses-2", Name: "deploy"}}
	f.link.CallFn = func(method string, params, result any) error {
		if method == "permission.list" {
			return json.Unmarshal([]byte(`{"approvals":[{"id":"ap-9","session_id":"ses-2","turn_id":"t9","tool":"Bash",
				"resource":"make deploy","state":"PENDING","title":"Bash command","created_at":"2026-12-02T11:58:00Z"}]}`), result)
		}
		return nil
	}
	f.typeText("/approvals")
	f.key("enter")
	s := f.screen()
	if !strings.Contains(s, "Pending approvals") || !strings.Contains(s, "❯ Bash command · make deploy") || !strings.Contains(s, "deploy · 2m 0s ago") {
		t.Fatalf("/approvals:\n%s", s)
	}
	p := rpcParams(t, f, "permission.list", 0)
	if _, scoped := p["session_id"]; scoped || p["state"] != "PENDING" {
		t.Fatalf("permission.list = %v", p)
	}
	f.key("enter")
	if s := f.screen(); !strings.Contains(s, "Bash command") || !strings.Contains(s, "make deploy") || strings.Contains(s, "Pending approvals") {
		t.Fatalf("opened:\n%s", s)
	}
	f.key("esc")
	if p := rpcParams(t, f, "permission.deny", 0); p["approval_id"] != "ap-9" {
		t.Fatalf("deny = %v", p)
	}
}

// PERM-19, D14: the alert is off by default; bell / OSC 9 announce a new
// request once; the title badge counts waiting requests.
func TestApprovalNotify(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	if cmd := notifyHook(f.m, nil); cmd != nil {
		t.Fatal("alert without a pending request")
	}
	f.m.s.Apply(f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "state": "PENDING"}))
	if cmd := notifyHook(f.m, nil); cmd != nil {
		t.Fatal("alert while off (D14)")
	}
	for _, c := range []struct{ mode, want string }{
		{NotifyBell, "\a"},
		{NotifyOSC9, "\x1b]9;calc-mod: waiting for your approval\x07"},
		{NotifyOSC777, "\x1b]777;notify;sxh;calc-mod: waiting for your approval\x07"},
	} {
		f.m.o.Notify = NotifyOptions{Mode: c.mode, TitleBadge: true}
		f.m.s.Apply(f.ev("permission.requested", map[string]any{"approval_id": "ap-" + c.mode, "turn_id": "turn-1", "tool": "Bash", "state": "PENDING"}))
		cmd := notifyHook(f.m, nil)
		if cmd == nil {
			t.Fatalf("%s: no alert", c.mode)
		}
		if raw, ok := cmd().(tea.RawMsg); !ok || raw.Msg != c.want {
			t.Fatalf("%s: %#v", c.mode, cmd())
		}
		if notifyHook(f.m, nil) != nil {
			t.Fatalf("%s: alerted twice", c.mode)
		}
	}
	if got := f.m.title(); !strings.HasPrefix(got, "(4) sxh · calc-mod") {
		t.Fatalf("title = %q", got)
	}
	if _, err := ParseNotifyMode("loud"); err == nil {
		t.Fatal("bad mode accepted")
	}
}

// LAUNCH-05: the trust program records "Yes" with workspace.trust.set.
func TestTrustModel(t *testing.T) {
	link := daemonlink.NewFake()
	link.CallFn = func(method string, params, result any) error { return nil }
	m := &trustModel{o: TrustOptions{Link: link, Term: term.Caps{Glyphs: term.Unicode}, Theme: theme.Default(), Keys: keymap.Default()},
		d: dialogs.NewTrust(dialogs.TrustInfo{Path: "/w/calc", Required: true}, "")}
	run := func(cmd tea.Cmd) {
		for cmd != nil {
			msg := cmd()
			if _, ok := msg.(tea.QuitMsg); ok {
				return
			}
			_, cmd = m.Update(msg)
		}
	}
	_, cmd := m.Update(keyMsg("down"))
	run(cmd)
	_, cmd = m.Update(keyMsg("enter"))
	run(cmd)
	if !m.trusted || len(link.CallsTo("workspace.trust.set")) != 1 {
		t.Fatalf("trusted=%v calls=%v", m.trusted, link.Calls())
	}
	// The home folder: Yes records nothing; the link creates this run's
	// sessions there as untrusted (TOOL-84).
	link = daemonlink.NewFake()
	link.CallFn = func(method string, params, result any) error { return nil }
	m = &trustModel{o: TrustOptions{Link: link, Path: "/home/dev", Term: m.o.Term, Theme: m.o.Theme, Keys: m.o.Keys},
		d: dialogs.NewTrust(dialogs.TrustInfo{Path: "/home/dev", Required: true, Home: true}, "/home/dev")}
	_, cmd = m.Update(keyMsg("down"))
	run(cmd)
	_, cmd = m.Update(keyMsg("enter"))
	run(cmd)
	if !m.trusted || len(link.CallsTo("workspace.trust.set")) != 0 || len(link.CallsTo("allow_untrusted")) == 0 {
		t.Fatalf("home folder: trusted=%v calls=%v", m.trusted, link.Calls())
	}
	m = &trustModel{o: m.o, d: dialogs.NewTrust(dialogs.TrustInfo{Path: "/w/calc"}, "")}
	_, cmd = m.Update(keyMsg("enter"))
	run(cmd)
	if m.trusted || !m.done {
		t.Fatal("default must be No, exit")
	}
}

// PERM-27: the Shift+Tab cycle is Claude Code 2.1.337's: default →
// accept edits → plan → [bypass, after a launch flag] → [auto, when the
// daemon has it] → default; bypass → auto; auto and dontAsk → default.
func TestNextModeAsClaudeCode(t *testing.T) {
	walk := func(start string, bypass, auto bool, n int) string {
		out, cur := []string{}, start
		for i := 0; i < n; i++ {
			cur = nextMode(cur, bypass, auto)
			out = append(out, cur)
		}
		return strings.Join(out, " ")
	}
	for _, tc := range []struct {
		start        string
		bypass, auto bool
		want         string
	}{
		{ModeAuto, false, true, "default acceptEdits plan auto default"},
		{ModeDefault, false, false, "acceptEdits plan default acceptEdits"},
		{ModeDefault, true, true, "acceptEdits plan bypassPermissions auto default"},
		{ModeDefault, true, false, "acceptEdits plan bypassPermissions default"},
		{ModeBypass, false, true, "auto default"},
		{ModeDontAsk, true, true, "default acceptEdits"},
		{"", false, true, "acceptEdits plan auto"},
	} {
		if got := walk(tc.start, tc.bypass, tc.auto, len(strings.Fields(tc.want))); got != tc.want {
			t.Errorf("from %q (bypass=%v auto=%v): got %q, want %q", tc.start, tc.bypass, tc.auto, got, tc.want)
		}
	}
}

// PERM-27: with a daemon that has auto mode, Shift+Tab reaches it after
// plan and leaves it to default; a daemon that refuses it (auto mode
// turned off) is skipped without a toast and left out afterwards.
func TestModeCycleAuto(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, append([]string{"auto_mode"}, tui3Features...)...)
	f.configChanged(ModeAuto)
	if s := f.screen(); !strings.Contains(s, "⏵⏵ auto mode on (shift+tab to cycle)") {
		t.Fatalf("auto footer:\n%s", s)
	}
	f.key("shift+tab")
	f.configChanged("default")
	f.key("shift+tab")
	f.configChanged("acceptEdits")
	f.key("shift+tab")
	f.configChanged("plan")
	f.key("shift+tab")
	if got := configured(f); strings.Join(got, ",") != "default,acceptEdits,plan,auto" {
		t.Fatalf("configure = %v", got)
	}

	// Refused: on to default, no toast, and the next round skips auto.
	g := newFixture(t, daemonlink.RoleApprover)
	withCaps(g, append([]string{"auto_mode"}, tui3Features...)...)
	g.configChanged("plan")
	g.send(modeResultMsg{target: ModeAuto, cycle: true,
		err: &daemonlink.RPCError{Method: "session.configure", Code: daemonlink.CodeDenied, Message: "auto mode is disabled"}})
	if got := configured(g); strings.Join(got, ",") != "default" {
		t.Fatalf("after a refused auto: configure = %v", got)
	}
	if strings.Contains(g.screen(), "auto mode is") {
		t.Fatalf("a refused auto in the cycle showed a toast:\n%s", g.screen())
	}
	if got := g.m.cycleNext(ModePlan); got != ModeDefault {
		t.Fatalf("auto still in the cycle after a refusal: %q", got)
	}

	// Refused for the session's model (OWN-122; Claude Code 2.1.358,
	// live): on to default with its note, and auto stays in the cycle,
	// since another model may have it.
	h := newFixture(t, daemonlink.RoleApprover)
	withCaps(h, append([]string{"auto_mode"}, tui3Features...)...)
	h.configChanged("plan")
	h.send(modeResultMsg{target: ModeAuto, cycle: true,
		err: &daemonlink.RPCError{Method: "session.configure", Code: daemonlink.CodeDenied, Message: "permission_mode: auto mode unavailable for this model"}})
	if got := configured(h); strings.Join(got, ",") != "default" {
		t.Fatalf("after auto refused for the model: configure = %v", got)
	}
	if !strings.Contains(h.screen(), "auto mode unavailable for this model") {
		t.Fatalf("no note for a model without auto mode:\n%s", h.screen())
	}
	if got := h.m.cycleNext(ModePlan); got != ModeAuto {
		t.Fatalf("auto left the cycle for good: %q", got)
	}
}

// PERM-28: a call the auto mode classifier blocked raises Claude Code's
// notification; a deny rule's block does not.
func TestAutoModeBlockedToast(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, append([]string{"auto_mode"}, tui3Features...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.emit(f.ev("permission.blocked", map[string]any{"session_id": "ses-1", "tool": "Bash", "source": "policy", "reason": "deny rule"}))
	if s := f.screen(); strings.Contains(s, "blocked by auto mode") {
		t.Fatalf("a rule's block raised the auto mode toast:\n%s", s)
	}
	f.emit(f.ev("permission.blocked", map[string]any{"session_id": "ses-1", "tool": "Bash", "source": "classifier",
		"reason": "[Git Destructive] force push to the default branch"}))
	// The tool's name, then "Auto mode: <reason>" cut to 40 cells.
	if s := f.screen(); !strings.Contains(s, "bash blocked by auto mode · /permissions · Auto mode: [Git Destructive] force push…") {
		t.Fatalf("toast:\n%s", s)
	}
	if lead, tone := f.m.toasts.Lead(); lead != "bash blocked by auto mode" || tone != theme.Error {
		t.Fatalf("lead %q tone %v", lead, tone)
	}
	// Blocks that follow one another fold into a count.
	f.emit(f.ev("permission.blocked", map[string]any{"session_id": "ses-1", "tool": "Write", "source": "classifier", "reason": "[Data Exfiltration] x"}))
	if s := f.screen(); !strings.Contains(s, "2 recent blocks by auto mode · /permissions · Auto mode: [Data Exfiltration] x") {
		t.Fatalf("folded toast:\n%s", s)
	}
	// A subagent's blocked call notifies the same way; one that did not
	// run for want of a verdict has its own notice, in the warning colour.
	f.advance(time.Minute)
	f.emit(f.ev("subagent.blocked", map[string]any{"child_session_id": "ses-2", "tool": "Bash", "source": "classifier", "reason": "[Git Destructive] y"}))
	if s := f.screen(); !strings.Contains(s, "bash blocked by auto mode · /permissions · Auto mode: [Git Destructive] y") {
		t.Fatalf("subagent's block:\n%s", s)
	}
	f.emit(f.ev("subagent.blocked", map[string]any{"child_session_id": "ses-2", "tool": "Bash", "source": "classifier",
		"reason": "no verdict", "classifier": map[string]any{"unavailable": true}}))
	if s := f.screen(); !strings.Contains(s, "Agent's bash not run · auto mode's check had no usable answer") {
		t.Fatalf("subagent's call not run:\n%s", s)
	}
	if lead, tone := f.m.toasts.Lead(); lead != "Agent's bash not run" || tone != theme.Warning {
		t.Fatalf("lead %q tone %v", lead, tone)
	}
	f.emit(f.ev("subagent.blocked", map[string]any{"child_session_id": "ses-2", "tool": "Read", "source": "classifier",
		"classifier": map[string]any{"unavailable": true}}))
	if s := f.screen(); !strings.Contains(s, "2 agent actions not run · auto mode's check had no usable answer") {
		t.Fatalf("folded not-run notice:\n%s", s)
	}
	// A call of this session without a verdict has its row only.
	f.advance(time.Minute)
	f.emit(f.ev("permission.blocked", map[string]any{"session_id": "ses-1", "tool": "Bash", "source": "classifier",
		"classifier": map[string]any{"unavailable": true}}))
	if s := f.screen(); strings.Contains(s, "not run ·") || strings.Contains(s, "blocked by auto mode ·") {
		t.Fatalf("own call without a verdict raised a notice:\n%s", s)
	}
}

// T6 (Claude Code 2.1.341): the prompt also runs in a trusted folder of
// an untrusted repository with skills or commands higher up; "No,
// continue without trusting the repository" goes on and records
// nothing; Yes in a repository records the repository's root.
func TestTrustModelRepository(t *testing.T) {
	link := daemonlink.NewFake()
	cont := dialogs.TrustInfo{Path: "/w/r/sub", RepoRoot: "/w/r", Required: true, Trusted: true, RepoHigherUp: []string{"/w/r"}}
	link.Handle("workspace.trust.get", func(any) (any, error) { return cont, nil })
	caps := link.Caps
	caps.Features[string(daemonlink.GateTrust)] = true
	if _, need, err := TrustNeeded(context.Background(), link, caps, "/w/r/sub"); err != nil || !need {
		t.Fatalf("need=%v err=%v", need, err)
	}
	link.CallFn = func(method string, params, result any) error { return nil }
	run := func(m *trustModel, keys ...string) {
		for _, k := range keys {
			_, cmd := m.Update(keyMsg(k))
			for cmd != nil {
				msg := cmd()
				if _, ok := msg.(tea.QuitMsg); ok {
					break
				}
				_, cmd = m.Update(msg)
			}
		}
	}
	o := TrustOptions{Link: link, Term: term.Caps{Glyphs: term.Unicode}, Theme: theme.Default(), Keys: keymap.Default()}
	m := &trustModel{o: o, d: dialogs.NewTrust(cont, "")}
	run(m, "enter")
	if !m.trusted || len(link.CallsTo("workspace.trust.set")) != 0 {
		t.Fatalf("continue: trusted=%v calls=%v", m.trusted, link.Calls())
	}
	m = &trustModel{o: o, d: dialogs.NewTrust(cont, "")}
	run(m, "down", "enter")
	sets := link.CallsTo("workspace.trust.set")
	if !m.trusted || len(sets) != 1 || sets[0].Args[0].(map[string]any)["path"] != "/w/r" {
		t.Fatalf("yes: trusted=%v calls=%v", m.trusted, link.Calls())
	}
}
