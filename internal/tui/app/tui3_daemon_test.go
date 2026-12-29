package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// live drives the root model against a real sxh-daemon (daemontest): RPCs go
// to the daemon and the event stream feeds Update, as in app.Run, but
// synchronously so the test can read the screen between steps.
type live struct {
	t    *testing.T
	d    *daemontest.Daemon
	link *daemonlink.Client
	m    *Model
	ch   chan tea.Msg
}

func startLive(t *testing.T, cfg func(*config.Config)) *live {
	t.Helper()
	if testing.Short() {
		t.Skip("real daemon")
	}
	d := daemontest.Start(t, daemontest.Options{Configure: cfg})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "tui3-live"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	return &live{t: t, d: d, link: link, ch: make(chan tea.Msg, 256)}
}

// open creates a session in ws, attaches and starts the model.
func (l *live) open(ws string) {
	l.t.Helper()
	ctx := context.Background()
	if err := os.MkdirAll(ws, 0o755); err != nil {
		l.t.Fatal(err)
	}
	caps, err := l.link.Capabilities(ctx)
	if err != nil {
		l.t.Fatal(err)
	}
	info, err := l.link.CreateSession(ctx, "live", ws, "")
	if err != nil {
		l.t.Fatal(err)
	}
	snap, err := l.link.Attach(ctx, info.ID, daemonlink.RoleApprover)
	if err != nil {
		l.t.Fatal(err)
	}
	m := New(Options{
		Link: l.link, Caps: caps, Role: daemonlink.RoleApprover, Snapshot: snap, Ctx: ctx,
		Term: term.Caps{Glyphs: term.Unicode, Home: "/nonexistent"}, Theme: theme.Default(), Motion: anim.MotionOff,
		HistoryPath: filepath.Join(l.t.TempDir(), "h.jsonl"), Workspace: ws, Version: "test",
	})
	m.ticker.Schedule = noTick
	l.m = m
	sctx, stop := context.WithCancel(ctx)
	l.t.Cleanup(stop)
	go func() {
		_ = l.link.Stream(sctx, info.ID, snap.Cursor, daemonlink.SenderFunc(func(msg tea.Msg) { l.ch <- msg }))
	}()
	l.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	l.waitFor("the event stream", func(string) bool { return l.m.s.Conn().State == state.ConnConnected })
}

func (l *live) send(msg tea.Msg) {
	_, cmd := l.m.Update(msg)
	l.run(cmd, 0)
}

func (l *live) run(cmd tea.Cmd, depth int) {
	if cmd == nil || depth > 12 {
		return
	}
	switch msg := cmd().(type) {
	case nil, anim.FrameMsg, tea.QuitMsg:
	case tea.BatchMsg:
		for _, c := range msg {
			l.run(c, depth+1)
		}
	default:
		if isTeaInternal(msg) {
			return
		}
		_, next := l.m.Update(msg)
		l.run(next, depth+1)
	}
}

func (l *live) key(k string) { l.send(keyMsg(k)) }

