package app

import (
	"errors"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Extension views: /mcp, /hooks, /skills, /plugin and the reload commands
// (CMD-36..39, EXT-03, EXT-05, EXT-07, EXT-09, EXT-14, EXT-16, EXT-17).

type obj = map[string]any

func mcpServers() []obj {
	return []obj{
		{"name": "test", "scope": "project", "source": "/home/dev/src/calc/.mcp.json", "transport": "stdio", "summary": "./tools/mcp --stdio",
			"status": "connected", "enabled": true, "approval": "approved", "server_name": "test-server", "server_version": "1.0",
			"tools": []obj{
				{"name": "echo", "tool_name": "mcp__test__echo", "description": "Echo text"},
				{"name": "sum", "tool_name": "mcp__test__sum", "description": "Add numbers", "read_only_hint": true,
					"input_schema": obj{"type": "object", "properties": obj{"a": obj{"type": "number"}, "b": obj{"type": "number", "description": "second"}}, "required": []string{"a"}}},
			},
			"prompts":   []obj{{"name": "greet", "command": "mcp__test__greet", "description": "Greet someone", "arguments": []obj{{"name": "who", "required": true}}}},
			"resources": []obj{{"server": "test", "uri": "test://hello", "name": "hello", "mime_type": "text/plain", "mention": "@test:test://hello"}}},
		{"name": "db", "scope": "project", "source": "/home/dev/src/calc/.mcp.json", "transport": "stdio", "summary": "./tools/db-mcp --readonly",
			"status": "pending_approval", "enabled": true, "approval": "pending"},
		{"name": "github", "scope": "user", "source": "config:mcp.servers", "transport": "http", "summary": "https://mcp.example.com",
			"status": "failed", "enabled": true, "approval": "not_required", "error": "connect: connection refused\x1b[31m", "restarts": 3, "next_retry_at": "2026-12-02T10:00:08Z"},
		{"name": "notes", "scope": "user", "source": "config:mcp.servers", "transport": "stdio", "summary": "notes-mcp",
			"status": "disabled", "enabled": false, "approval": "not_required"},
		{"name": "plugin_toolkit_db", "scope": "plugin", "source": "plugin:toolkit", "plugin": "toolkit", "transport": "stdio", "summary": "./db-mcp",
			"status": "idle", "enabled": true, "approval": "not_required"},
	}
}

func scriptMCP(l *daemonlink.FakeLink) {
	l.Respond("mcp.list", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false, "servers": mcpServers(),
		"problems": []obj{{"path": "/home/dev/src/calc/.mcp.json", "message": "server \"bad__name\": invalid name"}}})
	l.Handle("mcp.restart", func(p any) (any, error) {
		s := mcpServers()[2]
		s["status"], s["error"] = "connected", ""
		s["tools"] = []obj{{"name": "issues"}}
		return s, nil
	})
	l.Handle("mcp.set_enabled", func(p any) (any, error) {
		s := mcpServers()[3]
		s["status"], s["enabled"] = "idle", true
		return s, nil
	})
	l.Handle("mcp.approve", func(p any) (any, error) {
		s := mcpServers()[1]
		s["status"], s["approval"] = "idle", "approved"
		return obj{"server": "db", "approved": true, "state": s}, nil
	})
}

func mcpFixture(t *testing.T) *fixture { return newTUI4Fixture(t, scriptMCP, "mcp") }

func TestGoldenMCPList(t *testing.T) {
	goldens(t, "mcp-list", mcpFixture, func(f *fixture) {
		f.command("/mcp")
		f.key("down")
	})
}

func TestGoldenMCPDetail(t *testing.T) {
	goldens(t, "mcp-detail", mcpFixture, func(f *fixture) {
		f.command("/mcp")
		f.key("enter") // test: db waits for approval and does not open
	})
}

// The panel as Claude Code 2.1.337 draws it: "MCP servers", "N servers",
// groups "Project MCPs (<path>)", "User MCPs (<path>)", "Plugin MCPs
// (/plugin to manage)", rows "✔ name  N tools", "Learn more: <docs>".
func TestMCPListGroupsServersByScope(t *testing.T) {
	f := mcpFixture(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/mcp")
	if f.topID() != "mcp" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	// db waits for its approval: not counted, under its own heading
	// (Claude Code 2.1.352, D352-51).
	f.mustContain("MCP servers", "4 servers",
		"Project MCPs (/home/dev/src/calc/.mcp.json)", "✔ test", "2 tools",
		"User MCPs (config:mcp.servers)", "✘ github", "◯ notes",
		"Plugin MCPs (/plugin to manage)", "plugin:toolkit:db", "not started",
		"Pending approval (restart sxh and approve when asked)", "db · ◯ from this project's .mcp.json", "1 problem",
		"Learn more: https://github.com/jymchng/sxh/blob/main/docs/extensions.md#mcp-servers",
		"↑/↓ to navigate · enter to view · esc to close")
	if strings.Contains(f.screen(), "\x1b") || strings.Contains(f.screen(), "[31m") {
		t.Fatalf("daemon text not sanitised:\n%s", f.screen())
	}
	var p struct {
		SessionID string `json:"session_id"`
	}
	lastParams(t, f.link, "mcp.list", &p)
	if p.SessionID != "ses-1" {
		t.Fatalf("params %+v", p)
	}
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc left %q open", f.topID())
	}
}

// A server's view: Status, Command, Config location, Capabilities; View
// tools, Reconnect, Disable in this project, Back; the tools list and a
// tool's view (Full name, Description, Parameters).
func TestMCPDetailShowsToolsAndRestarts(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptMCP), append([]string{"mcp"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 50})
	f.command("/mcp")
	f.key("enter") // test (db waits for approval: not a row to open)
	f.mustContain("test", "MCP server", "Status:", "✔ connected", "Command:", "./tools/mcp --stdio",
		"Config location:", "/home/dev/src/calc/.mcp.json", "Capabilities:", "2 tools · 1 resource · 1 prompt",
		"❯ View tools", "Reconnect", "Disable in this project", "Back", "↑/↓ to navigate · enter to select · esc to go back")
	f.key("enter") // View tools
	f.mustContain("Tools for test", "2 tools", "❯ echo", "sum")
	f.key("down")
	f.key("enter") // sum
	f.mustContain("Full name:", "mcp__test__sum", "Behavior:", "read-only", "Description", "Add numbers", "Parameters", "a (required): number", "esc to go back")
	f.key("esc")
	f.mustContain("Tools for test")
	f.key("esc")
	f.mustContain("Capabilities:")
	f.key("esc") // back to the list, not closed
	if f.topID() != "mcp" {
		t.Fatal("Esc in the detail closed the dialog")
	}
	f.key("j") // github (failed)
	f.key("enter")
	f.mustContain("✘ failed", "Issue:", "connect: connection refused", "URL:", "https://mcp.example.com", "Auth:", "not authenticated")
	f.key("down")
	f.key("enter") // Reconnect
	var p struct {
		SessionID, Name string
	}
	lastParams(t, f.link, "mcp.restart", &p)
	if p.Name != "github" {
		t.Fatalf("restart params %+v", p)
	}
	// Connected: the panel closes with Claude Code's record.
	if f.topID() == "mcp" {
		t.Fatalf("panel still open:\n%s", f.screen())
	}
	wantRecord(t, f, "mcp", "", "Reconnected to github.", "", false)
}

