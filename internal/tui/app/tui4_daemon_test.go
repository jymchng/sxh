package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// TUI-4 commands against a real in-process sxh-daemon (internal/testutil/
// daemontest): the app Model is attached through a real daemonlink.Client
// and driven like the FakeLink fixtures; RPCs run synchronously in the
// test goroutine and stream events are pumped in with wait(). Each test
// skips when the daemon does not advertise the feature it needs.

// daemonFixture is a Model attached to a session of a test daemon.
type daemonFixture struct {
	*fixture
	d       *daemontest.Daemon
	client  *daemonlink.Client
	caps    daemonlink.Capabilities
	ws      string // the session's workspace (symlinks resolved)
	userDir string // the daemon's user instruction directory
	sid     string

	mu    sync.Mutex
	inbox []tea.Msg
}

// Send receives stream messages (daemonlink.Sender); they are applied by
// pump on the test goroutine.
func (f *daemonFixture) Send(msg tea.Msg) {
	f.mu.Lock()
	f.inbox = append(f.inbox, msg)
	f.mu.Unlock()
}

// pump applies the stream messages received so far.
func (f *daemonFixture) pump() {
	f.mu.Lock()
	msgs := f.inbox
	f.inbox = nil
	f.mu.Unlock()
	for _, m := range msgs {
		f.send(m)
	}
}

// wait pumps events until cond holds.
func (f *daemonFixture) wait(what string, cond func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		f.pump()
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.t.Fatalf("timeout waiting for %s; screen:\n%s", what, f.screen())
}

// need skips the test unless the daemon opens every gate.
func (f *daemonFixture) need(gates ...daemonlink.Gate) {
	f.t.Helper()
	for _, g := range gates {
		if !f.caps.Gate(g) {
			f.t.Skipf("sxh-daemon does not advertise %s", g.Requirement())
		}
	}
}

// rpc calls the daemon directly (to check what a command really did).
func (f *daemonFixture) rpc(method string, params map[string]any, result any) {
	f.t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	params["session_id"] = f.sid
	if err := f.client.Call(context.Background(), method, params, result); err != nil {
		f.t.Fatalf("%s: %v", method, err)
	}
}

