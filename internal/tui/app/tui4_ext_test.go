package app

import (
	"errors"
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
				{"name": "sum", "tool_name": "mcp__test__sum", "description": "Add numbers", "read_only_hint": true},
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

func mcpFixture(t *testing.T) *fixture { return newFixtureWith(t, scriptMCP, "mcp") }

func TestGoldenMCPList(t *testing.T) {
	goldens(t, "mcp-list", mcpFixture, func(f *fixture) {
		f.command("/mcp")
		f.key("down")
	})
}

func TestGoldenMCPDetail(t *testing.T) {
	goldens(t, "mcp-detail", mcpFixture, func(f *fixture) {
		f.command("/mcp")
		f.key("enter")
	})
}

func TestGoldenMCPApproval(t *testing.T) {
	goldens(t, "mcp-approval", mcpFixture, func(f *fixture) {
		f.command("/mcp")
		f.key("down")
		f.key("enter")
	})
}

func TestMCPListGroupsServersByScope(t *testing.T) {
	f := mcpFixture(t)
	f.command("/mcp")
	if f.topID() != "mcp" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("MCP servers · 5 servers",
		"Project MCPs (/home/dev/src/calc/.mcp.json)", "✔ test", "2 tools · connected", "⚠ db", "pending approval",
		"User MCPs (config:mcp.servers)", "✘ github", "failed · connect: connection refused", "◯ notes", "disabled",
		"Plugin MCPs (plugin:toolkit)", "plugin_toolkit_db", "not started", "1 problem")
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

func TestMCPDetailShowsToolsAndRestarts(t *testing.T) {
	f := mcpFixture(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 50})
	f.command("/mcp")
	f.key("enter") // test
	f.mustContain("test-server 1.0", "stdio · ./tools/mcp --stdio", "✔ connected", "Tools (2)", "echo", "Echo text", "read-only hint",
		"Prompts (1)", "/mcp__test__greet <who>", "Resources (1)", "@test:test://hello", "1. Restart (reconnect now)", "2. Disable", "3. Back")
	f.key("esc") // back to the list, not closed
	if f.topID() != "mcp" {
		t.Fatal("Esc in the detail closed the dialog")
	}
	f.mustContain("MCP servers · 5 servers")
	f.key("j")
	f.key("j") // github (failed)
	f.key("enter")
	f.mustContain("Error: connect: connection refused", "3 restarts · next retry 2026-12-02T10:00:08Z")
	f.key("enter") // Restart
	var p struct {
		SessionID, Name string
	}
	lastParams(t, f.link, "mcp.restart", &p)
	if p.Name != "github" {
		t.Fatalf("restart params %+v", p)
	}
	f.mustContain("github: connected · 1 tool")
	if n := len(f.link.CallsTo("mcp.list")); n != 2 {
		t.Fatalf("mcp.list calls %d, want a reload after the action", n)
	}
}

func TestMCPEnableDisableFromDetail(t *testing.T) {
	f := mcpFixture(t)
	f.command("/mcp")
	for i := 0; i < 3; i++ {
		f.key("down")
	}
	f.key("enter") // notes (disabled): no restart action
	f.mustContain("1. Enable", "2. Back")
	if strings.Contains(f.screen(), "Restart") {
		t.Fatalf("restart offered for a gated server:\n%s", f.screen())
	}
	f.key("1")
	var p struct {
		Name    string
		Enabled bool
	}
	lastParams(t, f.link, "mcp.set_enabled", &p)
	if p.Name != "notes" || !p.Enabled {
		t.Fatalf("params %+v", p)
	}
	f.mustContain("notes: not started")
}

func TestMCPApprovalChoices(t *testing.T) {
	for _, tc := range []struct {
		keys          []string
		approved, all bool
	}{
		{[]string{"enter"}, false, false}, // default: continue without
		{[]string{"1"}, true, false},
		{[]string{"up", "enter"}, true, true},
	} {
		f := mcpFixture(t)
		f.command("/mcp")
		f.key("down")
		f.key("enter") // db (pending approval)
		f.mustContain("1. Use this MCP server", "2. Use this and all future MCP servers in this project", "❯ 3. Continue without using this MCP server")
		for _, k := range tc.keys {
			f.key(k)
		}
		var p struct {
			Name          string
			Approved, All bool
		}
		lastParams(t, f.link, "mcp.approve", &p)
		if p.Name != "db" || p.Approved != tc.approved || p.All != tc.all {
			t.Fatalf("keys %v: params %+v", tc.keys, p)
		}
	}
}

func TestMCPActionErrorIsShown(t *testing.T) {
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
		scriptMCP(l)
		l.Handle("mcp.restart", func(any) (any, error) { return nil, errors.New("forbidden: controller role required") })
	}, "mcp")
	f.command("/mcp")
	f.key("enter")
	f.key("enter")
	f.mustContain("mcp.restart failed: forbidden: controller role required")
	if n := len(f.link.CallsTo("mcp.list")); n != 1 {
		t.Fatalf("list reloaded after a failed action (%d calls)", n)
	}
	f.key("down") // the message goes with the next key
	if strings.Contains(f.screen(), "mcp.restart failed") {
		t.Fatal("flash not cleared")
	}
}

