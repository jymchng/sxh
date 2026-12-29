package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// Group D commands as Claude Code 2.1.337 (docs/cc-parity/commands-audit.md).

// TestAgentsRemovedText: /agents is hidden in Claude Code 2.1.337 and
// prints where agents live, kept as a local command record.
func TestAgentsRemovedText(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/agents")
	want := "The /agents wizard has been removed.\n\nAsk the model to create or update subagents for you (e.g. \"create a code-reviewer subagent that ...\"),\nor edit the files directly:\n  • .sxh/agents/          (this project)\n  • ~/.sxh/agents/        (all projects)\n\nDocs: https://code.claude.com/docs/en/sub-agents"
	wantRecord(t, f, "agents", "", want, "", false)
	if c, ok := commands.Lookup("agents"); !ok || !c.Hidden {
		t.Fatal("/agents is not hidden")
	}
}

// TestStatuslineIsAPromptCommand: /statusline sends Claude Code
// 2.1.337's prompt as a command turn with the command's allowedTools.
func TestStatuslineIsAPromptCommand(t *testing.T) {
	for args, want := range map[string]string{
		"":                    `Create an Agent with subagent_type "statusline-setup" and the prompt "Configure my statusLine from my shell PS1 configuration"`,
		"show the git branch": `Create an Agent with subagent_type "statusline-setup" and the prompt "show the git branch"`,
	} {
		f := newFixtureWith(t, fixtureOpts{link: newScriptLink(gateCommandInvocation, gateCommandAllowedTools)})
		f.command(strings.TrimSpace("/statusline " + args))
		calls := f.link.CallsTo("turn.submit")
		if len(calls) != 1 {
			t.Fatalf("turn.submit = %+v", calls)
		}
		o, _ := calls[0].Args[2].(daemonlink.SubmitOptions)
		if o.Command == nil || o.Command.Name != "statusline" || o.Command.Prompt != want ||
			strings.Join(o.Command.AllowedTools, ",") != "Agent,Read(~/**),Edit(~/.sxh/settings.json)" {
			t.Fatalf("submit command = %+v", o.Command)
		}
	}
	if got := statuslinePrompt("", true); !strings.HasPrefix(got, "Tell the user: /statusline is unavailable in safe mode.") ||
		!strings.Contains(got, "To set up a status line, restart without --safe-mode, then run /statusline again.\n\nDo not run the statusline-setup agent") {
		t.Fatalf("safe mode prompt %q", got)
	}
}

// planFixture is a daemon with plan mode, plan files, command turns and
// records; plan is plan.get's answer.
func planFixture(t *testing.T, plan map[string]any) *fixture {
	t.Helper()
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, append(append([]string{gateCommandInvocation}, tui3Features...), recFeatures...)...)
	f.link.Respond("session.record_local_command", map[string]any{"item_id": "itm-rec", "deferred": false})
	f.link.Respond("plan.get", plan)
	return f
}

// planModeOnly turns the plan for review off (sxhTui.planSidebar), so
// /plan enters plan mode.
func planModeOnly(f *fixture) { f.m.prefs = f.m.prefs.With(prefs.PlanSidebar, false) }

