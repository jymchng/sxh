package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// /plugin's Installed tab as Claude Code 2.1.339: the MCP servers and
// skills of the session next to the plugins, with Enter and Space on
// each kind of row.
func installedTabFixture(t *testing.T) *fixture {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptPlugins(l)
		l.Respond("mcp.list", obj{"trusted": true, "servers": []obj{
			{"name": "db", "scope": "user", "source": "/home/dev/.sxh.json", "transport": "stdio", "summary": "db-mcp --ro",
				"status": "connected", "enabled": true, "tools": []obj{{"name": "query"}}},
			{"name": "broken", "scope": "local", "transport": "stdio", "summary": "nope", "status": "failed", "enabled": true, "error": "spawn nope: not found"},
		}})
		l.Respond("skills.list", obj{"trusted": true, "skills": []obj{
			{"name": "greet", "description": "Greet the user warmly by name when they say hello.", "scope": "user", "source": "user",
				"dir": "/home/dev/.sxh/skills/greet", "usage_count": 2, "last_used_at": fixedNow.Add(-2 * time.Hour).UnixMilli(),
				"model_invocable": true, "user_invocable": true},
		}})
		l.Respond("mcp.set_enabled", obj{"name": "db", "status": "disabled", "enabled": false})
		l.Respond("settings.update", obj{})
	}, "plugins", "mcp", "skills", "settings", "skill_usage")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	return f
}

func TestPluginInstalledTabListsServersAndSkills(t *testing.T) {
	f := installedTabFixture(t)
	f.command("/plugin")
	f.mustContain("Needs attention", "✘ broken", "MCP     failed", "User", "✔ db", "Skills", "✔ greet",
		"Skill   user · ~14 tok · 2× today")
	// Enter on a server: Claude Code's MCP server view.
	f.typeText("db")
	f.key("enter")
	f.mustContain("MCP server", "✔ connected", "db-mcp --ro", "1 tool", "View tools", "Reconnect", "Disable in this project")
	f.key("esc")
	f.key("esc") // clears the search
	// Space on a server turns it off (mcp.set_enabled).
	f.typeText("db")
	f.key("space")
	if p := rpcParams(t, f, "mcp.set_enabled", 0); p["name"] != "db" || p["enabled"] != false {
		t.Fatalf("mcp.set_enabled %v", p)
	}
	f.key("esc")
	// Space on a skill writes its next state at once.
	f.typeText("greet")
	f.key("space")
	p := rpcParams(t, f, "settings.update", 0)
	if p["scope"] != "local" || p["key"] != "skillOverrides.greet" || p["value"] != "name-only" {
		t.Fatalf("settings.update %v", p)
	}
	f.mustContain("● greet", "name-only · user")
	f.key("enter")
	f.mustContain("Source:", "user · ~14 tokens", "Usage:", "2× · last used today", "State:", "✔ name-only")
	if n := len(f.link.CallsTo("skills.list")); n < 2 {
		t.Fatalf("skills.list read %d times, want a re-read after the write", n)
	}
	if strings.Contains(f.screen(), "failed:") {
		t.Fatalf("unexpected failure:\n%s", f.screen())
	}
}

// Without the mcp and skills features the tab lists plugins only.
func TestPluginInstalledTabWithoutServersAndSkills(t *testing.T) {
	f := pluginFixture(t)
	f.command("/plugin")
	if n := len(f.link.CallsTo("mcp.list")) + len(f.link.CallsTo("skills.list")); n != 0 {
		t.Fatalf("read %d lists the daemon does not serve", n)
	}
}
