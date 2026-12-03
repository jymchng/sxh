package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// liveFixture is a fixture over a real sxh-daemon (daemontest) and a real
// daemonlink client: RPCs go to the daemon, and the session's event
// stream is pumped into the model by pump.
type liveFixture struct {
	*fixture
	d    *daemontest.Daemon
	link *daemonlink.Client
	sid  string
	ws   string
	msgs chan tea.Msg
}

func newLiveFixture(t *testing.T) *liveFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a daemon")
	}
	// A user-scope custom command (project scope needs a trusted workspace).
	userDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(userDir, "commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	greet := "---\ndescription: Greet someone warmly\nargument-hint: <name>\n---\nSay hello to $ARGUMENTS in one line.\n"
	if err := os.WriteFile(filepath.Join(userDir, "commands", "greet.md"), []byte(greet), 0o644); err != nil {
		t.Fatal(err)
	}
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.DefaultEffect = "allow"
		c.Permissions.Rules = nil
		c.Extensions.UserDir = userDir
	}})
	ctx := context.Background()
	ws := filepath.Join(d.Dir, "ws")
	for _, p := range []string{"src/main.go", "src/util.go", "README.md"} {
		if err := os.MkdirAll(filepath.Join(ws, filepath.Dir(p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, p), []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link, err := daemonlink.Dial(ctx, daemonlink.Options{
		Socket: d.Socket, ClientID: "tui2-live", Heartbeat: 200 * time.Millisecond,
		Backoff: func(int) time.Duration { return 100 * time.Millisecond },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "tui2", ws, "tui2-k1")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := link.Attach(ctx, info.ID, daemonlink.RoleController)
	if err != nil {
		t.Fatal(err)
	}
	mentionDebounce = 0
	clock := anim.NewFakeClock(fixedNow)
	m := New(Options{
		Link: link, Caps: caps, Role: daemonlink.RoleController, Snapshot: snap,
		Term:  term.Caps{Glyphs: term.Unicode, Home: "/home/dev"},
		Theme: theme.Default(), Motion: anim.MotionFull, Clock: clock,
		Header:      transcript.Header{Version: "0.1.0", DaemonVersion: "0.1.0", Cwd: "~/ws"},
		HistoryPath: filepath.Join(t.TempDir(), "history.jsonl"), Workspace: ws,
		Version: "0.1.0", Socket: d.Socket,
	})
	m.ticker.Schedule = noTick
	f := &liveFixture{
		fixture: &fixture{t: t, m: m, clock: clock},
		d:       d, link: link, sid: info.ID, ws: ws,
		msgs: make(chan tea.Msg, 4096),
	}
	sctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go func() {
		_ = link.Stream(sctx, info.ID, snap.Cursor, daemonlink.SenderFunc(func(msg tea.Msg) {
			select {
			case f.msgs <- msg:
			case <-sctx.Done():
			}
		}))
	}()
	f.run(m.Init(), 0)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	f.send(daemonlink.ConnMsg{SessionID: info.ID, State: state.ConnConnected})
	return f
}

// pump feeds streamed messages to the model until cond holds.
func (f *liveFixture) pump(what string, cond func() bool) {
	f.t.Helper()
	deadline := time.After(10 * time.Second)
	for !cond() {
		select {
		case msg := <-f.msgs:
			f.send(msg)
		case <-deadline:
			f.t.Fatalf("timeout waiting for %s; screen:\n%s", what, f.screen())
		}
	}
}

func (f *liveFixture) screenHas(s string) func() bool {
	return func() bool { return strings.Contains(f.screen(), s) }
}

// "!" runs session.shell on the real daemon; the user_shell item renders.
func TestLiveShellCommand(t *testing.T) {
	f := newLiveFixture(t)
	if !f.m.gate(string(daemonlink.GateShell)) {
		t.Skip("daemon does not advertise user_shell")
	}
	f.typeText("!")
	if !f.m.comp.ShellMode() {
		t.Fatal("! did not enter shell mode")
	}
	f.typeText("echo tui2-shell-ok; echo oops >&2")
	f.key("enter")
	f.pump("the user_shell item", func() bool {
		for _, it := range f.m.s.Items() {
			if it.Type == state.ItemUserShell {
				return true
			}
		}
		return false
	})
	scr := f.screen()
	for _, want := range []string{"! echo tui2-shell-ok; echo oops >&2", "tui2-shell-ok", "oops"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	if len(f.m.s.LiveShells()) != 0 {
		t.Fatalf("live shell rows left after the item: %+v", f.m.s.LiveShells())
	}
}

// "@" asks workspace.files on the real daemon and lists matches.
func TestLiveMentionFiles(t *testing.T) {
	f := newLiveFixture(t)
	if !f.m.gate(string(daemonlink.GateFileList)) {
		t.Skip("daemon does not advertise workspace_files")
	}
	f.typeText("see @mai")
	menu := strings.Join(f.m.comp.MenuView(80, 6), "\n")
	if !strings.Contains(menu, "src/main.go") {
		t.Fatalf("mention menu:\n%s", menu)
	}
	f.key("enter")
	if got := f.m.comp.Value(); got != "see @src/main.go " {
		t.Fatalf("accepted %q", got)
	}
}

// A prompt sent while a turn runs (a tool sleeps) is queued by the daemon; Up on the empty
// composer takes it back (turn.queue.remove) into the draft.
func TestLiveQueueTakeBack(t *testing.T) {
	f := newLiveFixture(t)
	if !f.m.gate(string(daemonlink.GateTurnQueue)) {
		t.Skip("daemon does not advertise turn_queue")
	}
	f.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "execute_shell", Args: []byte(`{"command":"sleep 4"}`)},
		fake.TextStep{Chunks: []string{"done"}},
		fake.TextStep{Chunks: []string{"second"}},
	)
	f.typeText("first")
	f.key("enter")
	f.pump("the running tool", func() bool { return f.m.s.ActiveTurn() != nil && strings.Contains(f.screen(), "sleep 4") })
	f.typeText("second prompt")
	f.key("enter")
	f.pump("the queued turn", func() bool { return len(f.m.s.QueuedTurns()) == 1 })
	if !strings.Contains(f.screen(), "Press up to edit queued messages") {
		t.Fatalf("no take-back placeholder:\n%s", f.screen())
	}
	f.key("up")
	if got := f.m.comp.Value(); got != "second prompt" {
		t.Fatalf("draft after take-back = %q", got)
	}
	f.pump("the queue to empty", func() bool { return len(f.m.s.QueuedTurns()) == 0 })
	var turns []map[string]any
	if err := f.link.Call(context.Background(), "turn.list", map[string]any{"session_id": f.sid}, &turns); err == nil {
		for _, tr := range turns {
			if tr["status"] == "QUEUED" {
				t.Fatalf("turn still queued on the daemon: %v", tr)
			}
		}
	}
}

// Alt+S while a tool runs sends the draft to the turn now (turn.send_now,
// COMP-30): the draft is queued, the running shell moves to the background
// without stopping, and the prompt lands as a user message of the same
// turn at once.
func TestLiveSendNowMovesShell(t *testing.T) {
	f := newLiveFixture(t)
	if !f.m.gate(string(daemonlink.GateSendNow)) {
		t.Skip("daemon does not advertise turn_send_now")
	}
	f.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "execute_shell", Args: []byte(`{"command":"sleep 30"}`)},
		fake.TextStep{Chunks: []string{"sent-now answer"}},
	)
	f.typeText("first")
	f.key("enter")
	f.pump("the running tool", func() bool { return f.m.s.ActiveTurn() != nil && strings.Contains(f.screen(), "sleep 30") })
	f.typeText("use python 3.12")
	f.key("alt+s")
	if !f.m.comp.Empty() {
		t.Fatalf("send now: draft %q", f.m.comp.Value())
	}
	f.pump("the moved notice", func() bool { return strings.HasPrefix(f.toast(), "Moved 1 running tool call to the background") })
	f.pump("the delivered prompt", func() bool {
		for _, it := range f.m.s.Items() {
			if it.Type == state.ItemUser && strings.Contains(string(it.Content), "use python 3.12") && strings.Contains(string(it.Content), "mid_turn") {
				return true
			}
		}
		return false
	})
	f.pump("the answer", f.screenHas("sent-now answer"))
	if scr := f.screen(); strings.Count(scr, "use python 3.12") != 1 {
		t.Fatalf("after delivery:\n%s", scr)
	}
	var procs struct {
		Processes []map[string]any `json:"processes"`
	}
	if err := f.link.Call(context.Background(), "process.list", map[string]any{"session_id": f.sid}, &procs); err != nil {
		t.Fatal(err)
	}
	for _, p := range procs.Processes {
		if p["call_id"] == "c1" && p["status"] == "running" {
			_ = f.link.Call(context.Background(), "process.stop", map[string]any{"process_id": p["id"], "signal": "KILL"}, nil)
			return
		}
	}
	t.Fatalf("the shell is not running in the background: %+v", procs.Processes)
}

