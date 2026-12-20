package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Slash command outcomes kept in the conversation as Claude Code 2.1.336
// keeps them (docs/cc-parity/local-command-records.md): each command is
// checked with the local_commands feature (a record, with its display)
// and without it (the old toast or notice).

// recFeatures are the record features of a current daemon.
var recFeatures = []string{"local_commands", "local_command_display"}

type recParams struct {
	Command string  `json:"command"`
	Args    string  `json:"args"`
	Stdout  *string `json:"stdout"`
	Stderr  *string `json:"stderr"`
	Display string  `json:"display"`
}

func (p recParams) out() string {
	switch {
	case p.Stdout != nil:
		return *p.Stdout
	case p.Stderr != nil:
		return *p.Stderr
	}
	return "<none>"
}

// withRecords scripts prep and accepts records.
func withRecords(prep func(l *daemonlink.FakeLink)) func(l *daemonlink.FakeLink) {
	return func(l *daemonlink.FakeLink) {
		if prep != nil {
			prep(l)
		}
		l.Respond("session.record_local_command", map[string]any{"item_id": "itm-rec", "deferred": false})
	}
}

func recordCount(f *fixture) int { return len(f.link.CallsTo("session.record_local_command")) }

// wantRecord checks the last record.
func wantRecord(t *testing.T, f *fixture, command, args, out, display string, stderr bool) {
	t.Helper()
	var p recParams
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Command != command || p.Args != args || p.out() != out || p.Display != display || (p.Stderr != nil) != stderr {
		t.Fatalf("record %s %q %q (display %q, stderr %v); want %s %q %q (display %q, stderr %v)",
			p.Command, p.Args, p.out(), p.Display, p.Stderr != nil, command, args, out, display, stderr)
	}
}

func TestThemeRecords(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/theme")
	f.key("3")
	wantRecord(t, f, "theme", "", "Theme set to light", "", false)
	f.mustContain("❯ /theme", "⎿ \u00a0Theme set to light")
	// The ANSI theme's value is dark-ansi.
	f.command("/theme")
	f.key("6")
	wantRecord(t, f, "theme", "", "Theme set to dark-ansi", "", false)
	// Esc is Claude Code's "Theme picker dismissed", dropped in
	// fullscreen: nothing is kept.
	n := recordCount(f)
	f.command("/theme")
	f.key("down")
	f.key("esc")
	if recordCount(f) != n {
		t.Fatal("Esc recorded")
	}

	g := cfgFixture(t, nil, nil)
	g.command("/theme")
	g.key("3")
	if !strings.Contains(g.toastText(), "Theme set to") || recordCount(g) != 0 {
		t.Fatalf("toast %q records %d", g.toastText(), recordCount(g))
	}
}

func TestModelRecords(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(scriptModels), append([]string{"model_switch", "turn_effort"}, recFeatures...)...)
	f.command("/model claude-opus-5-5")
	wantRecord(t, f, "model", "claude-opus-5-5", "Set model to `Opus 5.5` and saved as your default for new sessions", "", false)
	f.command("/model")
	f.key("esc")
	wantRecord(t, f, "model", "", "Kept model as `gpt-6-luna`", "system", false)

	// Alt+P's picker is not /model: its close is a toast.
	n := recordCount(f)
	f.key("alt+p")
	if f.topID() == "model" {
		f.key("esc")
		if recordCount(f) != n || f.toastText() == "" {
			t.Fatalf("alt+p close recorded (%d) toast %q", recordCount(f)-n, f.toastText())
		}
	}

	g := modelFixture(t)
	g.command("/model claude-opus-5-5")
	if g.toastText() != "Set model to Opus 5.5 for this session only" || recordCount(g) != 0 {
		t.Fatalf("toast %q", g.toastText())
	}
}

func TestMCPRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptMCP), append([]string{"mcp"}, recFeatures...)...)
	f.command("/mcp disable test")
	wantRecord(t, f, "mcp", "disable test", `Turned off MCP server "test"`, "", false)
	f.command("/mcp reconnect github")
	wantRecord(t, f, "mcp", "reconnect github", "Reconnected to github", "", false)
	// Unknown arguments open the panel; closing it keeps nothing ("MCP
	// dialog dismissed" is dropped in fullscreen).
	n := recordCount(f)
	f.command("/mcp frobnicate x")
	if f.topID() != "mcp" {
		t.Fatalf("top %q", f.topID())
	}
	f.key("esc")
	f.command("/mcp")
	f.key("esc")
	if recordCount(f) != n {
		t.Fatal("closing /mcp recorded")
	}
}

func TestPluginRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(policyPlugins), append([]string{"plugins"}, recFeatures...)...)
	f.command("/plugin")
	if f.topID() != "plugin" {
		t.Fatalf("top %q", f.topID())
	}
	f.key("esc")
	// "❯ /plugin" with no output ("(no content)" for the model).
	wantRecord(t, f, "plugin", "", "", "", false)
	// Unknown arguments open the dialog, as Claude Code's menu.
	f.command("/plugin frob")
	if f.topID() != "plugin" {
		t.Fatalf("top %q", f.topID())
	}
	f.key("esc")
	wantRecord(t, f, "plugin", "frob", "", "", false)
	f.command("/plugin disable nosuch")
	wantRecord(t, f, "plugin", "disable nosuch", `Plugin "nosuch" isn't installed in this project`, "", false)

	g := newTUI4Fixture(t, policyPlugins, "plugins")
	g.command("/plugin disable nosuch")
	if !strings.Contains(g.toastText()+g.screen(), `Plugin "nosuch" isn't installed in this project`) {
		t.Fatalf("toast %q", g.toastText())
	}
	g.command("/plugin")
	g.key("esc")
	if recordCount(g) != 0 {
		t.Fatal("recorded without the feature")
	}
}

func TestConfigRecords(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/config motion=reduced")
	wantRecord(t, f, "config", "motion=reduced", "Set Motion to reduced", "system", false)
	// Claude Code: "x isn't a /config setting…" is a system record.
	f.command("/config nope=1")
	var p recParams
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Display != "system" || p.out() != "nope isn't a /config setting. Run /config to see what's available." {
		t.Fatalf("record %+v %q", p, p.out())
	}
	// The dialog closed untouched keeps nothing.
	n := recordCount(f)
	f.command("/config")
	f.key("esc") // the empty search line: to the list (Claude Code 2.1.346)
	f.key("esc")
	if recordCount(f) != n {
		t.Fatal("an untouched /config recorded")
	}
	// Settings changed in it are kept together when it closes.
	f.command("/config")
	f.key("down")
	f.key("space")
	f.key("esc")
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Command != "config" || p.Args != "" || p.out() != "Set Auto-compact to **off**" || p.Display != "" {
		t.Fatalf("dialog record %+v %q", p, p.out())
	}

	g := plainCfg(t)
	g.command("/config motion=reduced")
	if g.toastText() != "Set Motion to reduced" {
		t.Fatalf("toast %q", g.toastText())
	}
}

func TestResumeRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptSessions), append([]string{"session_list", "session_rename", "fork"}, recFeatures...)...)
	f.command("/resume")
	f.key("esc")
	wantRecord(t, f, "resume", "", "Resume cancelled", "system", false)
	f.command("/resume zzzz-nomatch")
	wantRecord(t, f, "resume", "zzzz-nomatch", "Session zzzz-nomatch was not found.", "", false)

	g := resumeFixture(t)
	g.command("/resume zzzz-nomatch")
	g.mustContain("Session zzzz-nomatch was not found.")
	if recordCount(g) != 0 {
		t.Fatalf("records %d", recordCount(g))
	}
}

func TestSkillsAndMemoryRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptSkills), append([]string{"skills", "custom_commands", "extensions_reload"}, recFeatures...)...)
	f.command("/skills")
	f.key("esc")
	// Claude Code 2.1.341 (live): closed unchanged, /skills leaves
	// nothing (no record, no notice).
	if n := recordCount(f); n != 0 || strings.Contains(f.screen(), "No changes") {
		t.Fatalf("records %d:\n%s", n, f.screen())
	}

	localFiles(t, "/home/dev/", "/var/lib/sxh/memory/")
	m := newTUI4Fixture(t, withRecords(scriptMemory), append([]string{"instructions", "memory"}, recFeatures...)...)
	m.command("/memory")
	if m.topID() != "memory" {
		t.Fatalf("top %q", m.topID())
	}
	m.key("esc")
	for m.topID() == "memory" {
		m.key("esc")
	}
	wantRecord(t, m, "memory", "", "Closed memory", "system", false)

	g := skillsFixture(t)
	g.command("/skills")
	g.key("esc")
	if recordCount(g) != 0 {
		t.Fatal("recorded without the feature")
	}
}

func TestFeedbackAndCdRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.cwd.set", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Code: -32602, Message: "Couldn't find a directory at /nope."}
		})
	}), recFeatures...)
	f.command("/feedback")
	f.key("esc")
	wantRecord(t, f, "feedback", "", "Feedback cancelled", "system", false)
	f.command("/cd")
	var p recParams
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Command != "cd" || !strings.HasPrefix(p.out(), "Usage: /cd <path>") {
		t.Fatalf("record %+v %q", p, p.out())
	}
	wantRecord(t, f, "cd", "", "Usage: /cd <path>", "", false)
	f.command("/cd /nope")
	wantRecord(t, f, "cd", "/nope", "Couldn't find a directory at /nope.", "", false)
	// TOOL-69: a move is the system record "Moved to x"; the same
	// directory is "Already in x." (Claude Code 2.1.336).
	f.link.Handle("session.cwd.set", func(p any) (any, error) {
		path := p.(map[string]any)["path"].(string)
		return map[string]any{"session_id": "ses-1", "cwd": path, "primary": "/w", "changed": path != "/w"}, nil
	})
	f.command("/cd /w/sub")
	wantRecord(t, f, "cd", "/w/sub", "Moved to /w/sub", "system", false)
	f.command("/cd /w")
	wantRecord(t, f, "cd", "/w", "Already in /w.", "", false)

	g := newTUI4Fixture(t, nil)
	g.command("/cd")
	if !strings.Contains(g.toastText(), "Usage: /cd") {
		t.Fatalf("toast %q", g.toastText())
	}
}

func TestCompactRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.compact", map[string]any{"id": "turn-c1", "session_id": "ses-1", "status": "RUNNING"})
	}), append([]string{"compaction"}, recFeatures...)...)
	f.command("/compact keep the tests")
	if recordCount(f) != 0 {
		t.Fatal("recorded before the compaction ended")
	}
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "turn-c1"}))
	wantRecord(t, f, "compact", "keep the tests", compactedText, "", false)
	// Claude Code 2.1.341 (live): no notice beside the record.
	if f.toastText() != "" {
		t.Fatalf("toast %q", f.toastText())
	}
	// Another turn's end is not the compaction's.
	n := recordCount(f)
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "turn-c1"}))
	if recordCount(f) != n {
		t.Fatal("recorded twice")
	}
	// A refusal is the command's stderr.
	f.link.Handle("session.compact", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Code: daemonlink.CodeConflict, Message: "nothing_to_compact"}
	})
	f.command("/compact")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if o := p.out(); (o != "No messages to compact" && o != "Not enough messages to compact.") || p.Stderr == nil {
		t.Fatalf("refusal %q", o)
	}

	g := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("session.compact", func(any) (any, error) { return nil, errors.New("boom") })
	}, "compaction")
	g.command("/compact")
	if !strings.Contains(g.toastText(), "Error during compaction: boom") {
		t.Fatalf("toast %q", g.toastText())
	}
}

// A daemon without local_command_display gets system records as user
// records (the field is left out).
func TestSystemRecordWithoutDisplayFeature(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptSessions), "session_list", "local_commands")
	f.command("/resume")
	f.key("esc")
	wantRecord(t, f, "resume", "", "Resume cancelled", "", false)
}

func TestBranchAndStatuslineRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptSessions), append([]string{"session_list", "session_rename", "fork"}, recFeatures...)...)
	conversation(f, 1)
	f.link.Respond("session.fork", map[string]any{"id": "ses-fork", "name": "trybranch", "workspace_path": "/home/dev/src/calc", "status": "ACTIVE"})
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-fork", Name: "trybranch", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.command("/branch trybranch")
	// Kept in the new session, as a system record.
	var p struct {
		SessionID string `json:"session_id"`
		recParams
	}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.SessionID != "ses-fork" || p.Command != "branch" || p.Args != "trybranch" || p.Display != "system" ||
		!strings.HasPrefix(p.out(), `Branched session "trybranch". You're now in the new one (ses-fork).`) {
		t.Fatalf("record %+v %q", p, p.out())
	}
}

// TOOL-65: /output-style without an argument prints Claude Code's list;
// an unknown style and the current one are refused as Claude Code does.
func TestOutputStyleRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("output_style.list", map[string]any{
			"styles": []map[string]any{
				{"name": "default", "description": "The standard sxh voice", "source": "builtin"},
				{"name": "explanatory", "description": "Explains its choices", "source": "builtin"},
			},
			"current": "explanatory",
		})
		l.Respond("session.configure", map[string]any{})
	}), append([]string{"output_styles"}, recFeatures...)...)
	f.command("/output-style")
	if f.topID() != "" {
		t.Fatalf("a picker opened: %q", f.topID())
	}
	wantRecord(t, f, "output-style", "", "Output style: explanatory\n\nAvailable styles:\n- default: The standard sxh voice\n"+
		"- explanatory (current): Explains its choices\n\nUsage: /output-style <style>", "", false)
	f.command("/output-style nope")
	wantRecord(t, f, "output-style", "nope", `Unknown output style "nope". Available styles: default, explanatory`, "", false)
	f.command("/output-style Explanatory")
	wantRecord(t, f, "output-style", "Explanatory", "Output style is already explanatory", "", false)
	if n := len(f.link.CallsTo("session.configure")); n != 0 {
		t.Fatalf("configure sent %d times for a refused or current style", n)
	}
	f.command("/output-style default")
	wantRecord(t, f, "output-style", "default", "Output style set to default", "", false)
	// The help and list words print the listing (Claude Code 2.1.337).
	listing := "Output style: explanatory\n\nAvailable styles:\n- default: The standard sxh voice\n" +
		"- explanatory (current): Explains its choices\n\nUsage: /output-style <style>"
	for _, w := range []string{"help", "--help", "list", "current", "?"} {
		f.command("/output-style " + w)
		wantRecord(t, f, "output-style", w, listing, "", false)
	}
	f.link.ConfigureErr = &daemonlink.RPCError{Method: "session.configure", Code: -32602, Message: "invalid params", Data: "disk full"}
	f.command("/output-style default")
	wantRecord(t, f, "output-style", "default", "Couldn't save output style: disk full", "", false)
}