func (l *live) typeText(s string) {
	for _, r := range s {
		l.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func (l *live) screen() string {
	lines, _ := l.m.Render(l.m.w, l.m.h)
	for i, s := range lines {
		lines[i] = strings.TrimRight(ansi.Strip(s), " ")
	}
	return strings.Join(lines, "\n")
}

// waitFor pumps daemon events until the screen satisfies ok.
func (l *live) waitFor(what string, ok func(string) bool) string {
	l.t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		if s := l.screen(); ok(s) {
			return s
		}
		select {
		case msg := <-l.ch:
			l.send(msg)
		case <-time.After(50 * time.Millisecond):
		case <-deadline:
			l.t.Fatalf("timed out waiting for %s:\n%s", what, l.screen())
		}
	}
}

func (l *live) waitText(want string) string {
	l.t.Helper()
	return l.waitFor(want, func(s string) bool { return strings.Contains(s, want) })
}

func toolStep(id, tool string, args any) fake.ToolCallStep {
	b, _ := json.Marshal(args)
	return fake.ToolCallStep{CallID: id, Tool: tool, Args: b}
}

// Against sxh-daemon: Shift+Tab sets the mode through session.configure and the
// footer follows session.config_changed (KEY-02, PERM-08); TodoWrite
// drives the checklist (PLAN-08); AskUserQuestion opens the question
// pane and the answer reaches the model (PLAN-06).
func TestLiveModesTodosQuestion(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENABLE_TASKS", "false") // TodoWrite's mode
	l := startLive(t, func(c *config.Config) { c.Tools.OptIn = []string{"TodoWrite"} })
	l.open(filepath.Join(l.d.Dir, "ws"))
	for _, g := range []daemonlink.Gate{daemonlink.GatePermissionModes, daemonlink.GateTodos, daemonlink.GateQuestions, daemonlink.GatePlanMode} {
		if !l.m.o.Caps.Gate(g) {
			t.Fatalf("sxh-daemon does not advertise %s", g)
		}
	}

	l.key("shift+tab")
	l.waitText("⏵⏵ accept edits on (shift+tab to cycle)")
	l.key("shift+tab")
	l.waitText("⏸ plan mode on (shift+tab to cycle)")
	// The cycle is Claude Code's: auto follows plan (PERM-27).
	l.key("shift+tab")
	l.waitText("⏵⏵ auto mode on (shift+tab to cycle)")
	l.key("shift+tab")
	l.waitText("⏸ manual mode on · ? for shortcuts")

	l.d.Fake().SetSteps(
		toolStep("t1", "TodoWrite", map[string]any{"todos": []map[string]any{
			{"content": "Read calc.py", "status": "completed", "activeForm": "Reading calc.py"},
			{"content": "Add mod()", "status": "in_progress", "activeForm": "Adding mod()"},
			{"content": "Run the tests", "status": "pending", "activeForm": "Running the tests"}}}),
		toolStep("q1", "AskUserQuestion", map[string]any{"questions": []map[string]any{{
			"question": "Which database?", "header": "Database",
			"options": []map[string]any{{"label": "SQLite", "description": "Embedded"}, {"label": "Postgres", "description": "Server"}}}}}),
		fake.TextStep{Chunks: []string{"Using Postgres."}},
	)
	l.typeText("plan the service")
	l.key("enter")
	l.waitText("Ask · Database")
	if todos := state.Todos(l.m.s); len(todos.Todos) != 3 || todos.Todos[1].ActiveForm != "Adding mod()" {
		t.Fatalf("todos = %+v", todos)
	}
	l.key("2")
	// The answer's text is an ephemeral delta and the event that closes
	// the pane a durable one: sxh-daemon sends the two on separate
	// subscriptions that may interleave (internal/server/subscribe.go),
	// so the delta can arrive first. What holds is the state both lead
	// to (TestTextDeltaBeforeTheAnswerEvent has the order by itself).
	l.waitFor("the answer's text and no question pane", func(s string) bool {
		return strings.Contains(s, "Using Postgres.") && !strings.Contains(s, "Ask · Database")
	})
	s := l.waitText("1/3 tasks done")
	for _, want := range []string{"● Update Todos", "✔ Read calc.py", "◼ Add mod()", "◻ Run the tests", "ctrl+t to hide tasks"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	l.key("ctrl+t")
	l.waitFor("hidden tasks", func(s string) bool { return !strings.Contains(s, "1/3 tasks done") })
}

// Against sxh-daemon: plan mode, ExitPlanMode, the plan pane, and approval
// switching the mode in the same transaction (PLAN-01, PLAN-04).
func TestLivePlanApproval(t *testing.T) {
	l := startLive(t, nil)
	l.open(filepath.Join(l.d.Dir, "ws"))
	// The plan is the plan file's (Claude Code 2.1.352: ExitPlanMode
	// shows the file, never a plan in its input).
	if err := l.link.Call(context.Background(), "plan.update", map[string]any{
		"session_id": l.m.sid(), "content": "# Plan: Add mod()\n\nAdd mod(a, b) under div().\n",
	}, nil); err != nil {
		t.Fatal(err)
	}
	l.d.Fake().SetSteps(
		toolStep("p1", "ExitPlanMode", map[string]any{}),
		fake.TextStep{Chunks: []string{"Implementing now."}},
	)
	l.m.prefs = l.m.prefs.With(prefs.PlanSidebar, false) // plan mode, not a plan for review
	l.typeText("/plan add mod() to calc.py")
	l.key("enter")
	l.waitText("⏸ plan mode on")
	s := l.waitText("Ready to code?")
	if !strings.Contains(s, "Plan: Add mod()") || !strings.Contains(s, "❯ 1. Yes, and use auto mode") {
		t.Fatalf("plan pane:\n%s", s)
	}
	l.key("1")
	l.waitText("Implementing now.")
	s = l.waitText("⏵⏵ auto mode on")
	// The plan's path is a temporary folder of random length: the line
	// may wrap anywhere, so the words are compared without the wrap.
	flat := strings.Join(strings.Fields(s), " ")
	if strings.Contains(s, "Ready to code?") || !strings.Contains(s, "● Approved sxh's plan") || !strings.Contains(flat, "· /plan to edit") {
		t.Fatalf("after approval:\n%s", s)
	}
}

// Against sxh-daemon: a workspace that needs trust refuses session.create with
// -32006; the trust prompt records "Yes" and the retry succeeds
// (LAUNCH-05, LAUNCH-06).
func TestLiveWorkspaceTrust(t *testing.T) {
	l := startLive(t, func(c *config.Config) { c.Workspace.RequireTrust = true })
	ctx := context.Background()
	ws := filepath.Join(l.d.Dir, "untrusted")
	if err := os.MkdirAll(filepath.Join(ws, ".sxh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("# rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".sxh", "settings.json"), []byte(`{"env":{"A":"1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.link.CreateSession(ctx, "x", ws, ""); !daemonlink.IsCode(err, daemonlink.CodeUntrusted) {
		t.Fatalf("create in an untrusted workspace: %v", err)
	}
	caps, _ := l.link.Capabilities(ctx)
	info, need, err := TrustNeeded(ctx, l.link, caps, ws)
	if err != nil || !need {
		t.Fatalf("TrustNeeded = %+v %v %v", info, need, err)
	}
	m := &trustModel{o: TrustOptions{Link: l.link, Term: term.Caps{Glyphs: term.Unicode}, Theme: theme.Default(), Keys: keymap.Default()},
		d: dialogs.NewTrust(info, ""), w: 100, h: 40}
	// Claude Code 2.1.353 names the folder only: neither its settings
	// files nor its instructions.
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, " Trust this folder?\n\n "+info.Path+"\n\n Files here can run code without asking. Learn more: https://code.claude.com/docs/en/permissions\n") ||
		strings.Contains(v, "settings.json") || strings.Contains(v, "AGENTS.md") {
		t.Fatalf("the dialog:\n%s", v)
	}
	m.Update(keyMsg("down")) // "No, exit" has the focus
	_, cmd := m.Update(keyMsg("enter"))
	for cmd != nil {
		msg := cmd()
		if _, ok := msg.(tea.QuitMsg); ok {
			break
		}
		_, cmd = m.Update(msg)
	}
	if !m.trusted {
		t.Fatal("trust not recorded")
	}
	if _, err := l.link.CreateSession(ctx, "x", ws, ""); err != nil {
		t.Fatalf("create after trust: %v", err)
	}
}

// Against sxh-daemon: a file edit asks in default mode with the daemon's
// options; shift+tab approves and switches to accept edits (PERM-01,
// PERM-03, PERM-09).
func TestLiveEditApprovalThenMode(t *testing.T) {
	l := startLive(t, nil)
	ws := filepath.Join(l.d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "calc.py"), []byte("def div(a, b):\n    return a / b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.open(ws)
	l.d.Fake().SetSteps(
		toolStep("r1", "Read", map[string]any{"path": "calc.py"}),
		toolStep("e1", "Edit", map[string]any{"path": "calc.py", "old_string": "    return a / b\n",
			"new_string": "    return a / b\n\n\ndef mod(a, b):\n    return a % b\n"}),
		fake.TextStep{Chunks: []string{"Added mod()."}},
	)
	l.typeText("add mod")
	l.key("enter")
	s := l.waitText("Do you want to make this edit to calc.py?")
	for _, want := range []string{"Edit file", "+def mod(a, b):", "❯ 1. Yes", "Yes, and switch to accept edits"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	l.key("shift+tab")
	l.waitText("Added mod().")
	l.waitText("⏵⏵ accept edits on")
	b, _ := os.ReadFile(filepath.Join(ws, "calc.py"))
	if !strings.Contains(string(b), "def mod(a, b):") {
		t.Fatalf("file not edited:\n%s", b)
	}
}