func TestMCPEnableDisableFromDetail(t *testing.T) {
	f := mcpFixture(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/mcp")
	for i := 0; i < 2; i++ {
		f.key("down")
	}
	f.key("enter") // notes (disabled; after test, github): Enable, Back
	f.mustContain("❯ Enable", "Back")
	if strings.Contains(f.screen(), "Reconnect") {
		t.Fatalf("reconnect offered for a disabled server:\n%s", f.screen())
	}
	f.key("enter")
	var p struct {
		Name    string
		Enabled bool
	}
	lastParams(t, f.link, "mcp.set_enabled", &p)
	if p.Name != "notes" || !p.Enabled {
		t.Fatalf("params %+v", p)
	}
	// Back to the list, as Claude Code does.
	f.mustContain("MCP servers", "Learn more:")
	if strings.Contains(f.screen(), "Status:") {
		t.Fatalf("still in the detail:\n%s", f.screen())
	}
}

// D352-51: a server waiting for approval is not opened from /mcp
// (Claude Code 2.1.352 asks at the start only): Enter opens the first
// loaded server, and no mcp.approve is sent from the panel.
func TestMCPPendingServerDoesNotOpen(t *testing.T) {
	f := mcpFixture(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/mcp")
	f.key("enter")
	f.mustContain("test", "Status:")
	f.mustNotContain("Use this MCP server", "Continue without using this MCP server")
	for range 8 {
		f.key("down")
		f.key("enter")
		f.mustNotContain("Use this MCP server")
		f.key("esc")
	}
	if n := len(f.link.CallsTo("mcp.approve")); n != 0 {
		t.Fatalf("mcp.approve sent %d times", n)
	}
}

func TestMCPActionErrorIsShown(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptMCP(l)
		l.Handle("mcp.restart", func(any) (any, error) { return nil, errors.New("forbidden: controller role required") })
	}, "mcp")
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/mcp")
	f.key("down")
	f.key("enter") // test
	f.key("down")
	f.key("enter") // Reconnect
	f.mustContain("✘ forbidden: controller role required")
	f.key("down") // the message goes with the next key
	if strings.Contains(f.screen(), "forbidden") {
		t.Fatal("flash not cleared")
	}
}

// /mcp arguments as Claude Code 2.1.337, kept as user records.
func TestMCPSubcommands(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptMCP), append([]string{"mcp"}, recFeatures...)...)
	f.command("/mcp reconnect github")
	var p struct {
		Name    string
		Enabled *bool
	}
	lastParams(t, f.link, "mcp.restart", &p)
	if p.Name != "github" {
		t.Fatalf("params %+v", p)
	}
	wantRecord(t, f, "mcp", "reconnect github", "Reconnected to github", "", false)
	f.command("/mcp reconnect nosuch")
	wantRecord(t, f, "mcp", "reconnect nosuch", `MCP server "nosuch" not found`, "", false)
	f.command("/mcp reconnect notes")
	wantRecord(t, f, "mcp", "reconnect notes", `"notes" is disabled — enable it in /mcp first`, "", false)
	f.command("/mcp enable notes")
	lastParams(t, f.link, "mcp.set_enabled", &p)
	if p.Name != "notes" || p.Enabled == nil || !*p.Enabled {
		t.Fatalf("enable params %+v", p)
	}
	wantRecord(t, f, "mcp", "enable notes", `Turned on MCP server "notes"`, "", false)
	f.command("/mcp enable test")
	wantRecord(t, f, "mcp", "enable test", `MCP server "test" is already on`, "", false)
	f.command("/mcp disable notes")
	wantRecord(t, f, "mcp", "disable notes", `MCP server "notes" is already off`, "", false)
	f.command("/mcp disable nope")
	wantRecord(t, f, "mcp", "disable nope", `MCP server "nope" not found`, "", false)
	// all: every server whose state differs.
	f.command("/mcp disable all")
	wantRecord(t, f, "mcp", "disable all", "Turned off 4 MCP servers", "", false)
	f.command("/mcp enable all")
	wantRecord(t, f, "mcp", "enable all", "Turned on 1 MCP server", "", false)
	// reconnect all: the servers that are not connected.
	f.command("/mcp reconnect all")
	wantRecord(t, f, "mcp", "reconnect all", "Reconnected 1 of 1 MCP server", "", false)
	// Anything else opens the panel.
	for _, other := range []string{"/mcp reconnect", "/mcp frobnicate x"} {
		f.command(other)
		if f.topID() != "mcp" {
			t.Fatalf("%s: top %q", other, f.topID())
		}
		f.key("esc")
	}
}

func TestMCPSubcommandFailures(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		scriptMCP(l)
		l.Handle("mcp.set_enabled", func(any) (any, error) { return nil, errors.New("forbidden: approver role required") })
		l.Respond("mcp.restart", obj{"name": "github", "status": "failed", "error": "exit status 1"})
	}), append([]string{"mcp"}, recFeatures...)...)
	f.command("/mcp enable notes")
	wantRecord(t, f, "mcp", "enable notes", "forbidden: approver role required", "", false)
	f.command("/mcp disable all")
	wantRecord(t, f, "mcp", "disable all", "Turned off 0 MCP servers (4 couldn't be changed · run /mcp to check)", "", false)
	// A failed reconnect is a result, not an RPC error.
	f.command("/mcp reconnect github")
	wantRecord(t, f, "mcp", "reconnect github", "Couldn't reconnect to github", "", false)
	f.command("/mcp reconnect all")
	wantRecord(t, f, "mcp", "reconnect all", "Reconnected 0 of 1 MCP server (1 still not connected · run /mcp to check)", "", false)
	// mcp.list itself failing opens nothing.
	g := newTUI4Fixture(t, nil, "mcp")
	g.command("/mcp")
	if g.topID() == "mcp" || !strings.Contains(g.toastText(), "mcp.list failed") {
		t.Fatalf("top %q toast %q", g.topID(), g.toastText())
	}
}

// No server: Claude Code's "No MCP servers loaded. …" record; with
// extensions off or an untrusted workspace the panel says why.
func TestMCPEmptyListExplained(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) { l.Respond("mcp.list", obj{"trusted": true}) }), append([]string{"mcp"}, recFeatures...)...)
	f.command("/mcp")
	if f.topID() == "mcp" {
		t.Fatal("panel opened with no server")
	}
	wantRecord(t, f, "mcp", "", "No MCP servers loaded. If you just added one, restart sxh. If you declined a project's server, run `sxh mcp reset-project-choices`, then restart. For config problems, run `sxh doctor`. To add one, run `sxh mcp --help` or see https://github.com/jymchng/sxh/blob/main/docs/extensions.md#mcp-servers", "", false)
	for _, tc := range []struct {
		state obj
		want  string
	}{
		{obj{"trusted": false, "off": false}, "This workspace is not trusted: project servers (.mcp.json) are not loaded."},
		{obj{"trusted": true, "off": true}, "Extensions are off for this session (--bare): nothing is loaded."},
	} {
		f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) { l.Respond("mcp.list", tc.state) }, "mcp")
		f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
		f.command("/mcp")
		f.mustContain("MCP servers", "0 servers", tc.want)
		f.key("enter") // nothing to open
		f.key("down")
		if f.topID() != "mcp" {
			t.Fatal("dialog closed")
		}
	}
}

func TestMCPFollowsStatusEvents(t *testing.T) {
	f := mcpFixture(t)
	f.command("/mcp")
	f.link.Respond("mcp.list", obj{"trusted": true, "servers": []obj{{"name": "test", "scope": "project", "status": "failed", "enabled": true, "error": "pipe closed"}}})
	f.emit(f.eph("mcp.status_changed", obj{"server": "test", "status": "failed", "error": "pipe closed"}))
	f.mustContain("1 server", "✘ test")
}

