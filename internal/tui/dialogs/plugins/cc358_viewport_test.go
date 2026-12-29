package plugins

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	skillsdlg "github.com/sxh-io/sxh/internal/tui/dialogs/skills"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The fixture of the 2.1.358 captures (cc-2.1.358/extensions-tui): the
// plugin alpha with a failed server, the local servers bad (failed) and
// srv, the user server usrv, three skills and the project command pc.
func fixture358(t *testing.T) (*Dialog, dialogs.Env) {
	t.Helper()
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(),
		Now:  time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC),
		Gate: func(name string) bool { return name == "skill_usage" }}
	d := New(List{State: kit.State{Trusted: true}, Plugins: []Plugin{{Contents: Contents{Name: "alpha", Version: "1.2.3"}, Scope: "user", Status: "enabled", Marketplace: "localmk"}}})
	d.Tabs.Index = tabInstalled
	var servers []mcpdlg.Server
	if err := json.Unmarshal([]byte(`[
	  {"name": "bad", "scope": "local", "transport": "stdio", "status": "failed", "enabled": true},
	  {"name": "srv", "scope": "local", "transport": "stdio", "status": "connected", "enabled": true},
	  {"name": "usrv", "scope": "user", "transport": "stdio", "status": "connected", "enabled": true},
	  {"name": "plugin_alpha_asrv", "scope": "plugin", "plugin": "alpha", "transport": "stdio", "status": "failed", "enabled": true}
	]`), &servers); err != nil {
		t.Fatal(err)
	}
	d.SetServers(servers)
	l := skillsdlg.SkillList{
		Skills: []skillsdlg.Skill{
			{Name: "named", DisplayName: "other-name", Description: "Folder named, name says other", Scope: "project", Source: "project"},
			{Name: "pskill", Description: "Project skill with args", Scope: "project", Source: "project"},
			{Name: "uskill", Description: "User skill", Scope: "user", Source: "user"},
		},
		Commands: []skillsdlg.Skill{{Name: "pc", Description: "Project command", Scope: "project", Source: "project"}},
	}
	d.SetSkills(l.WithCommands())
	return d, env
}

func pane(d *Dialog, env dialogs.Env, w, h int) string {
	var out []string
	for _, l := range d.View(env, w, h) {
		out = append(out, strings.TrimRight(term.StripANSI(l), " "))
	}
	return strings.Join(out, "\n")
}

// Claude Code 2.1.358 at 80x24 (live, captures cc.80.24.t3-inst-*): the
// pane is 19 lines, the list a window of 12 of them with its blank
// lines kept; the last line gives way to "↓ N more", then the first to
// "↑ N more", N counting rows. The footer drops what does not fit. The
// name column and the count of built-in plugins are sxh's own.
func TestInstalledTabWindowAt80x24(t *testing.T) {
	d, env := fixture358(t)
	want := `▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔
  Plugins  Discover   Installed   Built-in   Marketplaces   Errors

  ⌕ Search installed items…

    Needs attention
  ❯ ✘ bad                MCP     failed
    ✘ asrv               MCP     failed · from alpha

    Local
    ✔ srv                MCP

    User
    ✔ alpha              Plugin  localmk
    ✔ usrv               MCP

    ↓ 5 more

  space to toggle · f to favorite · / to search · esc to close`
	if got := pane(d, env, 80, 19); got != want {
		t.Fatalf("Installed at 80x24:\n%s\nwant:\n%s", got, want)
	}
	down := func(n int) {
		for i := 0; i < n; i++ {
			d.HandleAction(env, keymap.SelectNext, "down")
		}
	}
	down(5)
	want = `    ↑ 2 more

    Local
    ✔ srv                MCP

    User
    ✔ alpha              Plugin  localmk
    ✔ usrv               MCP

    Skills
  ❯ ✔ other-name         Skill   project · ~9 tok · never used
    ↓ 4 more

  space to toggle · f to favorite · / to search · esc to close`
	if got := pane(d, env, 80, 19); !strings.HasSuffix(got, "items…\n\n"+want) {
		t.Fatalf("five rows down:\n%s\nwant the end:\n%s", got, want)
	}
	down(2)
	if got := pane(d, env, 80, 19); !strings.Contains(got, "\n    ↑ 2 more\n    ✔ srv ") || !strings.Contains(got, "❯ ✔ pskill             Skill   project · ~8 tok · never used\n    ↓ 2 more\n") {
		t.Fatalf("seven rows down:\n%s", got)
	}
	down(2)
	want = `    ↑ 3 more
    User
    ✔ alpha              Plugin  localmk
    ✔ usrv               MCP

    Skills
    ✔ other-name         Skill   project · ~9 tok · never used
    ✔ pc                 Skill   project · ~5 tok · never used
    ✔ pskill             Skill   project · ~8 tok · never used
    ✔ uskill             Skill   user · ~4 tok · never used

  ❯ All 9 built-in plugins →

  ←/→ to switch · / to search · enter to select · esc to close`
	if got := pane(d, env, 80, 19); !strings.HasSuffix(got, "items…\n\n"+want) {
		t.Fatalf("on the last row:\n%s\nwant the end:\n%s", got, want)
	}
	// Enter on the last row is the Built-in tab.
	d.HandleAction(env, keymap.SelectAccept, "enter")
	if got := pane(d, env, 80, 19); d.Tabs.Index != tabBuiltin || !strings.Contains(got, "⌕ Search built-in plugins…\n\n    Interface\n  ❯ ✔ Example prompts") {
		t.Fatalf("enter on the built-in row:\n%s", got)
	}
}