// OWN-044, S346-09: /plan writes a plan for review without plan mode.
// The model is asked to write the session's plan file, which it may
// write without a prompt; when its turn ends the Start prompt shows the
// plan, and Enter sends "The user has started the plan, so carry on.".
func TestPlanForReview(t *testing.T) {
	f := planFixture(t, map[string]any{"path": "/d/plans/p.md", "content": "", "exists": false})
	withCaps(f, append(append([]string{gateCommandInvocation, gateCommandAllowedTools}, tui3Features...), recFeatures...)...)
	planEntry := func(f *fixture) (desc, hint string) {
		for _, e := range f.m.commandEntries() {
			if e.Name == "plan" {
				return e.Description, e.ArgHint
			}
		}
		return "", ""
	}
	if d, h := planEntry(f); d != PlanReviewDescription || h != PlanReviewHint {
		t.Fatalf("/plan entry %q %q", d, h)
	}
	f.command("/plan add mod()")
	if got := configured(f); len(got) != 0 {
		t.Fatalf("/plan changed the mode: %v", got)
	}
	subs := f.link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[1] != "/plan add mod()" {
		t.Fatalf("submit = %+v", subs)
	}
	o, _ := subs[0].Args[2].(daemonlink.SubmitOptions)
	want := "add mod()\n\n" + PlanReviewPrompt("/d/plans/p.md")
	if o.Command == nil || o.Command.Name != "plan" || o.Command.Prompt != want || o.Command.Notice != PlanReviewNotice ||
		strings.Join(o.Command.AllowedTools, ",") != "Edit(//d/plans/p.md)" {
		t.Fatalf("command %+v", o.Command)
	}
	if !strings.Contains(want, "use the Write tool to put the plan in /d/plans/p.md: a title and about 25 short lines of Markdown") ||
		!strings.HasSuffix(want, "Reply in one sentence, and change nothing else until they tell you to start.") {
		t.Fatalf("prompt %q", want)
	}
	// The turn wrote the plan: the Start prompt.
	f.link.Respond("plan.get", map[string]any{"path": "/d/plans/p.md", "content": "# Add mod()\n\n- write mod\n- test it\n", "exists": true})
	commandTurn(f, "turn-1", "/plan add mod()", "plan", "add mod()", want, "The plan is ready.", 1)
	f.mustContain("Start the plan", "/d/plans/p.md", "# Add mod()", "- write mod", "❯ [ Start ]", "Comment on the plan",
		"enter to start · esc to close")
	// A comment: the field takes the text (j and k too), Esc closes the
	// field only, Enter sends the comment and the edited plan shows the
	// prompt again.
	f.key("down")
	f.key("enter")
	f.mustContain("On the plan: ", "what to change", "enter to send · esc to cancel")
	f.key("esc")
	f.mustContain("Start the plan", "enter to start · esc to close")
	f.key("enter")
	f.typeText("joke tests")
	f.mustContain("On the plan: joke tests")
	f.key("enter")
	f.lacks("Start the plan")
	subs = f.link.CallsTo("turn.submit")
	if len(subs) != 2 || subs[1].Args[1] != PlanCommentPrompt("/d/plans/p.md", "joke tests") {
		t.Fatalf("comment submit = %+v", subs)
	}
	if c := PlanCommentPrompt("/p.md", "x"); !strings.HasPrefix(c, "On the plan: x\n\nSent from the plan sidebar. Read it again first, since the user may have edited it") ||
		!strings.HasSuffix(c, "Don't start the plan unless they say to.") {
		t.Fatalf("comment prompt %q", c)
	}
	f.link.Respond("plan.get", map[string]any{"path": "/d/plans/p.md", "content": "# Add mod()\n\n- write mod\n- joke tests\n", "exists": true})
	commandTurn(f, "turn-2", PlanCommentPrompt("/d/plans/p.md", "joke tests"), "", "", "", "Done.", 10)
	f.mustContain("Start the plan", "- joke tests", "❯ [ Start ]")
	f.key("enter")
	if subs = f.link.CallsTo("turn.submit"); len(subs) != 3 || subs[2].Args[1] != PlanReviewStart {
		t.Fatalf("start submit = %+v", subs)
	}
	f.lacks("Start the plan")

	// Esc closes the prompt and starts nothing; no description asks for
	// the plan alone; a turn that wrote no plan shows no prompt.
	g := planFixture(t, map[string]any{"path": "/d/plans/p.md", "content": "old", "exists": true})
	g.command("/plan")
	subs = g.link.CallsTo("turn.submit")
	if o, _ = subs[0].Args[2].(daemonlink.SubmitOptions); len(subs) != 1 || o.Command == nil || o.Command.Prompt != PlanReviewPrompt("/d/plans/p.md") {
		t.Fatalf("submit = %+v", subs)
	}
	commandTurn(g, "turn-1", "/plan", "plan", "", o.Command.Prompt, "Nothing to plan.", 1)
	g.lacks("Start the plan")
	g.command("/plan again")
	g.link.Respond("plan.get", map[string]any{"path": "/d/plans/p.md", "content": "new plan", "exists": true})
	commandTurn(g, "turn-2", "/plan again", "plan", "again", "x", "Done.", 5)
	g.mustContain("Start the plan", "new plan")
	g.key("esc")
	g.lacks("Start the plan")
	if n := len(g.link.CallsTo("turn.submit")); n != 2 {
		t.Fatalf("esc started the plan (%d submits)", n)
	}

	// The preference off: plan mode, as before.
	h := planFixture(t, map[string]any{"path": "/d/plans/p.md", "content": "", "exists": false})
	planModeOnly(h)
	if d, hint := planEntry(h); d != "Turn on plan mode or view the plan" || hint != "[open|<description>]" {
		t.Fatalf("/plan entry with the preference off %q %q", d, hint)
	}
	h.command("/plan add mod()")
	if got := configured(h); strings.Join(got, ",") != "plan" {
		t.Fatalf("configure = %v", got)
	}
}