// A custom command from commands.list is in the / menu; submitting it
// renders it (commands.render) and sends the prompt as a turn.
func TestLiveCustomCommand(t *testing.T) {
	f := newLiveFixture(t)
	if !f.m.gate(string(daemonlink.GateCommands)) {
		t.Skip("daemon has no commands.list")
	}
	f.typeText("/gre")
	if scr := f.screen(); !strings.Contains(scr, "/greet") || !strings.Contains(scr, "Greet someone warmly") {
		t.Fatalf("menu:\n%s", scr)
	}
	f.key("tab")
	f.typeText("Ada")
	f.key("enter")
	f.pump("the rendered prompt as a turn", f.screenHas("Say hello to Ada in one line."))
}

// /color stores the colour in the session metadata (session.update).
func TestLiveSessionColor(t *testing.T) {
	f := newLiveFixture(t)
	if !f.m.o.Caps.HasMethod("session.update") {
		t.Skip("daemon has no session.update")
	}
	f.typeText("/color purple")
	f.key("enter")
	if !strings.Contains(f.screen(), "Session color set to: purple") {
		t.Fatalf("no toast:\n%s", f.screen())
	}
	var sess map[string]any
	if err := f.link.Call(context.Background(), "session.get", map[string]any{"session_id": f.sid}, &sess); err != nil {
		t.Fatal(err)
	}
	if s, ok := sess["session"].(map[string]any); ok {
		sess = s
	}
	md, _ := sess["metadata"].(map[string]any)
	if md["color"] != "purple" {
		t.Fatalf("session metadata = %v", sess["metadata"])
	}
}