func TestMCPGateClosed(t *testing.T) {
	g := newTUI4Fixture(t, nil)
	g.command("/mcp")
	if g.topID() != "" || !strings.Contains(g.toastText(), "needs daemon mcp support") {
		t.Fatalf("top %q toast %q", g.topID(), g.toastText())
	}
	if len(g.link.CallsTo("mcp.list")) != 0 {
		t.Fatal("called the daemon behind a closed gate")
	}
}

// --- /hooks ---

func scriptHooks(l *daemonlink.FakeLink) {
	l.Respond("hooks.list", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false,
		"events": []string{"PreToolUse", "PostToolUse", "UserPromptSubmit", "Stop", "SessionStart", "Notification", "PreCompact"},
		"hooks": []obj{
			{"event": "PreToolUse", "matcher": "Bash", "command": "~/.config/sxh/hooks/check.sh", "timeout_ms": 5000, "scope": "user", "source": "config:hooks"},
			{"event": "PreToolUse", "matcher": "", "command": "./scripts/guard.sh --strict\x1b[2J", "timeout_ms": 60000, "scope": "project", "source": ".sxh/settings.json"},
			{"event": "UserPromptSubmit", "matcher": "", "command": "echo prompt >> log.txt", "scope": "plugin", "source": "plugin:toolkit"},
		}})
}

func hooksFixture(t *testing.T) *fixture { return newTUI4Fixture(t, scriptHooks, "hooks") }

func TestGoldenHooksList(t *testing.T) {
	goldens(t, "hooks-list", hooksFixture, func(f *fixture) {
		f.command("/hooks")
		f.key("down")
	})
}

func TestGoldenHooksDetail(t *testing.T) {
	goldens(t, "hooks-detail", hooksFixture, func(f *fixture) {
		f.command("/hooks")
		f.key("enter")
	})
}

// /hooks as Claude Code 2.1.337: "Hooks", "N hooks on M events", the
// read-only line, event headings with their summary, rows "[Source]
// command  matcher · type", "All events"; a hook's view "Command hook".
func TestHooksListAndDetailAreReadOnly(t *testing.T) {
	f := hooksFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/hooks")
	if f.topID() != "hooks" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Hooks", "3 hooks on 2 events",
		"This menu is read-only. To add or change a hook, edit settings.json or ask the model. Learn more:",
		"PreToolUse  before tool execution", "[User]    ~/.config/sxh/hooks/check.sh", "Bash · command",
		"[Project] ./scripts/guard.sh --strict", "UserPromptSubmit  when the user submits a prompt",
		"[Plugin]  echo prompt >> log.txt", "All events", "↑/↓ to navigate · enter to view · esc to close")
	if strings.Contains(f.screen(), "[2J") || strings.Contains(f.screen(), "(all)") {
		t.Fatalf("command not sanitised or matcher shown:\n%s", f.screen())
	}
	f.key("down")
	f.key("enter")
	f.mustContain("Command hook", "PreToolUse · matches everything", "Source:", "Project settings (.sxh/settings.json)",
		"Command", "./scripts/guard.sh --strict", "To change or remove this hook, edit .sxh/settings.json or ask the model.",
		"esc to go back")
	for _, gone := range []string{"Scope:", "Timeout:", "Back to the hook list"} {
		if strings.Contains(f.screen(), gone) {
			t.Fatalf("%q shown:\n%s", gone, f.screen())
		}
	}
	f.key("esc")
	f.mustContain("3 hooks on 2 events")
	f.key("down")
	f.key("enter")
	f.mustContain("UserPromptSubmit", "Plugin hooks (~/.sxh/plugins/*/hooks/hooks.json)", "Plugin:", "toolkit",
		"This hook comes from the toolkit plugin and stops running when that plugin is off (/plugin).")
	if strings.Contains(f.screen(), "UserPromptSubmit · ") {
		t.Fatalf("matcher shown for an event without matchers:\n%s", f.screen())
	}
	f.key("esc")
	f.key("up")
	f.key("up")
	f.key("enter")
	f.mustContain("PreToolUse · Bash", "User settings (config:hooks)", "edit the sxh-daemon configuration (hooks.PreToolUse) or ask the model.")
	f.key("esc")
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("still open: %q", f.topID())
	}
	for _, c := range f.link.Calls() {
		if strings.HasPrefix(c.Method, "hooks.") && c.Method != "hooks.list" {
			t.Fatalf("read-only dialog called %s", c.Method)
		}
	}
}

// "All events": every event with its hook count and summary; an event
// lists its matchers ("[User] Bash  1 hook"), a matcher its hooks.
func TestHooksAllEvents(t *testing.T) {
	f := hooksFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 60})
	f.command("/hooks")
	for i := 0; i < 3; i++ {
		f.key("down")
	}
	f.key("enter")
	f.mustContain("Hook events", "7 events · 2 with hooks", "❯ PreToolUse", "2 hooks", "Before tool execution",
		"UserPromptSubmit", "1 hook", "When the user submits a prompt", "Stop", "Right before the model concludes its response")
	f.key("enter") // PreToolUse
	f.mustContain("PreToolUse", "Input to command is JSON of tool call arguments.", "Exit code 2 - show stderr to model and block tool call",
		"[User] Bash", "1 hook", "[Project] (all)")
	f.key("enter") // Bash
	f.mustContain("PreToolUse - Matcher: Bash", "❯ ~/.config/sxh/hooks/check.sh", "command", "User settings", "enter to view · esc to go back")
	f.key("enter")
	f.mustContain("Command hook", "PreToolUse · Bash")
	f.key("esc")
	f.mustContain("PreToolUse - Matcher: Bash")
	f.key("esc")
	f.mustContain("[Project] (all)")
	f.key("esc")
	f.mustContain("Hook events")
	f.key("down")
	f.key("down") // Notification: no hooks
	f.key("enter")
	f.mustContain("Notification", "No hooks for this event yet", "To add hooks, edit settings.json directly or ask the model")
	f.key("esc")
	f.key("esc")
	f.mustContain("3 hooks on 2 events")
}

// disableAllHooks: "off · N hooks not running" and how to turn them on.
func TestHooksDisabledBySettings(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("hooks.list", obj{"trusted": true, "disabled": "settings", "configured": 2, "events": []string{"PreToolUse"}})
	}, "hooks")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/hooks")
	f.mustContain("Hooks", "off · 2 hooks not running",
		"While hooks are off, no hook command runs, the status line isn't shown, and tools run without hook checks.",
		`To turn hooks back on, remove "disableAllHooks" from settings.json or ask the model.`, "esc to close")
	if strings.Contains(f.screen(), "All events") {
		t.Fatalf("list shown while hooks are off:\n%s", f.screen())
	}
	g := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("hooks.list", obj{"trusted": true, "disabled": "managed", "configured": 0})
	}, "hooks")
	g.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	g.command("/hooks")
	g.mustContain("turned off by your organization")
	if strings.Contains(g.screen(), "To turn hooks back on") || strings.Contains(g.screen(), "not running") {
		t.Fatalf("managed off view:\n%s", g.screen())
	}
}