// TestPlanCommandAsClaudeCode: /plan's outcomes (Claude Code 2.1.337).
func TestPlanCommandAsClaudeCode(t *testing.T) {
	none := map[string]any{"path": "/d/plans/p.md", "content": "", "exists": false}
	// Off -> on, no plan: "Turned on plan mode".
	f := planFixture(t, none)
	planModeOnly(f)
	f.command("/plan")
	if recordCount(f) != 0 {
		t.Fatal("recorded before plan mode was on")
	}
	f.configChanged("plan")
	wantRecord(t, f, "plan", "", "Turned on plan mode", "", false)
	// Already on, no plan.
	f.command("/plan")
	wantRecord(t, f, "plan", "", "Already in plan mode. No plan written yet.", "", false)

	// A plan: the Current plan panel.
	g := planFixture(t, map[string]any{"path": "/d/plans/p.md", "content": "# Plan\n\nDo it.\n", "exists": true})
	g.configChanged("plan")
	g.m.o.Term.Env = func(k string) (string, bool) {
		if k == "EDITOR" {
			return "vim", true
		}
		return "", false
	}
	g.command("/plan")
	wantRecord(t, g, "plan", "", "Current plan\n/d/plans/p.md\n\n# Plan\n\nDo it.\n\n\"/plan open\" to edit this plan in Vim", "", false)

	// With a description: a command turn whose prompt is the output.
	h := planFixture(t, none)
	planModeOnly(h)
	h.command("/plan add mod()")
	h.configChanged("plan")
	subs := h.link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[1] != "/plan add mod()" {
		t.Fatalf("submit = %+v", subs)
	}
	o, _ := subs[0].Args[2].(daemonlink.SubmitOptions)
	if o.Command == nil || o.Command.Name != "plan" || o.Command.Args != "add mod()" || o.Command.Prompt != "<local-command-stdout>Turned on plan mode</local-command-stdout>" {
		t.Fatalf("command %+v", o.Command)
	}
	// The output shows under the command line, as Claude Code shows it.
	commandTurn(h, "turn-1", "/plan add mod()", "plan", "add mod()", o.Command.Prompt, "Planning now.", 1)
	h.mustContain("❯ /plan add mod()", "⎿ \u00a0Turned on plan mode", "Planning now.")
	h.lacks("local-command-stdout")
	// Right under it, with no empty row between (Claude Code 2.1.358).
	if scr := h.screen(); !regexp.MustCompile(`❯ /plan add mod\(\)[ ]*\n[ ]*⎿`).MatchString(scr) {
		t.Fatalf("the output is not right under the command's line:\n%s", scr)
	}
	k := planFixture(t, none)
	k.configChanged("plan")
	k.command("/plan more")
	if subs = k.link.CallsTo("turn.submit"); len(subs) != 1 {
		t.Fatalf("submit = %+v", subs)
	}
	if o, _ = subs[0].Args[2].(daemonlink.SubmitOptions); o.Command == nil || o.Command.Prompt != "<local-command-stdout>Already in plan mode.</local-command-stdout>" {
		t.Fatalf("command %+v", o.Command)
	}
}