func TestMCPSubcommands(t *testing.T) {
	f := mcpFixture(t)
	f.command("/mcp reconnect github")
	var p struct {
		Name    string
		Enabled *bool
	}
	lastParams(t, f.link, "mcp.restart", &p)
	if p.Name != "github" || f.topID() != "notice" {
		t.Fatalf("params %+v top %q", p, f.topID())
	}
	f.mustContain("⎿  MCP server github: connected · 1 tool")
	f.command("/mcp enable notes")
	lastParams(t, f.link, "mcp.set_enabled", &p)
	if p.Name != "notes" || p.Enabled == nil || !*p.Enabled {
		t.Fatalf("enable params %+v", p)
	}
	f.command("/mcp disable notes")
	lastParams(t, f.link, "mcp.set_enabled", &p)
	if *p.Enabled {
		t.Fatalf("disable params %+v", p)
	}
	for _, bad := range []string{"/mcp reconnect", "/mcp frobnicate x"} {
		f.command(bad)
		if !strings.Contains(f.toastText(), "Usage: /mcp") {
			t.Fatalf("%s: toast %q", bad, f.toastText())
		}
	}
}

func TestMCPSubcommandFailures(t *testing.T) {
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
		l.Handle("mcp.set_enabled", func(any) (any, error) { return nil, errors.New("not found: no such server") })
		l.Respond("mcp.restart", obj{"name": "github", "status": "failed", "error": "exit status 1"})
	}, "mcp")
	f.command("/mcp disable nope")
	if !strings.Contains(f.toastText(), "mcp.set_enabled failed: not found: no such server") || f.topID() != "" {
		t.Fatalf("toast %q top %q", f.toastText(), f.topID())
	}
	// A failed reconnect is a result, not an RPC error: reported as failed.
	f.command("/mcp reconnect github")
	f.mustContain("MCP server github: failed · exit status 1")
	// mcp.list itself failing opens nothing.
	f.command("/mcp")
	if f.topID() == "mcp" || !strings.Contains(f.toastText(), "mcp.list failed") {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
}