func TestHooksEmptyGateAndError(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("hooks.list", obj{"trusted": false, "events": []string{"PreToolUse", "Stop"}})
	}, "hooks")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/hooks")
	f.mustContain("no hooks yet", "This workspace is not trusted: project hooks (.sxh/settings.json) are not", "All events")

	g := newTUI4Fixture(t, nil)
	g.command("/hooks")
	if g.topID() != "" || !strings.Contains(g.toastText(), "needs daemon hooks support") {
		t.Fatalf("closed gate: top %q toast %q", g.topID(), g.toastText())
	}

	e := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("hooks.list", func(any) (any, error) { return nil, errors.New("not found: unknown session") })
	}, "hooks")
	e.command("/hooks")
	if e.topID() != "" || !strings.Contains(e.toastText(), "hooks.list failed: not found: unknown session") {
		t.Fatalf("error: top %q toast %q", e.topID(), e.toastText())
	}
	// Closing records nothing ("Hooks dialog dismissed" is dropped in
	// fullscreen).
	h := newTUI4Fixture(t, withRecords(scriptHooks), append([]string{"hooks"}, recFeatures...)...)
	h.command("/hooks")
	h.key("esc")
	if recordCount(h) != 0 {
		t.Fatal("closing /hooks recorded")
	}
}

func TestHooksReloadOnExtensionsReloaded(t *testing.T) {
	f := hooksFixture(t)
	f.command("/hooks")
	f.link.Respond("hooks.list", obj{"trusted": true, "hooks": []obj{{"event": "Stop", "command": "say done", "scope": "user", "source": "config:hooks"}}})
	f.emit(f.eph("extensions.reloaded", obj{"reason": "reload"}))
	f.mustContain("1 hook on 1 event", "[User] say done")
}

// --- /skills, /reload-skills ---

func scriptSkills(l *daemonlink.FakeLink) {
	l.Respond("skills.list", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false, "skills": []obj{
		{"name": "release-notes", "description": "Draft release notes from the git log", "when_to_use": "When the user asks for a changelog.",
			"scope": "project", "source": ".sxh", "path": "/home/dev/src/calc/.sxh/skills/release-notes/SKILL.md", "dir": "/home/dev/src/calc/.sxh/skills/release-notes",
			"model_invocable": true, "user_invocable": true, "estimated_tokens": 1840},
		{"name": "pdf-tools", "description": "Extract text from PDFs", "argument_hint": "<file>", "scope": "user", "source": "user",
			"path": "/home/dev/.config/sxh/skills/pdf/SKILL.md", "dir": "/home/dev/.config/sxh/skills/pdf",
			"model_invocable": false, "user_invocable": true, "estimated_tokens": 312},
		{"name": "toolkit:deploy-check", "description": "Check a deployment", "scope": "plugin", "source": "plugin:toolkit", "plugin": "toolkit",
			"model_invocable": true, "user_invocable": true, "estimated_tokens": 95},
	}, "problems": []obj{{"path": "/home/dev/src/calc/.sxh/skills/broken/SKILL.md", "message": "missing description"}}})
	l.Respond("commands.list", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false, "commands": []obj{
		{"name": "git:commit", "kind": "command", "description": "Commit staged changes", "argument_hint": "[message]", "scope": "project",
			"source": ".sxh", "path": "/home/dev/src/calc/.sxh/commands/git/commit.md", "allowed_tools": []string{"Bash"}, "model": "big-model"},
		{"name": "hello", "kind": "command", "description": "Say hello", "scope": "user", "source": "user"},
		{"name": "pdf-tools", "kind": "skill", "description": "Extract text from PDFs", "argument_hint": "<file>", "scope": "user", "source": "user"},
		{"name": "mcp__test__greet", "kind": "mcp_prompt", "description": "Greet someone", "scope": "mcp", "source": "mcp:test", "server": "test",
			"arguments": []obj{{"name": "who", "required": true}}},
	}})
	l.Respond("extensions.reload", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false,
		"counts": obj{"commands": 4, "skills": 3, "hooks": 2, "mcp_servers": 1, "plugins": 1, "agents": 1, "output_styles": 0, "themes": 0, "problems": 1}})
}

func skillsFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, scriptSkills, "skills", "custom_commands", "extensions_reload")
}

func TestGoldenSkillsList(t *testing.T) {
	goldens(t, "skills-list", skillsFixture, func(f *fixture) {
		f.command("/skills")
		f.key("down")
	})
}

// /skills as Claude Code 2.1.337: "Skills", "N skills", "⌕ Search
// skills…", one flat list with state, source and listing cost; Space
// (or Enter) cycles on → name-only → user-only → off, t sorts by tokens,
// and the close writes the local settings' skillOverrides and records
// "Updated N skills in this project" (system).
func TestSkillsListCycleSortSearchAndSave(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		scriptSkills(l)
		l.Respond("settings.update", obj{"changed": true})
	}), append([]string{"skills", "custom_commands", "settings"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/skills")
	if f.topID() != "skills" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Skills", "3 skills", "⌕ Search skills…", "❯ ✔ toolkit:deploy-check", "locked by plugin · < 20 tokens",
		"✔ release-notes", "project · ~20 tokens", "✔ pdf-tools", "user · < 20 tokens",
		"Plugin skills are managed via /plugin", "↑/↓ to navigate · space to change · / to search · t to sort · esc to close")
	if s := f.screen(); strings.Contains(s, "Commands") || strings.Contains(s, "if all were loaded") {
		t.Fatalf("Commands tab or summary:\n%s", s)
	}
	f.key("space") // a plugin's skill follows the plugin
	f.mustContain("❯ ✔ toolkit:deploy-check   locked by plugin · < 20 tokens")
	f.key("t")
	f.mustContain("3 skills · sorted by tokens", "❯ ✔ release-notes")
	f.key("space")
	f.mustContain("name-only · project · ~20 tokens")
	f.key("enter")
	f.mustContain("user-only · project · ~20 tokens")
	f.key("down")
	f.key("down") // pdf-tools
	f.key("space")
	f.key("space")
	f.key("space")
	f.mustContain("◯ pdf-tools", "user · < 20 tokens")
	f.typeText("pdf")
	f.mustContain("1 of 3 skills · sorted by tokens", "⌕ pdf▏")
	f.typeText("x")
	f.mustContain(`No skills match "pdfx"`, "/ to search · esc to close")
	f.key("esc") // clears the search
	f.mustContain("3 skills · sorted by tokens")
	if len(f.link.CallsTo("settings.update")) != 0 {
		t.Fatal("saved before the dialog closed")
	}
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("top %q", f.topID())
	}
	got := map[string]any{}
	for i := 0; i < 2; i++ {
		p := rpcParams(t, f, "settings.update", i)
		if p["scope"] != "local" || p["op"] != "set" {
			t.Fatalf("settings.update = %v", p)
		}
		got[p["key"].(string)] = p["value"]
	}
	if !reflect.DeepEqual(got, map[string]any{"skillOverrides.pdf-tools": "off", "skillOverrides.release-notes": "user-invocable-only"}) {
		t.Fatalf("overrides = %v", got)
	}
	wantRecord(t, f, "skills", "", "Updated 2 skills in this project", "system", false)

	// A skill back to on writes "on"; a failed write is the record.
	g := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("skills.list", obj{"trusted": true, "skills": []obj{{"name": "x", "scope": "user", "source": "user", "override": "off"}}})
		l.Handle("settings.update", func(any) (any, error) { return nil, errors.New("settings file is broken") })
	}), append([]string{"skills", "settings"}, recFeatures...)...)
	g.command("/skills")
	g.mustContain("◯ x")
	g.key("space")
	g.mustContain("✔ x")
	g.key("esc")
	if p := rpcParams(t, g, "settings.update", 0); p["key"] != "skillOverrides.x" || p["value"] != "on" {
		t.Fatalf("settings.update = %v", p)
	}
	wantRecord(t, g, "skills", "", "Couldn't save skill settings: settings file is broken", "system", false)
}