// TestKeybindingsRecords: /keybindings' outcomes are Claude Code
// 2.1.337's records.
func TestKeybindingsRecords(t *testing.T) {
	syncExec(t)
	path := filepath.Join(t.TempDir(), "keybindings.json")
	t.Setenv("VISUAL", "true")
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	feature[keysState](f.m, "keys").path = path
	f.command("/keybindings")
	wantRecord(t, f, "keybindings", "", "Created "+path+" with template. Opened in your editor.", "", false)
	f.command("/keybindings")
	wantRecord(t, f, "keybindings", "", "Opened "+path+" in your editor.", "", false)
	t.Setenv("VISUAL", "false")
	f.command("/keybindings")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if !strings.HasPrefix(p.out(), "Your keybindings are in "+path+". ") {
		t.Fatalf("editor error record %q", p.out())
	}
	feature[keysState](f.m, "keys").path = ""
	f.command("/keybindings")
	wantRecord(t, f, "keybindings", "", "Custom keybindings are turned off in this environment.", "", false)
}

// tsFixture is a fixture whose environment is env, with a temporary home.
func tsFixture(t *testing.T, env map[string]string) (*fixture, string) {
	t.Helper()
	home := t.TempDir()
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.m.o.Term.Home = home
	f.m.o.Term.Env = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	old := tsGOOS
	tsGOOS = "linux"
	t.Cleanup(func() { tsGOOS = old })
	return f, home
}