// TOOL-66: /add-dir without a path opens Claude Code's dialog; Esc keeps
// "Did not add a working directory.", a refusal stays in the dialog, and
// an addition is kept as Claude Code words it.
func TestAddDirDialogRecords(t *testing.T) {
	loaded := false
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.add_dir", func(p any) (any, error) {
			path := p.(map[string]any)["path"].(string)
			roots := map[string]any{"primary": "/home/dev/src/calc", "roots": []string{"/home/dev/src/shared"}}
			switch {
			case path == "/home/dev/src/calc/sub" && p.(map[string]any)["check"] != true:
				roots["inside"], roots["loads"], roots["included"] = path, []string{"skills", "agents"}, loaded
				loaded = true
				return roots, nil
			case path == "/nope":
				return nil, &daemonlink.RPCError{Code: -32602, Message: "Path /nope was not found."}
			case strings.HasPrefix(path, "/home/dev/src/calc"), strings.HasPrefix(path, "/home/dev/src/shared"):
				return roots, nil
			}
			roots["added"] = path
			return roots, nil
		})
	}), append([]string{"workspace_roots"}, recFeatures...)...)
	f.command("/add-dir")
	if f.topID() != "add-dir" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Add directory to workspace", "Directory path", "../other-project", "sxh will be able to read files in this directory and make edits when auto-acce")
	f.key("esc")
	wantRecord(t, f, "add-dir", "", "Did not add a working directory.", "", false)
	if len(f.link.CallsTo("workspace.roots")) != 0 {
		t.Fatal("/add-dir listed the roots")
	}

	f.command("/add-dir")
	f.key("enter") // an empty field
	f.mustContain("Give a directory path.")
	if f.topID() != "add-dir" || recordCount(f) != 1 {
		t.Fatalf("an empty path closed the dialog: top %q", f.topID())
	}
	f.typeText("/nope")
	f.key("enter")
	if f.topID() != "add-dir" || recordCount(f) != 1 {
		t.Fatalf("a refusal closed the dialog: top %q, records %d", f.topID(), recordCount(f))
	}
	f.mustContain("Path /nope was not found.")
	for range "/nope" {
		f.key("backspace")
	}
	f.typeText("~/src/calc")
	f.key("enter") // the primary root: kept in the dialog too
	f.mustContain("~/src/calc is already the current working directory.")
	if f.topID() != "add-dir" {
		t.Fatalf("an exact match closed the dialog: top %q", f.topID())
	}
	for range "~/src/calc" {
		f.key("backspace")
	}
	f.typeText("~/src/lib")
	f.key("enter")
	if f.topID() != "" {
		t.Fatalf("top %q after adding", f.topID())
	}
	wantRecord(t, f, "add-dir", "", "Added ~/src/lib as a working directory for this session · /permissions to manage", "", false)

	// A directory inside the original working directory: Claude Code's
	// text for it, the dialog closes; one inside an additional directory
	// stays in the field.
	f.command("/add-dir")
	f.typeText("~/src/shared/x")
	f.key("enter")
	f.mustContain("~/src/shared/x is already accessible within the additional working") // wrapped
	if f.topID() != "add-dir" {
		t.Fatalf("a covered directory closed the dialog: top %q", f.topID())
	}
	for range "~/src/shared/x" {
		f.key("backspace")
	}
	f.typeText("~/src/calc/sub")
	f.key("enter")
	if f.topID() != "" {
		t.Fatalf("top %q after a subdirectory of the working directory", f.topID())
	}
	// Claude Code 2.1.341 names the folder as typed and loads its
	// skills, commands and agents (CMD-114).
	wantRecord(t, f, "add-dir", "", "~/src/calc/sub is inside the current working directory ~/src/calc; loading its skills, commands, and agents for this session.", "", false)

	f.command("/add-dir sub")
	wantRecord(t, f, "add-dir", "sub", "sub is inside the current working directory ~/src/calc; its skills, commands, and agents are already included for this session.", "", false)
	f.command("/add-dir ~/src/shared/x")
	wantRecord(t, f, "add-dir", "~/src/shared/x", "~/src/shared/x is already accessible within the additional working directory ~/src/shared.", "", false)

	g := newTUI4Fixture(t, scriptRoots, "workspace_roots")
	g.command("/add-dir")
	g.key("esc")
	if g.toastText() != "Did not add a working directory." || recordCount(g) != 0 {
		t.Fatalf("without the feature: toast %q", g.toastText())
	}
}

// Review C item 17: DISABLE_FEEDBACK_COMMAND leaves /feedback listed and
// answers with Claude Code 2.1.339's line.
func TestCommandSwitchVariables(t *testing.T) {
	t.Setenv("DISABLE_FEEDBACK_COMMAND", "1")
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	f.command("/feedback")
	wantRecord(t, f, "feedback", "", "/feedback has been disabled via the DISABLE_FEEDBACK_COMMAND environment variable", "", false)

}

