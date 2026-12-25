package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/profilepick"
)

// /profile (CFG-15): the picker lists profiles by scope with the active
// one marked, switches through session.configure {profile}, clears with
// "No profile", and shows a profile's file; /status names the profile.

func scriptProfiles(l *daemonlink.FakeLink) {
	l.Respond("profiles.list", obj{
		"trusted": true, "active": "review", "default": "base",
		"user_dir": "/home/dev/.config/sxh/profiles", "project_dir": "/home/dev/src/calc/.sxh/profiles",
		"profiles": []obj{
			{"name": "release", "scope": "project", "path": "/home/dev/src/calc/.sxh/profiles/release.json", "description": "Release work\x1b[31m", "valid": true},
			{"name": "base", "scope": "user", "path": "/home/dev/.config/sxh/profiles/base.json", "description": "Everyday", "valid": true},
			{"name": "old", "scope": "user", "path": "/home/dev/.config/sxh/profiles/old.json", "valid": false, "error": "old.json:3:12: model: must be a string"},
			{"name": "release", "scope": "user", "path": "/home/dev/.config/sxh/profiles/release.json", "valid": true, "shadowed": true},
			{"name": "review", "scope": "user", "path": "/home/dev/.config/sxh/profiles/review.json", "description": "Review only", "valid": true},
		},
	})
	l.Respond("profiles.get", obj{
		"profile":     obj{"name": "review", "scope": "user", "path": "/home/dev/.config/sxh/profiles/review.json", "valid": true},
		"active":      true,
		"text":        "{\n  \"description\": \"Review only\",\n  \"model\": \"gpt-6-luna\"\n}\n",
		"diagnostics": []obj{{"severity": "warning", "message": "hooks are not run from a profile", "key": "hooks", "line": 4}},
	})
}

func profilesFixture(t *testing.T) *fixture { return newTUI4Fixture(t, scriptProfiles, "profiles") }

func TestProfilePickerListsAndSwitches(t *testing.T) {
	f := profilesFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/profile")
	if f.topID() != profilepick.ID {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Profile", "No profile", "Project profiles", "release", "Release work", "User profiles",
		"base", "default · Everyday", "old", "invalid", "shadowed by the project profile", "❯ ✔ review", "active · Review only")
	if s := f.screen(); strings.Contains(s, "[31m") {
		t.Fatalf("daemon text not sanitised:\n%s", s)
	}
	// Up to the project profile "release": details, then switch.
	f.key("up")
	f.key("up")
	f.key("up")
	f.key("up")
	f.key("enter")
	f.mustContain("Scope", "project", "/home/dev/src/calc/.sxh/profiles/release.json", "Switch to release", "Show settings", "Back")
	f.key("enter")
	if ch := configureChanges(t, f.link); ch["profile"] != "release" {
		t.Fatalf("changes %v", ch)
	}
	if f.topID() != "" || f.toastText() != "Switched to profile release · applies from the next tool call" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
}

func TestProfilePickerNoneAndInvalid(t *testing.T) {
	f := profilesFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/profile")
	// The invalid profile offers no switch.
	f.key("up")
	f.key("up")
	f.key("enter")
	f.mustContain("old.json:3:12: model: must be a string", "Show settings")
	if strings.Contains(f.screen(), "Switch to old") {
		t.Fatalf("an invalid profile offers a switch:\n%s", f.screen())
	}
	f.key("esc")
	for i := 0; i < 5; i++ {
		f.key("up")
	}
	f.key("enter") // No profile
	if ch := configureChanges(t, f.link); ch["profile"] != "" {
		t.Fatalf("changes %v", ch)
	}
	if f.toastText() != "Stopped using a profile · applies from the next tool call" {
		t.Fatalf("toast %q", f.toastText())
	}
}