// TestTerminalSetupAsClaudeCode: Claude Code 2.1.337's /terminal-setup
// texts and installers ("Claude Code" -> "sxh").
func TestTerminalSetupAsClaudeCode(t *testing.T) {
	f, _ := tsFixture(t, map[string]string{"TERM_PROGRAM": "ghostty"})
	f.command("/terminal-setup")
	wantRecord(t, f, "terminal-setup", "", "Shift+Enter is natively supported in Ghostty.\n\nNo configuration needed. Just use Shift+Enter to add newlines.", "", false)
	if d := terminalSetupDescription(f.m.tsEnv()); d != "Check terminal setup (Shift+Enter already works in Ghostty)" {
		t.Fatalf("description %q", d)
	}

	f, _ = tsFixture(t, map[string]string{"TERM_PROGRAM": "tmux", "TERM": "tmux-256color"})
	f.command("/terminal-setup")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	for _, want := range []string{
		"Terminal setup can't run from tmux.\n\nThis command sets up Shift+Enter for multi-line prompts.\nYou can already use backslash (\\\\) + return to add newlines.\n\nTo set up the shortcut (optional):\n1. Exit tmux/screen temporarily\n2. Run /terminal-setup directly in one of these terminals:\n   • IDE: VSCode, Cursor, Devin Desktop, Zed\n   • Other: Alacritty\n3. Return to tmux/screen - settings will persist\n\niTerm2, WezTerm, Ghostty, Kitty, Warp, and Windows Terminal support Shift+Enter natively.",
		"\n\nInside tmux, Shift+Enter also needs these lines in ~/.tmux.conf:\n  set -s extended-keys on\n  set -as terminal-features 'xterm*:extkeys'\nThen run tmux source-file ~/.tmux.conf, detach and reattach, and restart sxh.",
	} {
		if !strings.Contains(p.out(), want) {
			t.Fatalf("tmux text lacks %q:\n%s", want, p.out())
		}
	}

	f, _ = tsFixture(t, map[string]string{"WT_SESSION": "x"})
	f.command("/terminal-setup")
	lastParams(t, f.link, "session.record_local_command", &p)
	if !strings.HasPrefix(p.out(), "Shift+Enter needs Windows Terminal 1.25 or later, and this looks like an older version.") {
		t.Fatalf("old Windows Terminal: %q", p.out())
	}

	// VS Code: key binding, scroll sensitivity, GPU acceleration.
	f, home := tsFixture(t, map[string]string{"TERM_PROGRAM": "vscode"})
	if d := terminalSetupDescription(f.m.tsEnv()); d != "Set up Shift+Enter for newlines and faster scrolling, and turn off GPU acceleration to prevent garbled text" {
		t.Fatalf("description %q", d)
	}
	user := filepath.Join(home, ".config", "Code", "User")
	if err := os.MkdirAll(user, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(user, "settings.json"), []byte("{\n    // mine\n    \"editor.fontSize\": 14\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.command("/terminal-setup")
	kb, sp := filepath.Join(user, "keybindings.json"), filepath.Join(user, "settings.json")
	wantRecord(t, f, "terminal-setup", "", "Installed VSCode terminal Shift+Enter key binding\nSee "+kb+"\n"+
		"Set VSCode terminal scroll sensitivity to 3\nSee "+sp+"\n"+
		"Turned off VSCode GPU acceleration to fix garbled text\nReload the VSCode window to apply. Undo: set \"terminal.integrated.gpuAcceleration\" back to \"auto\".\nSee "+sp+"\n", "", false)
	var binds []map[string]any
	raw, _ := os.ReadFile(kb)
	if err := json.Unmarshal(raw, &binds); err != nil || len(binds) != 1 || binds[0]["key"] != "shift+enter" {
		t.Fatalf("keybindings.json %v %s", err, raw)
	}
	raw, _ = os.ReadFile(sp)
	if !strings.Contains(string(raw), "// mine") || !strings.Contains(string(raw), `"terminal.integrated.mouseWheelScrollSensitivity": 3`) ||
		!strings.Contains(string(raw), `"terminal.integrated.gpuAcceleration": "off"`) {
		t.Fatalf("settings.json:\n%s", raw)
	}
	if baks, _ := filepath.Glob(sp + ".*.bak"); len(baks) != 2 {
		t.Fatalf("settings backups %v", baks)
	}
	f.command("/terminal-setup")
	wantRecord(t, f, "terminal-setup", "", "VSCode terminal Shift+Enter key binding already configured\nSee "+kb+"\n"+
		"VSCode terminal.integrated.mouseWheelScrollSensitivity already set; leaving as-is\nSee "+sp+"\n"+
		"VSCode GPU acceleration already off; leaving as-is\nSee "+sp+"\n", "", false)

	// Alacritty and Zed.
	f, home = tsFixture(t, map[string]string{"TERM": "alacritty"})
	f.command("/terminal-setup")
	at := filepath.Join(home, ".config", "alacritty", "alacritty.toml")
	wantRecord(t, f, "terminal-setup", "", "Installed Alacritty Shift+Enter key binding\nRestart Alacritty if Shift+Enter doesn't work yet\nSee "+at+"\n", "", false)
	if raw, _ := os.ReadFile(at); !strings.Contains(string(raw), "[[keyboard.bindings]]\nkey = \"Return\"\nmods = \"Shift\"\nchars = \"\\u001B\\r\"\n") {
		t.Fatalf("alacritty.toml:\n%s", raw)
	}
	f, home = tsFixture(t, map[string]string{"TERM_PROGRAM": "zed"})
	zk := filepath.Join(home, ".config", "zed", "keymap.json")
	if err := os.MkdirAll(filepath.Dir(zk), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zk, []byte("[\n  // mine\n  { \"context\": \"Editor\", \"bindings\": { \"ctrl-k\": \"editor::Cut\" } }\n]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.command("/terminal-setup")
	wantRecord(t, f, "terminal-setup", "", "Installed Zed Shift+Enter key binding\nSee "+zk+"\n", "", false)
	f.command("/terminal-setup")
	wantRecord(t, f, "terminal-setup", "", "Zed Shift+Enter key binding already configured\nSee "+zk+"\n", "", false)
}

// renameFixture: a daemon with records, meta, name generation and
// unique names.
func renameFixture(t *testing.T, prep func(l *daemonlink.FakeLink)) *fixture {
	return newTUI4Fixture(t, withRecords(prep), "session_list", "session_rename", "local_commands", "local_command_display",
		"local_command_meta", "session_generate_name", "session_name_unique")
}

// TestRenameAsClaudeCode: Claude Code 2.1.337's /rename (u4s, jxc).
func TestRenameAsClaudeCode(t *testing.T) {
	f := renameFixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.update", map[string]any{"id": "ses-1", "name": "calc fix"})
	})
	f.command("/rename calc fix")
	var up struct {
		Name   string `json:"name"`
		Unique bool   `json:"unique"`
	}
	lastParams(t, f.link, "session.update", &up)
	if up.Name != "calc fix" || !up.Unique {
		t.Fatalf("update %+v", up)
	}
	wantRecord(t, f, "rename", "calc fix", "Session renamed to: calc fix", "system", false)
	var rec struct {
		Meta []string `json:"meta"`
	}
	lastParams(t, f.link, "session.record_local_command", &rec)
	if len(rec.Meta) != 1 || rec.Meta[0] != `The user named this session "calc fix". This may indicate the session's focus or intent.` {
		t.Fatalf("meta %q", rec.Meta)
	}
	if f.m.s.Info().Name != "calc fix" {
		t.Fatalf("mirror %q", f.m.s.Info().Name)
	}

	// Held by another live session: the daemon gave a suffixed name.
	f = renameFixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.update", map[string]any{"id": "ses-1", "name": "calc-brave-otter"})
	})
	f.command("/rename calc")
	wantRecord(t, f, "rename", "calc", `Session renamed to: calc-brave-otter ("calc" is held by another live session on this machine)`, "system", false)
	lastParams(t, f.link, "session.record_local_command", &rec)
	if len(rec.Meta) != 1 || rec.Meta[0] != `The user asked to name this session "calc"; another live session on this machine already holds that name, so this session is "calc-brave-otter". The requested name may indicate the session's focus or intent.` {
		t.Fatalf("meta %q", rec.Meta)
	}

	// Invisible characters only (the composer drops most of them, so
	// the command is run directly).
	f = renameFixture(t, nil)
	f.send(later(func(m *Model) tea.Cmd { return m.renameCommand("\u200b\u2060") }))
	wantRecord(t, f, "rename", "\u200b\u2060", "That name is empty once invisible characters are removed. Usage: /rename <name>", "system", false)
	if len(f.link.CallsTo("session.update")) != 0 {
		t.Fatal("renamed")
	}

	// No name: generated (no meta), or none yet.
	f = renameFixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.generate_name", map[string]any{"name": "fix-calc-add"})
		l.Respond("session.update", map[string]any{"id": "ses-1", "name": "fix-calc-add"})
	})
	f.command("/rename")
	wantRecord(t, f, "rename", "", "Session renamed to: fix-calc-add", "system", false)
	rec.Meta = nil
	lastParams(t, f.link, "session.record_local_command", &rec)
	if len(rec.Meta) != 0 {
		t.Fatalf("generated name has meta %q", rec.Meta)
	}
	f = renameFixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.generate_name", map[string]any{"name": ""})
	})
	f.command("/rename")
	wantRecord(t, f, "rename", "", "Couldn't generate a name: no conversation yet. Usage: /rename <name>", "system", false)
}