func TestSkillsGateEmptyAndError(t *testing.T) {
	for c, gate := range map[string]string{"/skills": "skills", "/reload-skills": "extensions_reload", "/reload-plugins": "extensions_reload", "/plugin": "plugins"} {
		g := newTUI4Fixture(t, nil)
		before := len(g.link.Calls())
		g.command(c)
		if g.topID() != "" || !strings.Contains(g.toastText(), "needs daemon "+gate+" support") {
			t.Fatalf("%s behind a closed gate: top %q toast %q", c, g.topID(), g.toastText())
		}
		if len(g.link.Calls()) != before {
			t.Fatalf("%s behind a closed gate called the daemon: %v", c, methodNames(g.link))
		}
	}

	e := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("skills.list", obj{"trusted": true, "off": true})
	}, "skills")
	e.command("/skills")
	e.mustContain("No skills yet", "Create skills in .sxh/skills/ or ~/.sxh/skills/", "Extensions are off for this session (--bare): nothing is loaded.")
	if s := e.screen(); strings.Contains(s, "Search skills") {
		t.Fatalf("search box with no skills:\n%s", s)
	}
	e.key("esc")
	if e.topID() != "" {
		t.Fatalf("top %q", e.topID())
	}

	x := newTUI4Fixture(t, nil, "skills")
	x.command("/skills")
	if x.topID() != "" || !strings.Contains(x.toastText(), "skills.list failed") {
		t.Fatalf("error: top %q toast %q", x.topID(), x.toastText())
	}
}

// /reload-skills as Claude Code 2.1.337: a user record of the skills
// available after the reload and how many were added or removed.
func TestReloadSkillsReportsReturnedCounts(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptSkills), append([]string{"skills", "custom_commands", "extensions_reload"}, recFeatures...)...)
	f.command("/reload-skills")
	var p struct {
		SessionID string `json:"session_id"`
	}
	lastParams(t, f.link, "extensions.reload", &p)
	if p.SessionID != "ses-1" {
		t.Fatalf("params %+v", p)
	}
	wantRecord(t, f, "reload-skills", "", "Reloaded skills: 4 skills available (none added or removed).", "", false) // pdf-tools is not model-invocable

	// One skill removed, two added.
	f.link.Handle("extensions.reload", func(any) (any, error) {
		f.link.Respond("skills.list", obj{"trusted": true, "skills": []obj{{"name": "release-notes", "model_invocable": true},
			{"name": "new-one", "model_invocable": true}, {"name": "new-two", "model_invocable": true}}})
		return obj{"trusted": true, "counts": obj{"skills": 3}}, nil
	})
	f.command("/reload-skills")
	wantRecord(t, f, "reload-skills", "", "Reloaded skills: 5 skills available (2 added, 1 removed).", "", false)

	// --bare: Claude Code's safe-mode suffix.
	f.link.Respond("extensions.reload", obj{"trusted": true, "off": true})
	f.command("/reload-skills")
	wantRecord(t, f, "reload-skills", "", "Reloaded skills: 5 skills available (none added or removed; custom skills are disabled in safe mode).", "", false)

	e := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptSkills(l)
		l.Handle("extensions.reload", func(any) (any, error) { return nil, errors.New("forbidden: controller role required") })
	}, "skills", "extensions_reload")
	e.command("/reload-skills")
	if e.topID() != "" || !strings.Contains(e.toastText(), "extensions.reload failed: forbidden") {
		t.Fatalf("top %q toast %q", e.topID(), e.toastText())
	}
}

func TestSkillsDialogReloadsOnEvent(t *testing.T) {
	f := skillsFixture(t)
	f.command("/skills")
	f.link.Respond("skills.list", obj{"trusted": true, "skills": []obj{{"name": "only", "scope": "user", "source": "user", "model_invocable": true, "user_invocable": true}}})
	f.emit(f.eph("extensions.reloaded", obj{"reason": "reload"}))
	f.mustContain("1 skill", "only")
}

// --- /plugin, /reload-plugins ---

func toolkitContents() obj {
	return obj{
		"name": "toolkit", "version": "1.2.0", "description": "Deployment helpers",
		"digest": "3f9a1c2b4d5e6f708192a3b4c5d6e7f8",
		"components": []obj{
			{"kind": "command", "name": "toolkit:deploy", "path": "/home/dev/.config/sxh/plugins/toolkit/commands/deploy.md", "detail": "Deploy the app"},
			{"kind": "hook", "name": "PreToolUse", "detail": "./check.sh"},
			{"kind": "mcp_server", "name": "plugin_toolkit_db", "detail": "./db-mcp"},
			{"kind": "output_style", "name": "toolkit:terse"},
		},
		"counts":           obj{"command": 1, "skill": 0, "agent": 0, "hook": 1, "mcp_server": 1, "output_style": 1, "theme": 0},
		"executables":      []string{"file bin/deploy", "hook PreToolUse: /home/dev/.config/sxh/plugins/toolkit/check.sh", "mcp server plugin_toolkit_db: ./db-mcp"},
		"hosts":            []obj{{"host": "api.example.com", "declared": true, "where": []string{"commands/deploy.md"}}},
		"undeclared_hosts": []string{"evil.example.net"},
	}
}

func pluginList(toolkitStatus string) obj {
	tk := toolkitContents()
	tk["scope"], tk["dir"], tk["status"] = "user", "/home/dev/.config/sxh/plugins/toolkit", toolkitStatus
	return obj{"workspace": "/home/dev/src/calc", "trusted": true, "plugins": []obj{
		{"name": "lint", "version": "0.3.0", "description": "Project linters", "scope": "project", "dir": "/home/dev/src/calc/.sxh/plugins/lint",
			"status": "enabled", "digest": "aaaabbbbccccddddeeeeffff00001111", "enabled_digest": "aaaabbbbccccddddeeeeffff00001111",
			"components": []obj{{"kind": "skill", "name": "lint:fix", "detail": "Fix lint errors"}},
			"counts":     obj{"command": 0, "skill": 1, "agent": 0, "hook": 0, "mcp_server": 0, "output_style": 0, "theme": 0},
			"problems":   []any{"skills/old/SKILL.md: missing description", obj{"path": "plugin.json", "message": "no author"}}},
		tk,
		{"name": "notes", "scope": "user", "dir": "/home/dev/.config/sxh/plugins/notes", "status": "changed", "digest": "9999",
			"counts": obj{"command": 2}},
	}}
}

func scriptPlugins(l *daemonlink.FakeLink) {
	l.Respond("plugin.list", pluginList("disabled"))
	l.Handle("plugin.enable", func(any) (any, error) {
		l.Respond("plugin.list", pluginList("enabled"))
		return obj{"name": "toolkit", "scope": "user", "status": "enabled"}, nil
	})
	l.Respond("plugin.disable", obj{"name": "lint", "scope": "project", "status": "disabled"})
	v := toolkitContents()
	v["path"], v["valid"] = "/home/dev/src/calc/plugins/toolkit", true
	v["errors"], v["warnings"] = []string{}, []any{"plugin.json: no author", obj{"path": "README.md", "message": "missing"}}
	l.Respond("plugin.validate", v)
	l.Respond("extensions.reload", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false,
		"counts": obj{"commands": 4, "skills": 3, "hooks": 2, "mcp_servers": 1, "plugins": 1, "agents": 1, "output_styles": 0, "themes": 0, "problems": 0}})
}

func pluginFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, scriptPlugins, "plugins", "extensions_reload")
}

