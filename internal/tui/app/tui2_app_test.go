package app

import (
	"errors"
	"github.com/sxh-io/sxh/internal/settings/prefstest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func ok(any) func(map[string]any) (any, error) {
	return func(map[string]any) (any, error) { return map[string]any{}, nil }
}

// toast is the current toast (the footer drops a toast too long to fit
// beside its first segment).
func (f *fixture) toast() string { return f.m.toasts.Current(f.m.now) }

// ---- queue take-back and send now (COMP-29/30) ----

func TestTakeBackDaemonQueuedTurns(t *testing.T) {
	link := newScriptLink("turn_queue")
	link.on("turn.queue.remove", ok(nil))
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	f.turnQueued("q1", "fix a")
	f.turnQueued("q2", "fix b")
	if scr := f.screen(); !strings.Contains(scr, "Press up to edit queued messages") || !strings.Contains(scr, "fix b") {
		t.Fatalf("queued view:\n%s", scr)
	}
	f.key("up")
	if v := f.m.comp.Value(); v != "fix a\nfix b" {
		t.Fatalf("draft after take-back = %q", v)
	}
	calls := link.callsTo("turn.queue.remove")
	if len(calls) != 2 || calls[0].params["turn_id"] != "q1" || calls[1].params["turn_id"] != "q2" {
		t.Fatalf("turn.queue.remove calls = %+v", calls)
	}
	// Up on a non-empty composer is ordinary editing again.
	f.key("up")
	if v := f.m.comp.Value(); v != "fix a\nfix b" {
		t.Fatalf("second up changed the draft: %q", v)
	}
}

func TestTakeBackLocalQueue(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{noConnect: true})
	f.typeText("one")
	f.key("enter")
	f.typeText("two")
	f.key("enter")
	f.key("up")
	if v := f.m.comp.Value(); v != "one\ntwo" || len(f.m.queue) != 0 {
		t.Fatalf("draft %q queue %v", v, f.m.queue)
	}
}

func TestSendNowGatedAndSteer(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	f.turnStarted("t1", "work")
	f.typeText("go left")
	f.key("alt+s")
	if !strings.Contains(f.toast(), "needs daemon support (turn_steer)") || f.m.comp.Value() != "go left" {
		t.Fatalf("ungated send now:\n%s", f.screen())
	}

	link := newScriptLink("turn_queue", "turn_steer")
	link.on("turn.steer", func(p map[string]any) (any, error) {
		return map[string]any{"input_id": "inp-1", "outcome": "pending", "turn_id": p["turn_id"]}, nil
	})
	link.on("turn.queue.remove", ok(nil))
	f = newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	f.turnQueued("q1", "and tests")
	if !strings.Contains(f.screen(), "to send now") {
		t.Fatalf("no send-now hint:\n%s", f.screen())
	}
	f.key("alt+s") // empty draft: the queued prompts go
	calls := link.callsTo("turn.steer")
	if len(calls) != 1 || calls[0].params["input"] != "and tests" || calls[0].params["turn_id"] != "t1" || calls[0].params["idempotency_key"] == "" {
		t.Fatalf("turn.steer = %+v", calls)
	}
	if rm := link.callsTo("turn.queue.remove"); len(rm) != 1 || rm[0].params["turn_id"] != "q1" {
		t.Fatalf("absorbed queued turn not removed: %+v", rm)
	}
	if f.toast() != "sent to the running turn" {
		t.Fatalf("toast %q", f.toast())
	}
	// The input shows as sent until the turn takes it at its next tool
	// round; then it is a user message in the transcript.
	dq := f.ev("turn.cancelled", map[string]any{"turn_id": "q1"}) // the dequeued turn
	dq.Turn = &state.Turn{ID: "q1", SessionID: "ses-1", Input: "and tests", Status: state.TurnCancelled, CreatedAt: f.clock.Now()}
	f.emit(dq, f.ev("turn.steer_accepted", map[string]any{"turn_id": "t1", "input_id": "inp-1", "input": "and tests"}))
	if scr := f.screen(); !strings.Contains(scr, "❯ and tests") || !strings.Contains(scr, "Sent · read after the current step") {
		t.Fatalf("pending steer:\n%s", scr)
	}
	user := f.ev("message.created", map[string]any{"item_id": "it-7", "turn_id": "t1", "type": state.ItemUser})
	user.Item = item("it-7", "t1", state.ItemUser, 7, map[string]any{"text": "and tests", "steered": true, "input_id": "inp-1"})
	f.emit(user, f.ev("turn.steered", map[string]any{"turn_id": "t1", "input_id": "inp-1", "item_id": "it-7"}))
	if scr := f.screen(); strings.Contains(scr, "Sent ·") || strings.Count(scr, "❯ and tests") != 1 {
		t.Fatalf("delivered steer:\n%s", scr)
	}
	f.typeText("/steer faster")
	f.key("enter")
	if calls := link.callsTo("turn.steer"); len(calls) != 2 || calls[1].params["input"] != "faster" {
		t.Fatalf("/steer = %+v", calls)
	}
	// The turn ended first: the daemon queued the input instead.
	link.on("turn.steer", func(map[string]any) (any, error) {
		return map[string]any{"input_id": "inp-3", "outcome": "queued", "queued_turn_id": "q9"}, nil
	})
	f.typeText("one more")
	f.key("alt+s")
	if !strings.Contains(f.toast(), "queued as the next prompt") {
		t.Fatalf("queued outcome toast %q", f.toast())
	}
	// A failed steer puts the text back.
	link.on("turn.steer", func(map[string]any) (any, error) { return nil, errors.New("turn ended") })
	f.typeText("late")
	f.key("alt+s")
	if f.m.comp.Value() != "late" || !strings.Contains(f.toast(), "send now failed") {
		t.Fatalf("failed steer: %q\n%s", f.m.comp.Value(), f.screen())
	}
}