// A pane with room draws the whole list, the full footer included.
func TestInstalledTabWholeAt120(t *testing.T) {
	d, env := fixture358(t)
	got := pane(d, env, 120, 40)
	mustShow(t, got, "    ✔ uskill             Skill   user · ~4 tok · never used\n\n    All 9 built-in plugins →\n\n"+
		"  ↑/↓ to navigate · ←/→ to switch · space to toggle · f to favorite · / to search · enter to select · esc to close")
	if strings.Contains(got, " more") {
		t.Fatalf("a count line in a list that fits:\n%s", got)
	}
}

// Claude Code 2.1.358 (live, 80 and 100 columns): the footers give up
// "↑/↓ to navigate", then "←/→ to switch", then "enter to select".
func TestFitHint(t *testing.T) {
	full := "↑/↓ to navigate · ←/→ to switch · space to toggle · f to favorite · / to search · enter to select · esc to close"
	for _, c := range []struct {
		hint string
		w    int
		want string
	}{
		{full, 120, full},
		{full, 100, "←/→ to switch · space to toggle · f to favorite · / to search · enter to select · esc to close"},
		{full, 80, "space to toggle · f to favorite · / to search · esc to close"},
		{"↑/↓ to navigate · ←/→ to switch · space to toggle · / to search · enter to select · esc to close", 80,
			"space to toggle · / to search · enter to select · esc to close"},
		{"↑/↓ to navigate · ←/→ to switch · u to update · d to remove · enter to select · esc to close", 80,
			"←/→ to switch · u to update · d to remove · enter to select · esc to close"},
		{"↑/↓ to navigate · ←/→ to switch · enter to select · esc to close", 80,
			"↑/↓ to navigate · ←/→ to switch · enter to select · esc to close"},
	} {
		if got := fitHint(c.hint, c.w); got != c.want {
			t.Errorf("fitHint at %d = %q, want %q", c.w, got, c.want)
		}
	}
}

// Claude Code 2.1.358 (live): "updated 42s ago" under a minute, "1m ago"
// after it.
func TestUpdatedAgoSeconds(t *testing.T) {
	now := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC)
	for age, want := range map[time.Duration]string{0: "0s ago", 42 * time.Second: "42s ago", 59 * time.Second: "59s ago",
		time.Minute: "1m ago", 2 * time.Hour: "2h ago"} {
		if got := updatedAgo(now.Add(-age).Format(time.RFC3339), now); got != want {
			t.Errorf("updatedAgo(%v) = %q, want %q", age, got, want)
		}
	}
}

// Claude Code 2.1.358 (live, captures cc.80.24.t3-mk-0 and -mk-2): the
// footer of the Marketplaces tab offers "u to update · d to remove" on
// a marketplace, not on "+ Add marketplace".
func TestMarketplacesFooterByRow(t *testing.T) {
	d, env := fixture358(t)
	d.Set(List{State: kit.State{Trusted: true}, Marketplaces: []Marketplace{{Name: "localmk"}}})
	d.Tabs.Index = tabMarkets
	d.HandleAction(env, keymap.SelectPrev, "up")
	if got := pane(d, env, 80, 19); !strings.HasSuffix(got, "\n  ↑/↓ to navigate · ←/→ to switch · enter to select · esc to close") {
		t.Fatalf("on Add marketplace:\n%s", got)
	}
	d.HandleAction(env, keymap.SelectNext, "down")
	if got := pane(d, env, 80, 19); !strings.HasSuffix(got, "\n  ←/→ to switch · u to update · d to remove · enter to select · esc to close") {
		t.Fatalf("on a marketplace:\n%s", got)
	}
}