func TestGoldenPluginList(t *testing.T) {
	goldens(t, "plugin-list", pluginFixture, func(f *fixture) {
		f.command("/plugin")
		f.key("down")
	})
}

func TestGoldenPluginDetail(t *testing.T) {
	goldens(t, "plugin-detail", pluginFixture, func(f *fixture) {
		f.command("/plugin")
		f.key("down")
		f.key("down")
		f.key("enter") // Show disabled (1)
		f.key("down")
		f.key("enter")
	})
}

func TestGoldenPluginTrustPrompt(t *testing.T) {
	goldens(t, "plugin-trust", pluginFixture, func(f *fixture) {
		f.command("/plugin enable toolkit")
	})
}

func TestGoldenPluginErrors(t *testing.T) {
	goldens(t, "plugin-errors", pluginFixture, func(f *fixture) {
		f.command("/plugin")
		f.key("right")
		f.key("right")
	})
}

// /plugin as Claude Code 2.1.337: "Plugins" with the Installed and
// Errors (N) tabs; Installed groups "Needs attention", "Project", "User"
// and searches as you type.
func TestPluginInstalledTabAndDetailListsEveryComponent(t *testing.T) {
	f := pluginFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/plugins") // alias
	if f.topID() != "plugin" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Plugins  Discover   Installed   Built-in   Marketplaces   Errors (3)", "⌕ Search installed items…", "Needs attention", "⚠ lint", "Plugin  partly loaded · project",
		"⚠ notes", "Plugin  changed since enabled · not loaded · user",
		"Show disabled (1)")
	if strings.Contains(f.screen(), "toolkit") {
		t.Fatalf("a disabled plugin is listed before Show disabled is chosen:\n%s", f.screen())
	}
	f.key("enter") // lint
	f.mustContain("lint 0.3.0", "Plugin", "⚠ partly loaded", "Project linters", "1. Disable plugin", "2. Add to favorites", "3. Uninstall", "Components (1)", "skill lint:fix", "Fix lint errors",
		"Runs with your rights (0)", "nothing", "Problems (2)", "skills/old/SKILL.md: missing description", "plugin.json: no author")
	f.key("esc")
	f.key("down")
	f.key("enter") // notes (changed)
	f.mustContain("The files changed since this plugin was enabled", "1. Review and enable again", "2. Disable plugin", "3. Add to favorites", "4. Uninstall")
	f.key("esc")
	f.key("down")
	f.key("enter") // Show disabled (1)
	f.mustContain("Hide disabled (1)", "User", "◯ toolkit", "Plugin  disabled · user")
	f.key("down")
	f.key("enter") // toolkit
	f.mustContain("Digest:", "3f9a1c2b4d5e…", "1. Enable plugin", "2. Add to favorites", "3. Uninstall", "Components (4)", "command toolkit:deploy", "Deploy the app",
		"hook PreToolUse", "MCP server plugin_toolkit_db", "output style toolkit:terse",
		"Runs with your rights (3)", "file bin/deploy", "mcp server plugin_toolkit_db: ./db-mcp",
		"Network hosts (1)", "api.example.com", "declared · commands/deploy.md", "Undeclared hosts (1)", "evil.example.net")
	f.key("esc")
	// Typing searches; Esc clears the search before it closes.
	f.typeText("tool")
	f.mustContain("⌕ tool▏", "◯ toolkit")
	if s := f.screen(); strings.Contains(s, "lint") || strings.Contains(s, "Needs attention") {
		t.Fatalf("search kept other rows:\n%s", s)
	}
	f.typeText("zz")
	f.mustContain(`No installed items match "toolzz"`)
	f.key("esc")
	f.mustContain("⚠ lint", "◯ toolkit")
	// Errors (3): what failed to load, the focused one explained.
	f.key("right")
	f.key("right")
	f.key("right") // past Built-in
	f.mustContain("❯ ✘ lint", "project", "skills/old/SKILL.md: missing description", "✘ lint", "⚠ notes")
	f.key("down")
	f.key("down")
	f.mustContain("The files changed since this plugin was enabled, so sxh-daemon does not load it.", "Review it and enable it again.")
	f.key("enter")
	f.mustContain("1. Review and enable again")
	f.key("esc")
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc left %q", f.topID())
	}
}

func TestPluginEnableGoesThroughTrustPromptWithDigest(t *testing.T) {
	f := pluginFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/plugin")
	f.key("down")
	f.key("down")
	f.key("enter") // Show disabled (1)
	f.key("down")
	f.key("enter")
	f.key("enter") // Enable plugin
	f.mustContain("Enable plugin toolkit 1.2.0?", "A plugin runs code with your rights", "never lets a plugin approve tools or change permissions",
		"Components (4)", "Runs with your rights (3)", "Undeclared hosts (1)", "evil.example.net", "Digest 3f9a1c2b4d5e… (user scope)",
		"1. Enable toolkit", "❯ 2. Cancel")
	if len(f.link.CallsTo("plugin.enable")) != 0 {
		t.Fatal("enabled before the trust prompt was answered")
	}
	f.key("enter") // Cancel (default): back to the detail, nothing sent
	if len(f.link.CallsTo("plugin.enable")) != 0 {
		t.Fatal("Cancel enabled the plugin")
	}
	f.mustContain("1. Enable plugin")
	f.key("enter")
	f.key("up")
	f.key("enter") // Enable toolkit
	var p struct {
		Name, Scope, Digest string
		SessionID           string `json:"session_id"`
	}
	lastParams(t, f.link, "plugin.enable", &p)
	if p.Name != "toolkit" || p.Scope != "user" || p.Digest != "3f9a1c2b4d5e6f708192a3b4c5d6e7f8" || p.SessionID != "ses-1" {
		t.Fatalf("params %+v", p)
	}
	f.mustContain("✔ enabled", "1. Disable plugin", "Turned on toolkit. Applies when you close this menu.")
}

func TestPluginEnableRefusedIsShownAndListReread(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptPlugins(l)
		l.Handle("plugin.enable", func(any) (any, error) { return nil, errors.New("conflict: plugin changed since reviewed") })
	}, "plugins")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/plugin enable toolkit")
	f.mustContain("Enable plugin toolkit 1.2.0?")
	// Typing "/plugin " also reads the list, for the argument completions.
	before := len(f.link.CallsTo("plugin.list"))
	f.key("1")
	f.mustContain("plugin.enable failed: conflict: plugin changed since reviewed", "◯ disabled")
	if n := len(f.link.CallsTo("plugin.list")); n != before+1 {
		t.Fatalf("plugin.list calls %d after the refusal, want %d (a re-read)", n, before+1)
	}
}

func TestPluginTrustPromptScrollsOnSmallScreens(t *testing.T) {
	f := pluginFixture(t)
	f.send(tea.WindowSizeMsg{Width: 60, Height: 20})
	f.command("/plugin enable toolkit")
	s := f.screen()
	if !strings.Contains(s, "A plugin runs code with your rights") || strings.Contains(s, "1. Enable toolkit") {
		t.Fatalf("the prompt must open at the top, before the choice:\n%s", s)
	}
	f.key("enter") // the choice is off screen: Enter reveals it, it does not choose
	if len(f.link.CallsTo("plugin.enable")) != 0 || f.topID() != "plugin" {
		t.Fatal("Enter chose an action that was not on screen")
	}
	f.mustContain("1. Enable toolkit", "❯ 2. Cancel")
	f.key("pgup")
	f.screen()
	f.key("pgup")
	f.screen()
	f.key("pgup")
	f.mustContain("A plugin runs code with your rights")
	f.screen()
	f.key("down") // scrolls towards the choice
	f.screen()
	f.key("pgdown")
	f.screen()
	f.key("pgdown")
	f.screen()
	f.key("pgdown")
	f.mustContain("❯ 2. Cancel")
	f.key("esc")
	f.mustContain("toolkit 1.2.0", "1. Enable plugin")
}