func TestCleanSessionName(t *testing.T) {
	for in, want := range map[string]string{
		"  a\tb  ":               "a b",
		"x​y":                    "x y",
		"​":                      "",
		"日‍本":                    "日‍本",
		strings.Repeat("a", 250): strings.Repeat("a", 200),
	} {
		if got := cleanSessionName(in); got != want {
			t.Errorf("cleanSessionName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := escapeMetaName("a<b>&\x01"); got != "a&lt;b&gt;&amp;&#1;" {
		t.Fatalf("escape %q", got)
	}
}

// TestResumeAsClaudeCode: Claude Code 2.1.337's /resume texts.
func TestResumeAsClaudeCode(t *testing.T) {
	two := func(l *daemonlink.FakeLink) {
		ws := "/home/dev/src/calc"
		l.Respond("session.list", map[string]any{"sessions": []map[string]any{
			{"id": "ses-1", "name": "calc-mod", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow},
			{"id": "ses-2", "name": "twin", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-time.Hour)},
			{"id": "ses-3", "name": "twin", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-2 * time.Hour)},
			{"id": "ses-4", "name": "twin fork", "workspace_path": ws, "status": "ACTIVE", "kind": "fork", "parent_session_id": "ses-2", "updated_at": fixedNow.Add(-3 * time.Hour)},
			{"id": "ses-5", "name": "gone", "workspace_path": ws, "status": "ARCHIVED", "updated_at": fixedNow.Add(-4 * time.Hour)},
		}})
		l.Respond("session.archive", map[string]any{"id": "ses-2", "status": "ARCHIVED"})
	}
	f := renameFixture(t, two)
	f.command("/resume twin")
	wantRecord(t, f, "resume", "twin", "Found 2 sessions matching twin. Run /resume to pick one.", "", false)
	f.command("/resume calc-mod") // the current session: nothing
	if n := recordCount(f); n != 1 {
		t.Fatalf("records %d", n)
	}

	// The picker: hints, forks, archived sessions.
	f = renameFixture(t, two)
	f.send(tea.WindowSizeMsg{Width: 200, Height: 40})
	f.command("/resume")
	// Claude Code 2.1.341: no ctrl+w without worktree sessions.
	f.mustContain("space to preview · enter to resume · ctrl+a to show all projects", "ctrl+r to rename",
		"ctrl+s to show archived", "esc to close")
	if strings.Contains(f.screen(), "ctrl+w") {
		t.Fatalf("ctrl+w without worktrees:\n%s", f.screen())
	}
	if strings.Contains(f.screen(), "gone") {
		t.Fatalf("archived shown:\n%s", f.screen())
	}
	// A fork has a row of its own (Claude Code 2.1.358, live: a session
	// branched twice, and one forked with --fork-session, list flat, with
	// no key to expand). ses-2 leads: the current session is not listed.
	f.mustContain("twin fork", "ctrl+e to archive")
	if strings.Contains(f.screen(), "to expand") {
		t.Fatalf("a fork group:\n%s", f.screen())
	}
	f.key("ctrl+s")
	f.mustContain("gone", "ctrl+s to hide archived")
	f.key("ctrl+s")
	f.key("ctrl+e")
	var ar struct {
		SessionID string `json:"session_id"`
	}
	lastParams(t, f.link, "session.archive", &ar)
	if ar.SessionID != "ses-2" {
		t.Fatalf("archived %q", ar.SessionID)
	}
	f.key("ctrl+r")
	f.mustContain("New session name: ", "esc to cancel")
	f.key("esc")
	f.key("esc")
	wantRecord(t, f, "resume", "", "Resume cancelled", "system", false)

	// The list fails to load.
	g := renameFixture(t, nil) // no session.list: the call fails
	g.command("/resume")
	wantRecord(t, g, "resume", "", "Couldn't load sessions. Run /resume to try again", "", false)
	if g.topID() != "" {
		t.Fatalf("top %q", g.topID())
	}
}