// newDaemonFixture starts a daemon, creates a session in a temporary
// workspace (prepared by setup before the session exists) and attaches a
// Model to it. The daemon's user instruction directories point at empty
// temporary directories, so the developer's own files never leak in.
func newDaemonFixture(t *testing.T, configure func(*config.Config), setup func(ws, userDir string)) *daemonFixture {
	t.Helper()
	// Short paths: tests read the workspace's files off the screen, and
	// macOS's /private/var/folders/…/T/<test name>/001 is cut there.
	dir := func() string {
		d, err := filepath.EvalSymlinks(shortTempDir(t))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	ws, userDir, claudeDir := dir(), dir(), dir()
	if setup != nil {
		setup(ws, userDir)
	}
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Instructions.UserDir = userDir
		c.Instructions.ClaudeUserDir = claudeDir
		if configure != nil {
			configure(c)
		}
	}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "tui4-daemon-test", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Prompt suggestions and recaps would take the fake provider's
	// scripted replies (suggest_test.go covers them).
	delete(caps.Features, gateSidePurpose)
	info, err := link.CreateSession(ctx, "tui4-daemon", ws, newIdemKey())
	if err != nil {
		t.Fatal(err)
	}
	snap, err := link.Attach(ctx, info.ID, daemonlink.RoleApprover)
	if err != nil {
		t.Fatal(err)
	}
	clock := anim.NewFakeClock(time.Now())
	m := New(Options{
		Link: link, Caps: caps, Role: daemonlink.RoleApprover, Snapshot: snap, Ctx: ctx,
		// A home that matches nothing keeps every path absolute on screen.
		Term:  term.Caps{Glyphs: term.Unicode, Home: "/nonexistent-home"},
		Theme: theme.Default(), Motion: anim.MotionFull, Clock: clock,
		Header:      transcript.Header{Version: "0.1.0", DaemonVersion: caps.Version, Cwd: ws},
		HistoryPath: filepath.Join(t.TempDir(), "history.jsonl"), Workspace: ws,
		Version: "0.1.0", Socket: d.Socket,
	})
	m.ticker.Schedule = noTick
	f := &daemonFixture{fixture: &fixture{t: t, m: m, clock: clock}, d: d, client: link, caps: caps, ws: ws, userDir: userDir, sid: info.ID}
	sctx, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	go func() { _ = link.Stream(sctx, info.ID, snap.Cursor, f) }()
	f.send(tea.WindowSizeMsg{Width: 160, Height: 50})
	f.send(daemonlink.ConnMsg{SessionID: info.ID, State: state.ConnConnected})
	f.run(m.Init(), 0)
	return f
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDaemonRememberThenMemory(t *testing.T) {
	f := newDaemonFixture(t, nil, func(ws, _ string) {
		writeFile(t, filepath.Join(ws, "AGENTS.md"), "# Project\n\nRun make check.\n")
	})
	f.need(daemonlink.GateRemember, daemonlink.GateMemory, daemonlink.GateInstructions)
	ran := captureEditor(t, nil)

	f.command("/remember prefer tabs over spaces")
	if f.topID() != "notice" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Saved memory: MEMORY.md (project)", "prefer tabs over spaces")
	f.key("esc")
	// MEM-14: a typed note; near-duplicates already saved are shown first.
	f.command("/remember feedback prefer tabs over spaces always")
	f.mustContain("Similar memories already saved:", ": prefer tabs over spaces", "Saved memory: MEMORY.md (project)", "(feedback): prefer tabs over spaces always")
	f.key("esc")
	f.command("/remember --user answer briefly")
	f.mustContain("Saved memory: MEMORY.md (user)", "answer briefly")
	f.key("esc")

	f.command("/memory")
	if f.topID() != "memory" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	// The project's AGENTS.md is loaded, so it is listed first and has
	// the focus (Claude Code 2.1.341); Enter opens it in the editor and
	// closes the dialog.
	f.mustContain("Memory", "Auto-memory", "Project instructions", "Open auto-memory folder")
	f.key("enter")
	if len(*ran) != 1 || (*ran)[0].Args[len((*ran)[0].Args)-1] != filepath.Join(f.ws, "AGENTS.md") {
		t.Fatalf("editor runs %d (%v)", len(*ran), *ran)
	}
	if f.topID() == "memory" {
		t.Fatal("dialog still open after opening a file")
	}
	// The auto-memory folder is the project's memory root.
	var list struct {
		Roots map[string]string `json:"roots"`
	}
	f.rpc("memory.list", nil, &list)
	if raw, err := os.ReadFile(filepath.Join(list.Roots["project"], "MEMORY.md")); err != nil || !strings.Contains(string(raw), "prefer tabs over spaces") {
		t.Fatalf("project MEMORY.md on disk: %q, %v", raw, err)
	}
	// "Open auto-memory folder" hands the folder to the system opener
	// and keeps the dialog open (Claude Code 2.1.341).
	var opened []string
	prev := openTarget
	openTarget = func(s string) error { opened = append(opened, s); return nil }
	t.Cleanup(func() { openTarget = prev })
	f.command("/memory")
	for i := 0; i < 8 && !strings.Contains(f.screen(), "❯ Open auto-memory folder"); i++ {
		f.key("down")
	}
	f.key("enter")
	if len(opened) != 1 || opened[0] != list.Roots["project"] || len(*ran) != 1 || f.topID() != "memory" {
		t.Fatalf("folder: opened %v, editor %v, top %q", opened, *ran, f.topID())
	}
}

func TestDaemonMemoryDisabled(t *testing.T) {
	f := newDaemonFixture(t, func(c *config.Config) { c.Memory.Disabled = true }, nil)
	f.need(daemonlink.GateMemory, daemonlink.GateInstructions)
	f.command("/memory")
	if f.topID() != "memory" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Memory", "Auto-memory", "off · disabled in sxh-daemon")
	if strings.Contains(f.screen(), "auto-memory folder") {
		t.Fatalf("folder offered with memory disabled:\n%s", f.screen())
	}
	f.key("esc")
	if f.caps.Gate(daemonlink.GateRemember) {
		f.command("/remember x")
		f.mustContain("Nothing was saved: memory is disabled in sxh-daemon (memory.disabled).")
	}
}

// lastUserTexts is the text blocks of the last user message of a
// provider request.
func lastUserTexts(req providers.Request) []string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role != providers.RoleUser {
			continue
		}
		var out []string
		for _, b := range req.Messages[i].Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				out = append(out, tb.Text)
			}
		}
		return out
	}
	return nil
}