func TestPluginDisable(t *testing.T) {
	f := pluginFixture(t)
	f.command("/plugin")
	f.key("enter")
	f.key("1") // Disable plugin
	var p struct{ Name, Scope string }
	lastParams(t, f.link, "plugin.disable", &p)
	if p.Name != "lint" || p.Scope != "project" {
		t.Fatalf("params %+v", p)
	}
	f.mustContain("Turned off lint. Applies when you close this menu.")

	// /plugin disable <name> opens the plugin and turns it off there.
	g := pluginFixture(t)
	g.command("/plugin disable lint")
	lastParams(t, g.link, "plugin.disable", &p)
	if p.Name != "lint" || p.Scope != "project" || g.topID() != "plugin" {
		t.Fatalf("params %+v top %q", p, g.topID())
	}
	g.mustContain("lint 0.3.0", "Turned off lint. Applies when you close this menu.")

	// Space toggles the focused plugin: off directly, on through the
	// trust prompt.
	h := pluginFixture(t)
	h.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	h.command("/plugin")
	h.mustContain("space to toggle · f to favorite · / to search")
	h.key("space")
	lastParams(t, h.link, "plugin.disable", &p)
	if p.Name != "lint" {
		t.Fatalf("params %+v", p)
	}
	h.key("down")
	h.key("down")
	h.key("enter") // Show disabled (1)
	h.key("down")
	h.key("space")
	h.mustContain("Enable plugin toolkit 1.2.0?")
	// The Errors tab has no search box.
	h.key("esc")
	h.key("esc")
	h.key("right")
	if strings.Contains(h.screen(), "Search installed items") {
		t.Fatal("search box on the Errors tab")
	}
}

// /plugin uninstall <name> asks "Uninstall <name>?"; Yes, uninstall
// sends plugin.uninstall and reads the list again.
func TestPluginUninstall(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptPlugins(l)
		l.Handle("plugin.uninstall", func(any) (any, error) {
			l.Respond("plugin.list", obj{"trusted": true, "plugins": []obj{}})
			return obj{"name": "toolkit", "scope": "user", "dir": "/home/dev/.config/sxh/plugins/toolkit"}, nil
		})
	}, "plugins", "plugin_uninstall")
	f.command("/plugin uninstall toolkit")
	f.mustContain("Uninstall toolkit?", "sxh-daemon deletes /home/dev/.config/sxh/plugins/toolkit and everything in", "  it.", "Yes, uninstall", "❯ No, cancel")
	f.key("enter") // No, cancel
	if len(f.link.CallsTo("plugin.uninstall")) != 0 {
		t.Fatal("No, cancel uninstalled")
	}
	f.mustContain("toolkit 1.2.0", "3. Uninstall")
	f.key("3")
	f.key("up")
	f.key("enter")
	var p struct{ Name, Scope string }
	lastParams(t, f.link, "plugin.uninstall", &p)
	if p.Name != "toolkit" || p.Scope != "user" {
		t.Fatalf("params %+v", p)
	}
	f.mustContain("Successfully uninstalled plugin: toolkit (scope: user)", "No plugins installed yet.")
}

// The subcommands as Claude Code 2.1.337 answers them; anything else
// opens the dialog.
func TestPluginSubcommands(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptPlugins), append([]string{"plugins", "local_command_display_only"}, recFeatures...)...)
	f.command("/plugin help")
	wantRecord(t, f, "plugin", "help", pluginHelp, "displayOnly", false)
	if !strings.Contains(pluginHelp, " /plugin list [--enabled|--disabled] - List installed plugins") || strings.Contains(pluginHelp, "install") && !strings.Contains(pluginHelp, "Uninstall") {
		t.Fatal(pluginHelp)
	}
	for cmd, want := range map[string]string{
		"/plugin list":              "Installed plugins:\n  • lint (0.3.0, project) ⚠ partly loaded\n  • notes (user) ⚠ not loaded\n  • toolkit (1.2.0, user) ○ off",
		"/plugin ls --enabled":      "Installed plugins:\n  • lint (0.3.0, project) ⚠ partly loaded",
		"/plugin list --disabled":   "Installed plugins:\n  • notes (user) ⚠ not loaded\n  • toolkit (1.2.0, user) ○ off",
		"/plugin enable nope":       `Plugin "nope" isn't installed in this project`,
		"/plugin uninstall nope":    `Plugin "nope" isn't installed in this project`,
		"/plugin configure toolkit": `Plugin "toolkit" has no options.`,
		"/plugin validate":          pluginValidateUsage,
	} {
		f.command(cmd)
		_, args, _ := strings.Cut(cmd, " ")
		wantRecord(t, f, "plugin", args, want, "", false)
	}
	for _, cmd := range []string{"/plugin install x", "/plugin marketplace add y", "/plugin stats", "/plugin frobnicate", "/plugin manage", "/plugin enable"} {
		f.command(cmd)
		if f.topID() != "plugin" {
			t.Fatalf("%s: top %q", cmd, f.topID())
		}
		f.key("esc")
	}
	f.command("/plugin manage toolkit")
	f.mustContain("toolkit 1.2.0", "1. Enable plugin")
	f.key("esc")
	f.key("esc")
	f.command("/plugin enable lint")
	f.mustContain("lint 0.3.0", "Plugin lint is already enabled")
	f.key("esc")
	f.key("esc")

	e := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) { l.Respond("plugin.list", obj{"trusted": true}) }), append([]string{"plugins"}, recFeatures...)...)
	e.command("/plugin list")
	wantRecord(t, e, "plugin", "list", "No plugins installed yet. Add one with /plugin install.", "", false)

	x := newTUI4Fixture(t, nil, "plugins")
	x.command("/plugin")
	if x.topID() != "" || !strings.Contains(x.toastText(), "plugin.list failed") {
		t.Fatalf("toast %q top %q", x.toastText(), x.topID())
	}
}

// /plugin validate <path>: Claude Code's report, ending with
// "✓ Validation passed" (" with warnings") or "✗ Validation failed".
func TestPluginValidateReport(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptPlugins), append([]string{"plugins"}, recFeatures...)...)
	f.command("/plugin validate plugins/toolkit")
	var p struct{ Path string }
	lastParams(t, f.link, "plugin.validate", &p)
	if p.Path != "/home/dev/src/calc/plugins/toolkit" { // relative to the workspace
		t.Fatalf("path %q", p.Path)
	}
	wantRecord(t, f, "plugin", "validate plugins/toolkit", `Validating plugin manifest: /home/dev/src/calc/plugins/toolkit/plugin.json

Found 2 warnings:

  ❯ plugin.json: no author
  ❯ README.md: missing

Provides:

  ❯ command toolkit:deploy
  ❯ hook PreToolUse
  ❯ mcp server plugin_toolkit_db
  ❯ output style toolkit:terse

Runs:

  ❯ file bin/deploy
  ❯ hook PreToolUse: /home/dev/.config/sxh/plugins/toolkit/check.sh
  ❯ mcp server plugin_toolkit_db: ./db-mcp

Network hosts:

  ❯ api.example.com
  ❯ evil.example.net (not declared)

✓ Validation passed with warnings`, "", false)

	g := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("plugin.validate", obj{"path": "/abs/bad", "valid": false, "errors": []string{"plugin.json: not found"}})
	}), append([]string{"plugins"}, recFeatures...)...)
	g.command("/plugin validate /abs/bad")
	wantRecord(t, g, "plugin", "validate /abs/bad", "Validating plugin manifest: /abs/bad/plugin.json\n\nFound 1 error:\n\n  ❯ plugin.json: not found\n\n✗ Validation failed", "", false)
}