func TestMCPEmptyListExplained(t *testing.T) {
	for _, tc := range []struct {
		state obj
		want  string
	}{
		{obj{"trusted": false, "off": false}, "This workspace is not trusted: project servers (.mcp.json) are not loaded."},
		{obj{"trusted": true, "off": true}, "Extensions are off for this session (--bare): nothing is loaded."},
		{obj{"trusted": true, "off": false}, "No MCP servers are configured."},
	} {
		f := newFixtureWith(t, func(l *daemonlink.FakeLink) { l.Respond("mcp.list", tc.state) }, "mcp")
		f.command("/mcp")
		f.mustContain("MCP servers · 0 servers", tc.want)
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
	f.mustContain("MCP servers · 1 server", "✘ test", "failed · pipe closed")
}

func TestMCPGateClosed(t *testing.T) {
	g := newFixtureWith(t, nil)
	g.command("/mcp")
	if g.topID() != "" || !strings.Contains(g.toastText(), "needs sxhd mcp support") {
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
			{"event": "PreToolUse", "matcher": "execute_shell", "command": "~/.config/sxh/hooks/check.sh", "timeout_ms": 5000, "scope": "user", "source": "config:hooks"},
			{"event": "PreToolUse", "matcher": "", "command": "./scripts/guard.sh --strict\x1b[2J", "timeout_ms": 60000, "scope": "project", "source": ".sxh/settings.json"},
			{"event": "UserPromptSubmit", "matcher": "", "command": "echo prompt >> log.txt", "scope": "plugin", "source": "plugin:toolkit"},
		}})
}

func hooksFixture(t *testing.T) *fixture { return newFixtureWith(t, scriptHooks, "hooks") }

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

func TestHooksListAndDetailAreReadOnly(t *testing.T) {
	f := hooksFixture(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/hooks")
	if f.topID() != "hooks" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Hooks", "3 hooks on 2 events", "PreToolUse", "[User] ~/.config/sxh/hooks/check.sh", "execute_shell · command",
		"[Project] ./scripts/guard.sh --strict", "(all) · command", "UserPromptSubmit", "[Plugin] echo prompt >> log.txt")
	if strings.Contains(f.screen(), "[2J") {
		t.Fatalf("command not sanitised:\n%s", f.screen())
	}
	f.key("down")
	f.key("enter")
	f.mustContain("PreToolUse hook", "Scope:", "Project", "Source:", ".sxh/settings.json", "Matcher:", "(all)", "Timeout:", "1m 0s",
		"Command", "./scripts/guard.sh --strict", "To change or remove this hook, edit .sxh/settings.json in this",
		"1. Back to the hook list")
	f.key("enter") // Back
	f.mustContain("3 hooks on 2 events")
	f.key("down")
	f.key("enter")
	f.mustContain("UserPromptSubmit hook", "edit the plugin that provides it (plugin:toolkit)")
	f.key("esc")
	f.key("up")
	f.key("up")
	f.key("enter")
	f.mustContain("edit the sxhd configuration (hooks.PreToolUse)", "Timeout:", "5s")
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

func TestHooksEmptyGateAndError(t *testing.T) {
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
		l.Respond("hooks.list", obj{"trusted": false, "events": []string{"PreToolUse", "Stop"}})
	}, "hooks")
	f.command("/hooks")
	f.mustContain("0 hooks on 0 events", "This workspace is not trusted: project hooks (.sxh/settings.json) are not",
		"No hooks are configured. Events: PreToolUse, Stop.")

	g := newFixtureWith(t, nil)
	g.command("/hooks")
	if g.topID() != "" || !strings.Contains(g.toastText(), "needs sxhd hooks support") {
		t.Fatalf("closed gate: top %q toast %q", g.topID(), g.toastText())
	}

	e := newFixtureWith(t, func(l *daemonlink.FakeLink) {
		l.Handle("hooks.list", func(any) (any, error) { return nil, errors.New("not found: unknown session") })
	}, "hooks")
	e.command("/hooks")
	if e.topID() != "" || !strings.Contains(e.toastText(), "hooks.list failed: not found: unknown session") {
		t.Fatalf("error: top %q toast %q", e.topID(), e.toastText())
	}
}

func TestHooksReloadOnExtensionsReloaded(t *testing.T) {
	f := hooksFixture(t)
	f.command("/hooks")
	f.link.Respond("hooks.list", obj{"trusted": true, "hooks": []obj{{"event": "Stop", "command": "say done", "scope": "user", "source": "config:hooks"}}})
	f.emit(f.eph("extensions.reloaded", obj{"reason": "reload"}))
	f.mustContain("1 hook on 1 event", "[User] say done")
}