func TestDaemonInitProducesATurn(t *testing.T) {
	f := newDaemonFixture(t, nil, nil)
	f.need(daemonlink.GateInitPrompt)
	var want struct {
		Prompt string `json:"prompt"`
		Target string `json:"target"`
		Exists bool   `json:"exists"`
	}
	f.rpc("instructions.init_prompt", nil, &want)
	if want.Prompt == "" || want.Exists {
		t.Fatalf("init_prompt %+v", want)
	}
	f.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"I will write ", "the instruction file."}})
	f.command("/init")
	if f.toastText() != "" { // Claude Code 2.1.337 shows no toast
		t.Fatalf("toast %q", f.toastText())
	}
	f.wait("the model's reply", func() bool { return strings.Contains(f.screen(), "I will write the instruction file.") })
	reqs := f.d.Fake().Requests()
	if len(reqs) == 0 {
		t.Fatal("the provider saw no request")
	}
	// A command turn (CMD-57): the turn's input is the line typed, the
	// daemon's prompt goes to the model after the command tags.
	found := false
	for _, turn := range f.m.s.Turns() {
		if turn.Input == "/init" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no turn with /init as its input; turns %d", len(f.m.s.Turns()))
	}
	blocks := lastUserTexts(reqs[len(reqs)-1])
	if len(blocks) < 2 || blocks[len(blocks)-1] != want.Prompt ||
		blocks[len(blocks)-2] != "<command-message>init</command-message>\n<command-name>/init</command-name>\n" {
		t.Fatalf("the model got %q", blocks)
	}
	if scr := f.screen(); !strings.Contains(scr, "❯ /init") || strings.Contains(scr, strings.SplitN(strings.TrimSpace(want.Prompt), "\n", 2)[0]) {
		t.Fatalf("the transcript shows the prompt, not the command:\n%s", scr)
	}
}

func TestDaemonInitWithExistingFile(t *testing.T) {
	f := newDaemonFixture(t, nil, func(ws, _ string) { writeFile(t, filepath.Join(ws, "AGENTS.md"), "# Existing\n") })
	f.need(daemonlink.GateInitPrompt)
	f.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"Suggested changes follow."}})
	f.command("/init")
	if f.toastText() != "" { // Claude Code 2.1.337 shows no toast
		t.Fatalf("toast %q", f.toastText())
	}
	f.wait("the model's reply", func() bool { return strings.Contains(f.screen(), "Suggested changes follow.") })
}

func TestDaemonOutputStyle(t *testing.T) {
	f := newDaemonFixture(t, nil, func(_, userDir string) {
		writeFile(t, filepath.Join(userDir, "output-styles", "brief.md"), "---\nname: Brief\ndescription: Short answers only\n---\nAnswer in one sentence.\n")
	})
	f.need(daemonlink.GateOutputStyles, daemonlink.GateSessionConfigure)
	current := func() string {
		var l struct {
			Current string `json:"current"`
		}
		f.rpc("output_style.list", nil, &l)
		return l.Current
	}
	// Without an argument: Claude Code's list, kept in the conversation
	// (TOOL-65); no picker.
	f.command("/output-style")
	f.pump()
	if f.topID() != "" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("❯ /output-style", "Output style: default", "Available styles:", "- default (current)", "Proactive", "Concise",
		"Explanatory", "Learning", "- Brief: Short answers only", "Usage: /output-style <style>")
	f.command("/output-style explanatory")
	f.pump()
	f.mustContain("⎿ \u00a0Output style set to Explanatory")
	if got := current(); got != "Explanatory" {
		t.Fatalf("daemon's current style %q", got)
	}
	f.command("/output-style Explanatory")
	f.pump()
	f.mustContain("Output style is already Explanatory")

	// With an argument, in any spelling the daemon accepts.
	f.command("/output-style brief")
	f.pump()
	f.mustContain("❯ /output-style brief", "⎿ \u00a0Output style set to Brief")
	if got := current(); !strings.EqualFold(got, "brief") {
		t.Fatalf("daemon's current style %q", got)
	}
	// The daemon rejects an unknown style; the error is shown and nothing changes.
	f.command("/output-style no-such-style")
	f.pump()
	f.mustContain("❯ /output-style no-such-style", `Unknown output style "no-such-style". Available styles: `)
	if got := current(); !strings.EqualFold(got, "brief") {
		t.Fatalf("style changed to %q after a rejected name", got)
	}
	f.command("/output-style default")
	f.pump()
	f.mustContain("⎿ \u00a0Output style set to default")
	if got := current(); got != "default" && got != "" {
		t.Fatalf("daemon's current style %q after clearing", got)
	}
}