func TestProfileArgumentsAndShow(t *testing.T) {
	f := profilesFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/profile base")
	if ch := configureChanges(t, f.link); ch["profile"] != "base" {
		t.Fatalf("changes %v", ch)
	}
	f.command("/profile none")
	if ch := configureChanges(t, f.link); ch["profile"] != "" {
		t.Fatalf("changes %v", ch)
	}
	f.command("/profile show")
	if f.topID() != profilepick.ShowID {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Profile review", "user profile · active", `"model": "gpt-6-luna"`, "hooks are not run from a profile (hooks, line 4)")
	calls := f.link.CallsTo("profiles.get")
	var p struct{ Name string }
	if len(calls) != 1 || daemonlink.Params(calls[0], &p) != nil || p.Name != "review" {
		t.Fatalf("profiles.get calls %+v", calls)
	}
	f.key("esc")
	f.command("/profile a b")
	if !strings.Contains(f.toastText(), "Usage: /profile") {
		t.Fatalf("toast %q", f.toastText())
	}
	// Without the gate the command is unavailable and calls nothing.
	g := newTUI4Fixture(t, scriptProfiles)
	g.command("/profile")
	if len(g.link.CallsTo("profiles.list")) != 0 || g.topID() == profilepick.ID {
		t.Fatalf("closed gate: top %q calls %v", g.topID(), methodNames(g.link))
	}
}

func TestStatusNamesTheProfile(t *testing.T) {
	scopes := func(extra ...obj) func(l *daemonlink.FakeLink) {
		return func(l *daemonlink.FakeLink) {
			s := []obj{
				{"scope": "user", "exists": true, "loaded": true},
				{"scope": "project", "exists": true, "loaded": false, "skipped": "excluded by setting sources"},
			}
			l.Respond("settings.get", obj{"profile": "review", "scopes": append(s, extra...)})
		}
	}
	f := newTUI4Fixture(t, scopes(obj{"scope": "profile", "exists": true, "loaded": true, "profile": "review", "profile_scope": "user"},
		obj{"scope": "flag", "exists": true, "loaded": true}), "settings")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/status")
	f.mustContain("Setting sources:", "User settings, Profile review (user), Command line arguments")
	if strings.Contains(f.screen(), "Project settings") {
		t.Fatalf("an excluded source is listed:\n%s", f.screen())
	}
	g := newTUI4Fixture(t, scopes(), "settings")
	g.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	g.command("/status")
	g.mustContain("System diagnostics", "Profile review (missing: it applies nothing)")
}

// TestStatusPermissionRulesRow (OWN-120): under the managed setting
// allowManagedPermissionRulesOnly the Status tab has Claude Code
// 2.1.337's row "Permission rules" after the setting sources, with the
// commands and skills whose allowed-tools the session ignored
// (commands.list permission_rules); without the setting, or on a daemon
// that does not answer it, there is no row.
func TestStatusPermissionRulesRow(t *testing.T) {
	with := func(rules obj) func(l *daemonlink.FakeLink) {
		return func(l *daemonlink.FakeLink) {
			l.Respond("settings.get", obj{"scopes": []obj{{"scope": "managed", "exists": true, "loaded": true}}})
			r := obj{"commands": []obj{}}
			if rules != nil {
				r["permission_rules"] = rules
			}
			l.Respond("commands.list", r)
		}
	}
	f := newTUI4Fixture(t, with(obj{"managed_only": true, "allowed_tools_ignored": []string{"/deploy (project)", "/fmt (user)"}}), "settings", "managed_rules_status")
	f.send(tea.WindowSizeMsg{Width: 160, Height: 50})
	f.command("/status")
	f.mustContain("Setting sources:", "Permission rules:",
		"Managed settings only (allowManagedPermissionRulesOnly), allowed-tools ignored this session: /deploy (project), /fmt (user)")
	scr := f.screen()
	if strings.Index(scr, "Permission rules:") < strings.Index(scr, "Setting sources:") || strings.Index(scr, "Permission rules:") > strings.Index(scr, "Auto mode server:") {
		t.Fatalf("the row is not between the setting sources and the auto mode server:\n%s", scr)
	}
	g := newTUI4Fixture(t, with(obj{"managed_only": true, "allowed_tools_ignored": []string{}}), "settings", "managed_rules_status")
	g.send(tea.WindowSizeMsg{Width: 160, Height: 50})
	g.command("/status")
	g.mustContain("Permission rules:", "Managed settings only (allowManagedPermissionRulesOnly)")
	if strings.Contains(g.screen(), "allowed-tools ignored") {
		t.Fatalf("nothing was ignored:\n%s", g.screen())
	}
	for name, h := range map[string]*fixture{
		"setting off": newTUI4Fixture(t, with(nil), "settings", "managed_rules_status"),
		"old daemon":  newTUI4Fixture(t, with(obj{"managed_only": true}), "settings"),
	} {
		h.send(tea.WindowSizeMsg{Width: 160, Height: 50})
		h.command("/status")
		h.mustContain("Setting sources:")
		if strings.Contains(h.screen(), "Permission rules") {
			t.Fatalf("%s: a Permission rules row:\n%s", name, h.screen())
		}
	}
}

// TestStatusMCPCountLeavesOutIDE (OWN-120): the Status tab's "MCP
// servers" row counts the servers without the connected editor's "ide"
// (Claude Code 2.1.337 `yLl`), and there is no row when it is the only
// server.
func TestStatusMCPCountLeavesOutIDE(t *testing.T) {
	editor := obj{"name": "ide", "scope": "dynamic", "transport": "ws", "status": "connected", "enabled": true}
	with := func(servers ...obj) func(l *daemonlink.FakeLink) {
		return func(l *daemonlink.FakeLink) {
			l.Respond("mcp.list", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false, "servers": servers})
		}
	}
	f := newTUI4Fixture(t, with(editor,
		obj{"name": "github", "status": "connected", "enabled": true},
		obj{"name": "notes", "status": "failed", "enabled": true}), "mcp")
	f.send(tea.WindowSizeMsg{Width: 160, Height: 50})
	f.command("/status")
	f.mustContain("MCP servers:", "1 connected, 1 failed")
	f.mustNotContain("2 connected")
	g := newTUI4Fixture(t, with(editor), "mcp")
	g.send(tea.WindowSizeMsg{Width: 160, Height: 50})
	g.command("/status")
	g.mustContain("Version:")
	g.mustNotContain("MCP servers:")
}

// TestPluginInstallTypedFlag (OWN-120): `/plugin install <id>` tells the
// daemon that the person typed the plugin's name (Claude Code 2.1.337
// `typed: gg()`; the daemon marks it in a restricted session); a daemon
// without the feature does not get the field.
func TestPluginInstallTypedFlag(t *testing.T) {
	respond := func(l *daemonlink.FakeLink) {
		l.Respond("plugin.install", obj{"id": "alpha@git-mkt", "scope": "user", "message": "Successfully installed plugin: alpha@git-mkt (scope: user)"})
	}
	f := newTUI4Fixture(t, respond, "plugins", "plugin_marketplaces", "plugin_typed_install")
	f.command("/plugin install alpha@git-mkt")
	f.mustContain("Successfully installed plugin: alpha@git-mkt")
	if p := f.lastCall("plugin.install"); p["typed"] != true || p["plugin"] != "alpha@git-mkt" {
		t.Fatalf("params = %v", p)
	}
	g := newTUI4Fixture(t, respond, "plugins", "plugin_marketplaces")
	g.command("/plugin install alpha@git-mkt")
	g.mustContain("Successfully installed plugin: alpha@git-mkt")
	if p := g.lastCall("plugin.install"); p["typed"] != nil {
		t.Fatalf("an older daemon got typed: %v", p)
	}
}