// Claude Code 2.1.351 (live, 2026-12-20): non-essential traffic off
// also turns /feedback and /bug off, and names the variable; of several
// switches the first of DISABLE_FEEDBACK_COMMAND, DISABLE_BUG_COMMAND
// and CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is named.
func TestFeedbackOffWithoutNonessentialTraffic(t *testing.T) {
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	f.command("/bug")
	wantRecord(t, f, "bug", "", "/bug has been disabled via the CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC environment variable", "", false)
	t.Setenv("DISABLE_BUG_COMMAND", "1")
	g := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	g.command("/feedback")
	wantRecord(t, g, "feedback", "", "/feedback has been disabled via the DISABLE_BUG_COMMAND environment variable", "", false)
}

// "Env variables of the TUI": CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT draws
// the whole screen again after a key.
func TestAltScreenFullRepaint(t *testing.T) {
	repaints := func() bool {
		f := newTUI4Fixture(t, nil)
		_, cmd := f.m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
		if cmd == nil {
			return false
		}
		found := false
		var walk func(msg tea.Msg)
		walk = func(msg tea.Msg) {
			if b, ok := msg.(tea.BatchMsg); ok {
				for _, c := range b {
					if c != nil {
						walk(c())
					}
				}
				return
			}
			if strings.Contains(fmt.Sprintf("%T", msg), "learScreen") {
				found = true
			}
		}
		walk(cmd())
		return found
	}
	if repaints() {
		t.Fatal("a key repaints the screen without the variable")
	}
	t.Setenv("SXH_ALT_SCREEN_FULL_REPAINT", "1")
	if !repaints() {
		t.Fatal("no full repaint under CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT")
	}
}

// Claude Code 2.1.341 draws a command's output with inline Markdown
// (live: "/output-style `fo*o*` **b**" shows fo*o* as code and b bold,
// "/plugin help" keeps its one-space indentation and "- " rows); a
// failure stays plain in the error colour (CMD-93).
func TestRecordOutputInlineMarkdown(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	o := f.m.trOptions()
	o.Hyperlinks = false
	ctx := transcript.RenderCtx{S: f.m.s, W: 100, O: o}
	out := "Unknown output style \"`fo*o*` **b**\". Available: *x*\n\nAvailable styles:\n- default (current)\n /plugin list - List installed plugins"
	rows := localCommandBlock(localCommand{Command: "output-style", Stdout: &out}, ctx)
	joined := strings.Join(rows, "\n")
	th := f.m.th
	for _, want := range []string{
		th.Render(theme.Suggestion, "fo*o*"),
		theme.Spec{Bold: true}.Style().Styled("b"),
		theme.Spec{Italic: true}.Style().Styled("x"),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %q", want, joined)
		}
	}
	plain := ansi.Strip(joined)
	for _, want := range []string{`Unknown output style "fo*o* b". Available: x`, "     - default (current)", "      /plugin list - List installed plugins"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in\n%s", want, plain)
		}
	}
	if strings.Count(plain, "\n") != 5 {
		t.Errorf("blank line lost:\n%s", plain)
	}
	// /memory's editor hint is a quote: the dim bar, italic text.
	opened := "Opened ~/.sxh/AGENTS.md\n\n> To use a different editor, set the $EDITOR or $VISUAL environment variable."
	rows = localCommandBlock(localCommand{Command: "memory", Stdout: &opened}, ctx)
	if got := ansi.Strip(strings.Join(rows, "\n")); !strings.Contains(got, o.Glyphs.Quote+" To use a different editor") || strings.Contains(got, "> To use") {
		t.Errorf("quote: %q", got)
	}
	bad := "`x` **y**"
	rows = localCommandBlock(localCommand{Command: "output-style", Stderr: &bad}, ctx)
	if !strings.Contains(ansi.Strip(strings.Join(rows, "\n")), "`x` **y**") {
		t.Errorf("stderr is not Markdown: %q", rows)
	}
}