func TestDaemonAddDir(t *testing.T) {
	f := newDaemonFixture(t, nil, nil)
	f.need(daemonlink.GateRoots)
	roots := func() []string {
		var r workspaceRoots
		f.rpc("workspace.roots", nil, &r)
		if r.Primary != f.ws {
			t.Fatalf("primary %q, want %q", r.Primary, f.ws)
		}
		return r.Roots
	}
	extra, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.command("/add-dir " + extra)
	f.pump()
	// Claude Code asks first (TOOL-75); "Yes, for this session".
	if f.topID() != addDirAskID {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.key("enter")
	f.pump()
	if f.topID() != "" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	// Kept in the conversation (local command record), as in Claude Code.
	f.mustContain("❯ /add-dir "+extra, "⎿ \u00a0Added "+extra+" as a working directory for this session")
	if got := roots(); len(got) != 1 || got[0] != extra {
		t.Fatalf("roots %v", got)
	}
	// A relative path resolves against the session's workspace.
	sibling := f.ws + "-lib"
	if err := os.Mkdir(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sibling) })
	f.command("/add-dir ../" + filepath.Base(sibling))
	f.pump()
	f.key("enter")
	f.pump()
	if got := roots(); len(got) != 2 || got[1] != sibling {
		t.Fatalf("roots after the relative path %v (toast %q)", got, f.toastText())
	}
	// A directory inside a root is a no-op, and is reported as one.
	if err := os.Mkdir(filepath.Join(f.ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.command("/add-dir sub")
	f.pump()
	f.mustContain("sub is inside the current working directory")
	// Without a path: Claude Code's dialog (TOOL-66). A missing directory
	// is refused in the dialog; Esc keeps "Did not add a working
	// directory.".
	f.command("/add-dir")
	if f.topID() != "add-dir" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.typeText("/nonexistent/tui4y")
	f.key("enter")
	f.pump()
	f.mustContain("Path /nonexistent/tui4y was not found.")
	f.key("esc")
	f.pump()
	f.mustContain("⎿ \u00a0Did not add a working directory.")
	// With a path, the refusal is kept as the command's output.
	f.command("/add-dir /nonexistent/tui4z")
	f.pump()
	f.mustContain("❯ /add-dir /nonexistent/tui4z", "Path /nonexistent/tui4z was not found.")
	if f.toastText() != "" {
		t.Fatalf("toast %q", f.toastText())
	}
	f.command("/remove-dir " + extra)
	f.mustContain("Removed " + extra)
	if got := roots(); len(got) != 1 || got[0] != sibling {
		t.Fatalf("roots after the removal %v", got)
	}
	f.key("esc")
	f.command("/remove-dir " + extra)
	if !strings.Contains(f.toastText(), "session.remove_dir failed:") {
		t.Fatalf("removing twice: toast %q", f.toastText())
	}
}

func TestDaemonContext(t *testing.T) {
	f := newDaemonFixture(t, nil, func(ws, _ string) { writeFile(t, filepath.Join(ws, "AGENTS.md"), "# Project\n") })
	f.need(daemonlink.GateContext)
	if !f.caps.HasMethod("session.context") {
		t.Skip("sxh-daemon does not serve session.context")
	}
	f.command("/context")
	// Claude Code 2.1.337 records /context inline (display only); a
	// daemon without local_command_display_only gets the pane.
	if !f.caps.Gate(GateLocalCommandDisplayOnly) && f.topID() != "context" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Context usage")
	if f.caps.Gate(daemonlink.GateInstructions) {
		// Collapsed as Claude Code's fullscreen /context: "/context all"
		// lists the files.
		f.mustContain("1 memory file", "/context all to expand")
		f.command("/context all")
		f.mustContain("AGENTS.md")
	}
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc left %q open", f.topID())
	}
}

func TestDaemonResumeListsSessions(t *testing.T) {
	f := newDaemonFixture(t, nil, nil)
	f.need(daemonlink.GateSessionList)
	other, err := f.client.CreateSession(context.Background(), "other-session", f.ws, newIdemKey())
	if err != nil {
		t.Fatal(err)
	}
	// A session nothing was asked in is not listed (Claude Code 2.1.351).
	if _, err := f.client.CreateSession(context.Background(), "empty-session", f.ws, newIdemKey()); err != nil {
		t.Fatal(err)
	}
	if err := f.client.AttachOnly(context.Background(), other.ID, daemonlink.RoleController); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Submit(context.Background(), other.ID, "a prompt of the other session", daemonlink.SubmitOptions{IdempotencyKey: newIdemKey()}); err != nil {
		t.Fatal(err)
	}
	f.command("/resume")
	if f.topID() != "resume" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("other-session")
	if s := f.screen(); strings.Contains(s, "empty-session") {
		t.Fatalf("a session without a prompt is listed:\n%s", s)
	}
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc left %q open", f.topID())
	}
}
