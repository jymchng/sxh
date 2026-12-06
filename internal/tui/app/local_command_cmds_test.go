package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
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
	f := cfgFixture(t, map[string]string{"tui.json": `{}`}, withRecords(nil), recFeatures...)
	f.command("/theme light")
	wantRecord(t, f, "theme", "light", "Theme set to light", "", false)
	f.mustContain("❯ /theme light", "⎿  Theme set to light")
	// Esc keeps "Theme set to <the theme in use>", as Claude Code does.
	f.command("/theme")
	f.key("down")
	f.key("esc")
	wantRecord(t, f, "theme", "", "Theme set to light", "", false)

	g := cfgFixture(t, map[string]string{"tui.json": `{}`}, nil)
	g.command("/theme light")
	if !strings.Contains(g.toastText(), "Theme set to") || recordCount(g) != 0 {
		t.Fatalf("toast %q records %d", g.toastText(), recordCount(g))
	}
}

func TestModelRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptModels), append([]string{"model_switch", "turn_effort"}, recFeatures...)...)
	f.command("/model claude-opus-5-5")
	wantRecord(t, f, "model", "claude-opus-5-5", "Set model to `claude-opus-5-5` for this session only", "", false)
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
	if !strings.Contains(g.toastText(), "Set model to claude-opus-5-5") || recordCount(g) != 0 {
		t.Fatalf("toast %q", g.toastText())
	}
}

func TestMCPRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptMCP), append([]string{"mcp"}, recFeatures...)...)
	f.command("/mcp disable notes")
	wantRecord(t, f, "mcp", "disable notes", `Turned off MCP server "notes"`, "", false)
	f.command("/mcp reconnect github")
	wantRecord(t, f, "mcp", "reconnect github", "Reconnected to github.", "", false)
	f.command("/mcp frobnicate x")
	var p recParams
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if !strings.HasPrefix(p.out(), "Usage: /mcp") {
		t.Fatalf("usage record %q", p.out())
	}
	// A refusal is the command's (user) output, as Claude Code's
	// `MCP server "x" not found`.
	f.link.Handle("mcp.set_enabled", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Code: -32004, Message: `MCP server "nope" not found`}
	})
	f.command("/mcp enable nope")
	wantRecord(t, f, "mcp", "enable nope", `MCP server "nope" not found`, "", false)
	// The /mcp dialog keeps nothing when it closes.
	n := recordCount(f)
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
	f.command("/plugin frob")
	var p recParams
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Args != "frob" || !strings.HasPrefix(p.out(), "Usage: /plugin") {
		t.Fatalf("record %+v %q", p, p.out())
	}
	f.command("/plugin disable nosuch")
	wantRecord(t, f, "plugin", "disable nosuch", "No plugin named nosuch (see /plugin)", "", false)

	g := newTUI4Fixture(t, policyPlugins, "plugins")
	g.command("/plugin frob")
	if !strings.Contains(g.toastText(), "Usage: /plugin") {
		t.Fatalf("toast %q", g.toastText())
	}
	g.command("/plugin")
	g.key("esc")
	if recordCount(g) != 0 {
		t.Fatal("recorded without the feature")
	}
}

func TestConfigRecords(t *testing.T) {
	f := cfgFixture(t, map[string]string{"tui.json": `{}`}, withRecords(nil), recFeatures...)
	f.command("/config motion=reduced")
	wantRecord(t, f, "config", "motion=reduced", "Set motion to reduced", "", false)
	// Claude Code: "x isn't a /config setting…" is a system record.
	f.command("/config nope=1")
	var p recParams
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Display != "system" || !strings.Contains(p.out(), `unknown setting "nope"`) {
		t.Fatalf("record %+v %q", p, p.out())
	}
	// The dialog closed untouched keeps nothing.
	n := recordCount(f)
	f.command("/config")
	f.key("esc")
	if recordCount(f) != n {
		t.Fatal("an untouched /config recorded")
	}
	// Settings changed in it are kept together when it closes.
	f.command("/config")
	f.key("down")
	f.key("down")
	f.key("right")
	f.key("esc")
	if f.topID() == "config" {
		f.key("esc")
	}
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Command != "config" || p.Args != "" || !strings.HasPrefix(p.out(), "Set ") || p.Display != "" {
		t.Fatalf("dialog record %+v %q", p, p.out())
	}

	g := plainCfg(t)
	g.command("/config motion=reduced")
	if g.toastText() != "Set motion to reduced" {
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
	if !strings.Contains(g.toastText(), "No session matches") || recordCount(g) != 0 {
		t.Fatalf("toast %q", g.toastText())
	}
}

func TestSkillsAndMemoryRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptSkills), append([]string{"skills", "custom_commands", "extensions_reload"}, recFeatures...)...)
	f.command("/skills")
	f.key("esc")
	wantRecord(t, f, "skills", "", "No changes", "system", false)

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
	wantRecord(t, f, "feedback", "", "", "", false)
	f.command("/cd")
	var p recParams
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Command != "cd" || !strings.HasPrefix(p.out(), "Usage: /cd <path>") {
		t.Fatalf("record %+v %q", p, p.out())
	}
	f.command("/cd /nope")
	wantRecord(t, f, "cd", "/nope", "Couldn't find a directory at /nope.", "", false)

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
	wantRecord(t, f, "compact", "", "Nothing to compact yet", "", true)

	g := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("session.compact", func(any) (any, error) { return nil, errors.New("boom") })
	}, "compaction")
	g.command("/compact")
	if !strings.Contains(g.toastText(), "Compaction failed: ") {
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

	g := cfgFixture(t, map[string]string{"tui.json": `{}`}, withRecords(nil), recFeatures...)
	g.command("/statusline echo hi")
	wantRecord(t, g, "statusline", "echo hi", "Status line command saved to "+g.m.settingsSource(), "", false)
	g.command("/statusline off")
	wantRecord(t, g, "statusline", "off", "Status line command removed from "+g.m.settingsSource(), "", false)
}