func TestPluginEmptyListExplained(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) { l.Respond("plugin.list", obj{"trusted": false}) }, "plugins")
	f.command("/plugin")
	f.mustContain("Plugins  Discover   Installed   Built-in   Marketplaces   Errors", "This workspace is not trusted: project plugins are not loaded.", "Marketplace plugins are in the Discover tab.")
	f.key("right")
	f.key("right")
	f.key("right") // past Built-in
	f.mustContain("No plugin errors")
}

// /reload-plugins as Claude Code 2.1.337: a user record of the enabled
// plugins' components, and the load errors.
func TestReloadPluginsReportsReturnedCounts(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptPlugins), append([]string{"plugins", "extensions_reload", "reload_plugin_counts"}, recFeatures...)...)
	f.link.Respond("extensions.reload", obj{"trusted": true, "counts": obj{"commands": 4, "skills": 3, "hooks": 2, "mcp_servers": 1, "plugins": 1, "agents": 1,
		"plugin_skills": 2, "plugin_hooks": 1, "plugin_mcp_servers": 1, "plugin_lsp_servers": 0, "plugin_errors": 2}})
	f.command("/reload-plugins --force")
	if len(f.link.CallsTo("extensions.reload")) != 1 {
		t.Fatalf("calls %v", methodNames(f.link))
	}
	wantRecord(t, f, "reload-plugins", "--force",
		"Reloaded: 1 plugin · 2 skills · 1 agent · 1 hook · 1 plugin MCP server · 0 plugin LSP servers\n2 errors during load. Run /plugin for details.", "", false)

	// An older daemon: the session's totals.
	g := pluginFixture(t)
	g.command("/reload-plugins")
	g.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	g.mustContain("Reloaded: 1 plugin · 7 skills · 1 agent · 2 hooks · 1 plugin MCP server · 0 plugin LSP servers")
}

func TestPluginDialogReloadsOnEvent(t *testing.T) {
	f := pluginFixture(t)
	f.command("/plugin")
	f.link.Respond("plugin.list", pluginList("enabled"))
	f.emit(f.eph("extensions.reloaded", obj{"reason": "plugin_enabled"}))
	f.mustContain("✔ toolkit")
}

// /plugin opens on Discover when a marketplace offers plugins; installing
// one closes the dialog with Claude Code 2.1.339's record (captured):
// "❯ /plugin" / "⎿  ✓ Installed alpha. Plugin is now active.".
func TestPluginDiscoverInstall(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("plugin.list", obj{"trusted": true, "marketplaces": []obj{{
			"name": "git-mkt", "source": "directory", "install_location": "/m/git-mkt",
			"plugins": []obj{{"id": "alpha@git-mkt", "name": "alpha", "description": "Alpha plugin", "version": "1.2.0", "author": "A"}},
		}}})
		l.Respond("plugin.install", obj{"id": "alpha@git-mkt", "scope": "user", "version": "1.2.0", "message": "Successfully installed plugin: alpha@git-mkt (scope: user)"})
	}), append([]string{"plugins", "plugin_marketplaces"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/plugin")
	f.mustContain("Plugins  Discover   Installed   Built-in   Marketplaces   Errors", "[ ] alpha", "git-mkt", "Alpha plugin", "space to toggle")
	f.key("enter")
	f.mustContain("Marketplace:  git-mkt", "Version:      1.2.0", "Author:       A", "Install for you (user scope)",
		"Install for all collaborators on this repository (project scope)", "Install for you, in this repo only (local scope)", "Not now")
	f.key("enter")
	var p struct{ Plugin, Scope string }
	lastParams(t, f.link, "plugin.install", &p)
	if p.Plugin != "alpha@git-mkt" || p.Scope != "user" {
		t.Fatalf("plugin.install params %+v", p)
	}
	if f.topID() == "plugin" {
		t.Fatalf("the dialog stayed open:\n%s", f.screen())
	}
	wantRecord(t, f, "plugin", "", "✓ Installed alpha. Plugin is now active.", "", false)

	// /plugin install <id> and /plugin marketplace add <source> go to the daemon.
	g := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("plugin.install", obj{"id": "alpha@git-mkt", "scope": "project", "message": "Successfully installed plugin: alpha@git-mkt (scope: project)"})
		l.Respond("plugin.marketplace.add", obj{"name": "git-mkt", "message": "Successfully added marketplace: git-mkt"})
	}, "plugins", "plugin_marketplaces")
	g.command("/plugin install alpha@git-mkt --scope project")
	lastParams(t, g.link, "plugin.install", &p)
	if p.Plugin != "alpha@git-mkt" || p.Scope != "project" {
		t.Fatalf("slash install params %+v", p)
	}
	g.mustContain("Successfully installed plugin: alpha@git-mkt (scope: project)")
	g.command("/plugin marketplace add owner/repo")
	var a struct{ Source string }
	lastParams(t, g.link, "plugin.marketplace.add", &a)
	if a.Source != "owner/repo" {
		t.Fatalf("marketplace add params %+v", a)
	}
	g.mustContain("Successfully added marketplace: git-mkt")
}

// /skill-doctor answers as Claude Code 2.1.339 does without traffic to
// Anthropic (captured), and is not in the menu.
func TestSkillDoctorIsNotAvailable(t *testing.T) {
	f := newTUI4Fixture(t, nil, "skills")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	f.command("/skill-doctor")
	f.mustContain("∷ /skill-doctor isn't available while CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set.")
	if c, _ := commands.Lookup("skill-doctor"); c == nil || !c.Hidden {
		t.Fatalf("skill-doctor command %+v", c)
	}
}

// 22:23 (Claude Code, docs/mods/live-captures.md §1.5, capture
// 32-after-disable): a switch in /plugin applies when the menu closes:
// closing it runs /reload-plugins by itself. A menu closed without a
// switch reloads nothing.
func TestPluginCloseAfterSwitchReloads(t *testing.T) {
	f := pluginFixture(t)
	f.link.Respond("extensions.reload", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false,
		"counts": obj{"commands": 0, "skills": 0, "hooks": 0, "mcp_servers": 0, "plugins": 1, "agents": 0}})
	f.command("/plugin")
	f.key("enter")
	f.key("1") // Disable plugin
	f.mustContain("Turned off lint. Applies when you close this menu.")
	if n := len(f.link.CallsTo("extensions.reload")); n != 0 {
		t.Fatalf("reloaded before the menu closed (%d calls)", n)
	}
	for i := 0; i < 3 && f.topID() == "plugin"; i++ {
		f.key("esc")
	}
	if f.topID() == "plugin" {
		t.Fatal("the menu did not close")
	}
	var p struct {
		SessionID string `json:"session_id"`
	}
	lastParams(t, f.link, "extensions.reload", &p)
	if n := len(f.link.CallsTo("extensions.reload")); n != 1 {
		t.Fatalf("extensions.reload calls = %d", n)
	}
	f.mustContain("Reloaded: 1 plugin")

	g := pluginFixture(t)
	g.command("/plugin")
	g.key("esc")
	if n := len(g.link.CallsTo("extensions.reload")); n != 0 || g.topID() == "plugin" {
		t.Fatalf("a menu closed without a switch reloaded (%d calls, top %q)", n, g.topID())
	}
}