func TestUnqueueAndImagePasteGate(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{noConnect: true})
	f.typeText("one")
	f.key("enter")
	f.typeText("/unqueue")
	f.key("enter")
	if len(f.m.queue) != 0 || !strings.Contains(f.toast(), "removed from the queue: one") {
		t.Fatalf("unqueue: %v\n%s", f.m.queue, f.screen())
	}
	f.key("ctrl+v")
	if !strings.Contains(f.toast(), "image paste needs daemon support (image_input)") {
		t.Fatalf("image paste gate:\n%s", f.screen())
	}
}

// ---- "!" shell (COMP-19) ----

func TestShellRunLiveRowsAndItem(t *testing.T) {
	link := newScriptLink("user_shell")
	f := newFixtureWith(t, fixtureOpts{link: link})
	var mid string
	link.on("session.shell", func(p map[string]any) (any, error) {
		if p["command"] != "ls src" || p["idempotency_key"] == "" {
			t.Errorf("session.shell params %v", p)
		}
		f.emit(f.eph("process.output", map[string]any{"shell_id": "sh1", "command": "ls src", "started": true}))
		f.emit(f.eph("process.output", map[string]any{"shell_id": "sh1", "stream": "stdout", "chunk": "main.go\n"}))
		mid = f.screen()
		return map[string]any{"shell_id": "sh1", "item_id": "it-9", "exit_code": 0, "stdout": "main.go\nutil.go\n"}, nil
	})
	f.typeText("!")
	if !strings.HasPrefix(composerLine(f), "!") {
		t.Fatalf("no shell prompt:\n%s", f.screen())
	}
	f.typeText("ls src")
	f.key("enter")
	if !strings.Contains(mid, "! ls src") || !strings.Contains(mid, "main.go") {
		t.Fatalf("live rows:\n%s", mid)
	}
	ev := f.ev("message.created", map[string]any{"item_id": "it-9", "type": state.ItemUserShell})
	ev.Item = item("it-9", "", state.ItemUserShell, 5, map[string]any{
		"shell_id": "sh1", "command": "ls src", "stdout": "main.go\nutil.go\n", "stderr": "warn\n", "exit_code": 2,
	})
	f.emit(ev)
	scr := f.screen()
	for _, want := range []string{"! ls src", "⎿ \u00a0main.go", "util.go", "warn"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	// Claude Code shows no exit code: a failed command's output is drawn
	// in the error colour instead.
	if strings.Contains(scr, "exit code") {
		t.Fatalf("exit code shown:\n%s", scr)
	}
	if strings.Count(scr, "! ls src") != 1 {
		t.Fatalf("live row left beside the item:\n%s", scr)
	}
}

func TestShellUnavailableAndFailure(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	f.typeText("!")
	if f.m.comp.ShellMode() || !strings.Contains(f.toast(), "user_shell") {
		t.Fatalf("! without user_shell:\n%s", f.screen())
	}
	link := newScriptLink("user_shell")
	link.on("session.shell", func(map[string]any) (any, error) { return nil, errors.New("boom") })
	f = newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("!")
	f.typeText("make")
	f.key("enter")
	if !f.m.comp.ShellMode() || f.m.comp.Value() != "make" || !strings.Contains(f.toast(), "! make failed: boom") {
		t.Fatalf("failure restores the command: %v %q\n%s", f.m.comp.ShellMode(), f.m.comp.Value(), f.screen())
	}
	// Observers have no shell mode.
	o := newFixtureWith(t, fixtureOpts{role: daemonlink.RoleObserver, link: newScriptLink("user_shell")})
	o.typeText("!")
	if o.m.comp.ShellMode() {
		t.Fatal("observer entered shell mode")
	}
}

// ---- "@" mentions (COMP-17/18) ----

func TestMentionsWorkspaceFilesPaging(t *testing.T) {
	link := newScriptLink("workspace_files")
	link.on("workspace.files", func(p map[string]any) (any, error) {
		if p["cursor"] == "c2" {
			return map[string]any{"files": []map[string]any{{"path": "src/z.go", "kind": "file"}}, "total": 3}, nil
		}
		return map[string]any{"files": []map[string]any{
			{"path": "src", "kind": "dir"}, {"path": "src/main.go", "kind": "file"},
		}, "next_cursor": "c2", "truncated": true, "total": 3}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("read @src")
	calls := link.callsTo("workspace.files")
	if len(calls) == 0 || calls[len(calls)-1].params["query"] != "src" || calls[len(calls)-1].params["include_dirs"] != true {
		t.Fatalf("workspace.files calls = %+v", calls)
	}
	scr := f.screen()
	if !strings.Contains(scr, "+ src/main.go") {
		t.Fatalf("menu:\n%s", scr)
	}
	f.key("down") // into the list: no row is selected at first
	f.key("down") // the last loaded row asks for the next page
	if last := link.callsTo("workspace.files"); last[len(last)-1].params["cursor"] != "c2" {
		t.Fatalf("no next page: %+v", last)
	}
	if !strings.Contains(f.screen(), "src/z.go") {
		t.Fatalf("page 2 missing:\n%s", f.screen())
	}
	f.key("enter") // the selected row (Tab would first complete "@src/", the common prefix)
	if v := f.m.comp.Value(); v != "read @src/main.go " {
		t.Fatalf("accept = %q", v)
	}
}

// A directory is accepted with a space after it and the menu closes
// (Claude Code 2.1.336, owner report 2026-12-05): "@docs/cc" Tab
// completes the common prefix "@docs/cc-parity/" and lists the
// directory first, Tab again gives "@docs/cc-parity/ "; Enter on the
// directory row does the same.
func TestMentionsDirectoryAcceptAddsSpace(t *testing.T) {
	link := newScriptLink("workspace_files")
	link.on("workspace.files", func(p map[string]any) (any, error) {
		switch p["query"] {
		case "docs/cc":
			return map[string]any{"files": []map[string]any{
				{"path": "docs/cc-parity", "kind": "dir"}, {"path": "docs/cc-parity/a.md", "kind": "file"},
			}, "total": 2}, nil
		case "docs/cc-parity/":
			// The daemon's fuzzy match does not return the directory itself.
			return map[string]any{"files": []map[string]any{{"path": "docs/cc-parity/a.md", "kind": "file"}}, "total": 1}, nil
		}
		return map[string]any{"files": []map[string]any{}, "total": 0}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("see @docs/cc")
	if !strings.Contains(f.screen(), "+ docs/cc-parity/") {
		t.Fatalf("menu:\n%s", f.screen())
	}
	f.key("tab")
	if v := f.m.comp.Value(); v != "see @docs/cc-parity/" || !f.m.comp.MenuOpen() {
		t.Fatalf("tab 1 = %q open=%v", v, f.m.comp.MenuOpen())
	}
	if scr := f.screen(); !strings.Contains(scr, "  + docs/cc-parity/\n") && !strings.Contains(scr, "  + docs/cc-parity/ ") {
		t.Fatalf("directory row not first:\n%s", scr)
	}
	f.key("tab")
	if v := f.m.comp.Value(); v != "see @docs/cc-parity/ " || f.m.comp.MenuOpen() {
		t.Fatalf("tab 2 = %q open=%v", v, f.m.comp.MenuOpen())
	}
	// Enter on the directory row.
	f.m.comp.SetValue("")
	f.typeText("see @docs/cc")
	f.key("down")
	f.key("enter")
	if v := f.m.comp.Value(); v != "see @docs/cc-parity/ " || f.m.comp.MenuOpen() || len(f.link.CallsTo("turn.submit")) != 0 {
		t.Fatalf("enter = %q open=%v", v, f.m.comp.MenuOpen())
	}
}

func TestMentionsGatedNote(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	f.typeText("@ma")
	if !strings.Contains(f.screen(), "needs daemon support (workspace_files)") {
		t.Fatalf("gated note:\n%s", f.screen())
	}
	f.key("down")
	f.key("enter") // the note row inserts nothing, and Enter does not send
	if f.m.comp.Value() != "@ma" || len(f.link.CallsTo("turn.submit")) != 0 {
		t.Fatalf("value %q", f.m.comp.Value())
	}
}

// ---- custom commands (commands.list/render) ----

func TestCustomCommands(t *testing.T) {
	link := newScriptLink("commands")
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "deploy", "description": "Deploy the app\nmore", "argument_hint": "<env>", "source": ".sxh", "scope": "project", "kind": "command"},
			{"name": "help", "description": "My help", "scope": "user", "kind": "skill"},
		}}, nil
	})
	link.on("commands.render", func(p map[string]any) (any, error) {
		if p["name"] == "help" {
			return map[string]any{"prompt": "MY HELP"}, nil
		}
		if p["name"] != "deploy" || p["arguments"] != "staging" {
			t.Errorf("render params %v", p)
		}
		return map[string]any{"prompt": "Deploy to staging now."}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/dep")
	if scr := f.screen(); !strings.Contains(scr, "/deploy") || !strings.Contains(scr, "Deploy the app") || !strings.Contains(scr, "(project)") {
		t.Fatalf("menu:\n%s", scr)
	}
	f.key("tab")
	f.typeText("staging")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "Deploy to staging now." {
		t.Fatalf("turn.submit = %+v", calls)
	}
	f.m.pending = nil // that turn is over: a command typed while it ran would wait (midturn.go)
	// A user skill named like a built-in command is listed before it,
	// and the typed name runs the skill; the built-in's own row runs
	// the built-in (D346-16, Claude Code 2.1.346 live: captures
	// cc-2.1.346/builtin-vs-skill).
	f.typeText("/help")
	scr := f.screen()
	if i, j := strings.Index(scr, "My help (user)"), strings.Index(scr, "Show help and available commands"); i < 0 || j < i {
		t.Fatalf("menu /help:\n%s", scr)
	}
	f.key("enter") // the first row: the skill
	if calls := f.link.CallsTo("turn.submit"); len(calls) != 2 || calls[1].Args[1] != "MY HELP" {
		t.Fatalf("/help ran the built-in: %+v\n%s", calls, f.screen())
	}
	f.m.pending = nil
	f.typeText("/help")
	f.m.comp.CloseMenu()
	f.key("enter") // typed, no menu: the skill
	if calls := f.link.CallsTo("turn.submit"); len(calls) != 3 || calls[2].Args[1] != "MY HELP" {
		t.Fatalf("typed /help ran the built-in: %+v\n%s", calls, f.screen())
	}
	f.m.pending = nil
	f.typeText("/help")
	f.key("down")
	f.key("enter") // the second row: the built-in
	if calls := f.link.CallsTo("turn.submit"); len(calls) != 3 || f.topID() == "" {
		t.Fatalf("the built-in's row did not open /help: %+v\n%s", calls, f.screen())
	}
	f.key("esc")
	// A render error keeps the command line.
	link.on("commands.render", func(map[string]any) (any, error) { return nil, errors.New("no such env") })
	f.typeText("/deploy prod")
	f.key("enter")
	if f.m.comp.Value() != "/deploy prod" || !strings.Contains(f.toast(), "/deploy failed: no such env") {
		t.Fatalf("render error: %q\n%s", f.m.comp.Value(), f.screen())
	}
	// A template with !`cmd` is sent as text, with a warning.
	link.on("commands.render", func(map[string]any) (any, error) {
		return map[string]any{"prompt": "Status: !`git status`", "shell_expansion": true}, nil
	})
	f.m.comp.SetValue("")
	f.typeText("/deploy")
	f.key("enter")
	if !strings.Contains(f.toast(), "sent as text") {
		t.Fatalf("shell expansion: toast %q", f.toast())
	}
}

// @ agent and MCP mentions come first, from agent.definitions.list and
// mcp.resources (the inserted text is the resource's mention field).
func TestMentionsAgentsAndMCP(t *testing.T) {
	link := newScriptLink("agent_definitions", "mcp_resources")
	link.on("agent.definitions.list", func(map[string]any) (any, error) {
		return map[string]any{"definitions": []map[string]any{{"name": "reviewer", "description": "Reviews diffs"}}}, nil
	})
	link.on("mcp.resources", func(map[string]any) (any, error) {
		return map[string]any{"resources": []map[string]any{
			{"server": "docs", "uri": "file:///readme", "name": "readme", "mention": "@docs:file:///readme"},
		}}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("ask @re")
	scr := f.screen()
	if !strings.Contains(scr, "* reviewer") || !strings.Contains(scr, "docs:file:///readme") || !strings.Contains(scr, "file search needs daemon support") {
		t.Fatalf("menu:\n%s", scr)
	}
	f.key("down") // into the list
	f.key("down") // the MCP resource
	f.key("tab")
	if v := f.m.comp.Value(); v != "ask @docs:file:///readme " {
		t.Fatalf("mcp accept = %q", v)
	}
}

func TestDidYouMean(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	f.typeText("/hlep")
	f.m.comp.CloseMenu()
	f.key("enter")
	if !strings.Contains(f.screen(), "Did you mean /help?") {
		t.Fatalf("no suggestion:\n%s", f.screen())
	}
}

// ---- external editor (COMP-12) ----

func TestExternalEditorDraft(t *testing.T) {
	syncExec(t)
	t.Setenv("VISUAL", `printf 'edited in vi\nline 2' >`)
	f := newFixtureWith(t, fixtureOpts{})
	f.typeText("draft")
	f.key("ctrl+g")
	if v := f.m.comp.Value(); v != "edited in vi\nline 2" {
		t.Fatalf("after editor = %q", v)
	}
	// A failing editor leaves the draft.
	t.Setenv("VISUAL", "false")
	f.key("ctrl+g")
	if v := f.m.comp.Value(); v != "edited in vi\nline 2" || !strings.Contains(f.toast(), "draft is unchanged") {
		t.Fatalf("after failing editor = %q\n%s", v, f.screen())
	}
}

// ---- keybindings.json (KEY-03/04) ----

func TestKeybindingsWarningReloadAndCommand(t *testing.T) {
	syncExec(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "keybindings.json")
	t.Setenv("VISUAL", "true")
	f := newFixtureWith(t, fixtureOpts{opts: func(o *Options) { o.KeysPath = path }})
	f.typeText("/keybindings")
	f.key("enter")
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), `"$schema": "https://www.schemastore.org/claude-code-keybindings.json"`) {
		t.Fatalf("template not created: %v\n%s", err, raw)
	}
	// Without the local_commands feature the outcome is a toast.
	if !strings.Contains(f.toast(), "Created "+path+" with template. Opened in your editor.") {
		t.Fatalf("toast %q", f.toast())
	}
	// A broken binding shows a warning after a focus reload.
	if err := os.WriteFile(path, []byte(`{"bindings": [{"context": "Global", "bindings": {"ctrl+q": "no:such"}}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.send(tea.FocusMsg{})
	scr := f.screen()
	if !strings.Contains(scr, "keybindings.json: 1 problem") {
		t.Fatalf("no warning:\n%s", scr)
	}
	// STANCE-06: /status lists each problem in its System diagnostics,
	// as Claude Code: `Keybindings: <message> · <suggestion>`.
	if got := f.m.keybindingDiagnostics(); len(got) != 1 || !strings.HasPrefix(got[0], `Keybindings: Global "ctrl+q": `) ||
		!strings.Contains(got[0], " · use an action /keybindings lists") {
		t.Fatalf("status diagnostics %q", got)
	}
	// /keybindings opens the file straight away (no problems pane, as
	// Claude Code).
	f.typeText("/keybindings")
	f.key("enter")
	if f.topID() != "" || !strings.Contains(f.toast(), "Opened "+path+" in your editor.") {
		t.Fatalf("after /keybindings (%q):\n%s", f.toast(), f.screen())
	}
	// Fixing the file clears the warning (key-press reload after 2s).
	if err := os.WriteFile(path, []byte(`{"bindings": [{"context": "Global", "bindings": {"ctrl+q": "app:toggleTranscript"}}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.advance(3 * time.Second)
	f.key("a")
	if scr := f.screen(); strings.Contains(scr, "problem") || strings.Contains(scr, "keybindings reloaded") {
		t.Fatalf("after fix:\n%s", scr)
	}
}

// ---- /vim, /color (COMP-27, SESS colour) ----

func TestVimCommandPersistsAndLabels(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	d := withPrefStore(t, f, t.TempDir())
	// Editor mode is set in /config; Claude Code keeps editorMode in the
	// user settings.
	f.typeText("/config editor=vim")
	f.key("enter")
	if !f.m.comp.VimEnabled() || !strings.Contains(f.screen(), "-- INSERT --") {
		t.Fatalf("vim on:\n%s", f.screen())
	}
	if got := prefstest.ReadJSON(t, d.UserFile()); got["editorMode"] != "vim" {
		t.Fatalf("settings.json = %v", got)
	}
	f.key("esc")
	if !strings.Contains(f.screen(), "-- NORMAL --") {
		t.Fatalf("normal label:\n%s", f.screen())
	}
	// editorMode "vim" at start.
	v := newFixtureWith(t, fixtureOpts{opts: func(o *Options) { o.EditorMode = "vim" }})
	if !v.m.comp.VimEnabled() {
		t.Fatal("EditorMode vim not applied")
	}
}

func TestColorCommand(t *testing.T) {
	link := newScriptLink()
	link.on("session.update", func(p map[string]any) (any, error) {
		return map[string]any{"id": "ses-1", "metadata": p["metadata"]}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link, opts: func(o *Options) {
		o.Snapshot.Session.Metadata = map[string]string{"owner": "me"}
	}})
	f.typeText("/color teal")
	f.key("enter")
	if !strings.Contains(f.toast(), `"teal" isn't an available color. Options: red, blue, green, yellow, purple, orange, pink, cyan, default`) || len(link.callsTo("session.update")) != 0 {
		t.Fatalf("bad colour:\n%s", f.screen())
	}
	f.typeText("/color pink")
	f.key("enter")
	calls := link.callsTo("session.update")
	if len(calls) != 1 {
		t.Fatalf("session.update calls %+v", calls)
	}
	md, _ := calls[0].params["metadata"].(map[string]any)
	if md["color"] != "pink" || md["owner"] != "me" {
		t.Fatalf("metadata %v", md)
	}
	if _, set := f.m.sessionColor(); !set || !strings.Contains(f.toast(), "Session color set to: pink") {
		t.Fatalf("after /color:\n%s", f.screen())
	}
	f.typeText("/color default")
	f.key("enter")
	if _, set := f.m.sessionColor(); set {
		t.Fatal("default kept a colour")
	}
}

// ---- Ctrl+Z suspend, Ctrl+C clear and recover (KEY, COMP-08) ----

// Ctrl+Z suspends (bubbletea restores the terminal, stops on SIGTSTP and
// redraws on SIGCONT); undo is Ctrl+_ / Ctrl+/ so Ctrl+Z is free.
func TestCtrlZSuspends(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	f.typeText("draft")
	cmd := f.m.handleKey(keyMsg("ctrl+z"))
	if cmd == nil {
		t.Fatal("ctrl+z returned no command")
	}
	if _, ok := cmd().(tea.SuspendMsg); !ok {
		t.Fatalf("ctrl+z = %T, want tea.SuspendMsg", cmd())
	}
	if f.m.comp.Value() != "draft" {
		t.Fatalf("suspend changed the draft: %q", f.m.comp.Value())
	}
}

// History merges the session's user messages (from any client) with the
// local file (COMP-05).
func TestHistoryIncludesSessionPrompts(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	ev := f.ev("message.created", map[string]any{"item_id": "it-1", "turn_id": "t0", "type": state.ItemUser})
	ev.Item = item("it-1", "t0", state.ItemUser, 1, map[string]any{"text": "sent from another client"})
	f.emit(ev)
	f.key("up")
	if v := f.m.comp.Value(); v != "sent from another client" {
		t.Fatalf("up = %q", v)
	}
}

func TestCtrlCClearsAndUpRecovers(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	f.typeText("long careful prompt")
	f.key("ctrl+c")
	if !f.m.comp.Empty() || f.m.quiting {
		t.Fatalf("ctrl+c: value %q quitting %v", f.m.comp.Value(), f.m.quiting)
	}
	f.key("up")
	if v := f.m.comp.Value(); v != "long careful prompt" {
		t.Fatalf("up after ctrl+c = %q", v)
	}
}

// While turn.queue.remove is on its way the empty composer reads
// "Taking your message back…" (Claude Code 2.1.339); the words leave
// with the answer, when the prompts are in the composer.
func TestTakingBackPlaceholder(t *testing.T) {
	link := newScriptLink("turn_queue")
	link.on("turn.queue.remove", ok(nil))
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	f.turnQueued("q1", "fix a")
	if scr := f.screen(); strings.Contains(scr, "Taking your message back") {
		t.Fatalf("the words before any take-back:\n%s", scr)
	}
	// Up, with the daemon's answer held back.
	_, cmd := f.m.Update(keyMsg("up"))
	if scr := f.screen(); !strings.Contains(scr, "Taking your message back…") || f.m.comp.Value() != "" {
		t.Fatalf("draft %q, screen:\n%s", f.m.comp.Value(), scr)
	}
	if got := f.m.queuePlaceholder(); got != "Taking your message back…" {
		t.Fatalf("placeholder %q", got)
	}
	f.run(cmd, 0) // the answer
	if scr := f.screen(); strings.Contains(scr, "Taking your message back") || f.m.comp.Value() != "fix a" {
		t.Fatalf("after the answer: draft %q, screen:\n%s", f.m.comp.Value(), scr)
	}
}
