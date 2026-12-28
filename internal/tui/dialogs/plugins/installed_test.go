package plugins

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	skillsdlg "github.com/sxh-io/sxh/internal/tui/dialogs/skills"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The fixture of the 2.1.339 capture: a user plugin "hello" whose server
// "echoer" failed, a connected user server "srvone" and two user skills.
func installedFixture(t *testing.T) (*Dialog, dialogs.Env) {
	t.Helper()
	now := time.Date(2026, 12, 9, 17, 55, 0, 0, time.UTC)
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(), Now: now,
		Gate: func(name string) bool { return name == "skill_usage" }}
	d := New(List{Plugins: []Plugin{{Contents: Contents{Name: "hello", Version: "1.0.0"}, Scope: "user", Status: "enabled"}}})
	d.Tabs.Index = tabInstalled
	var servers []mcpdlg.Server
	if err := json.Unmarshal([]byte(`[
	  {"name": "plugin:hello:echoer", "scope": "plugin", "plugin": "hello", "transport": "stdio", "summary": "python3 srv.py",
	   "status": "failed", "enabled": true, "error": "connection timed out after 30000ms"},
	  {"name": "srvone", "scope": "user", "source": "/home/u/.sxh.json", "transport": "stdio", "summary": "python3 -I mcpsrv.py",
	   "status": "connected", "enabled": true,
	   "tools": [{"name": "ping", "description": "Reply with pong", "input_schema": {"type": "object", "properties": {"msg": {"type": "string", "description": "text"}}}}, {"name": "add"}]}
	]`), &servers); err != nil {
		t.Fatal(err)
	}
	d.SetServers(servers)
	d.SetSkills([]skillsdlg.Skill{
		{Name: "greet", Description: "Greet the user warmly by name when they say hello.", Scope: "user", Source: "user",
			Dir: "/home/u/.sxh/skills/greet", UsageCount: 1, LastUsedAt: now.Add(-time.Hour).UnixMilli()},
		{Name: "unused", Description: "A skill nobody has used yet, with a somewhat longer description to grow the token estimate past twenty tokens.",
			Scope: "user", Source: "user"},
		{Name: "wave", Description: "Wave.", Scope: "user", Source: "plugin:hello", Plugin: "hello"},
		{Name: "simplify", Description: "Built in.", Scope: "bundled", Source: "bundled"},
	})
	return d, env
}

func screen(d *Dialog, env dialogs.Env) string {
	return term.StripANSI(strings.Join(d.View(env, 120, 60), "\n"))
}

func mustShow(t *testing.T, s string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(s, w) {
			t.Fatalf("lacks %q:\n%s", w, s)
		}
	}
}

func space() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "} }

func TestInstalledTabListsServersAndSkills(t *testing.T) {
	d, env := installedFixture(t)
	s := screen(d, env)
	mustShow(t, s, "Needs attention", "✘ echoer", "MCP     failed · from hello",
		"User", "✔ hello", "Plugin  user", "✔ srvone", "Skills",
		"✔ greet", "Skill   user · ~14 tok · 1× today", "✔ unused", "Skill   user · ~29 tok · never used")
	if strings.Contains(s, "wave") || strings.Contains(s, "simplify") {
		t.Fatalf("a plugin's and the built-in skills are not listed:\n%s", s)
	}
	if strings.Index(s, "Needs attention") > strings.Index(s, "User") || strings.Index(s, "srvone") > strings.Index(s, "Skills") {
		t.Fatalf("group order:\n%s", s)
	}
}

func TestInstalledSkillTokensRound(t *testing.T) {
	if n := SkillTokens(skillsdlg.Skill{Name: "unused", Description: strings.Repeat("x", 110)}); n != 29 {
		t.Fatalf("117 characters = %d tokens, want 29 (rounded)", n)
	}
	if got := UsageDetail(3, time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC).UnixMilli(), time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)); got != "3× · last used 2d ago" {
		t.Fatalf("usage %q", got)
	}
	if got := UsageDetail(0, 0, time.Now()); got != "never used" {
		t.Fatalf("usage %q", got)
	}
}

func TestInstalledServerViewAndActions(t *testing.T) {
	d, env := installedFixture(t)
	screen(d, env)
	d.Focus(env, mcpPrefix+"srvone")
	d.HandleAction(env, keymap.SelectAccept, "enter")
	s := screen(d, env)
	mustShow(t, s, "srvone", "MCP server", "Status:", "✔ connected", "Command:", "python3 -I mcpsrv.py",
		"Config location:", "Capabilities:", "2 tools", "View tools", "Reconnect", "Disable in this project", "Back")
	// View tools, then a tool, then back up the views.
	d.HandleAction(env, keymap.SelectAccept, "enter")
	mustShow(t, screen(d, env), "Tools for srvone", "ping", "add")
	d.HandleAction(env, keymap.SelectAccept, "enter")
	mustShow(t, screen(d, env), "Full name:", "mcp__srvone__ping", "Reply with pong", "msg: string · text")
	d.HandleAction(env, keymap.SelectCancel, "esc")
	mustShow(t, screen(d, env), "Tools for srvone")
	d.HandleAction(env, keymap.SelectCancel, "esc")
	mustShow(t, screen(d, env), "View tools")
	// Reconnect: the /mcp intent, wrapped for the app.
	d.HandleAction(env, keymap.SelectNext, "down")
	_, cmd := d.HandleAction(env, keymap.SelectAccept, "enter")
	if cmd == nil {
		t.Fatal("no intent")
	}
	a, ok := cmd().(MCPAction)
	if r, isRestart := a.Msg.(mcpdlg.Restart); !ok || !isRestart || r.Name != "srvone" {
		t.Fatalf("intent %#v", cmd())
	}
	mustShow(t, screen(d, env), "Reconnecting srvone…")
	d.HandleAction(env, keymap.SelectCancel, "esc")
	// The failed plugin server: Plugin row, Reconnect first.
	d.Focus(env, mcpPrefix+"plugin:hello:echoer")
	d.HandleAction(env, keymap.SelectAccept, "enter")
	mustShow(t, screen(d, env), "plugin:hello:echoer", "✘ failed", "Issue:", "connection timed out", "Plugin:", "hello", "❯ Reconnect")
}

func TestInstalledSpaceTurnsServerOffAndShowDisabled(t *testing.T) {
	d, env := installedFixture(t)
	screen(d, env)
	d.Focus(env, mcpPrefix+"srvone")
	_, cmd := d.HandleKey(env, space())
	a, _ := cmd().(MCPAction)
	if se, ok := a.Msg.(mcpdlg.SetEnabled); !ok || se.Name != "srvone" || se.Enabled {
		t.Fatalf("intent %#v", a)
	}
	// The daemon answers: the server is off; it moves under Show disabled.
	srv, _ := d.Server("srvone")
	srv.Status, srv.Enabled = "disabled", false
	servers := []mcpdlg.Server{srv}
	echo, _ := d.Server("plugin:hello:echoer")
	d.SetServers(append(servers, echo))
	s := screen(d, env)
	mustShow(t, s, "Show disabled (1)")
	if strings.Contains(s, "srvone") {
		t.Fatalf("a disabled server is listed before Show disabled is chosen:\n%s", s)
	}
	d.Focus(env, disabledKey)
	d.HandleAction(env, keymap.SelectAccept, "enter")
	s = screen(d, env)
	mustShow(t, s, "Hide disabled (1)", "◯ srvone", "MCP     off")
	d.Focus(env, mcpPrefix+"srvone")
	d.HandleAction(env, keymap.SelectAccept, "enter")
	mustShow(t, screen(d, env), "◯ disabled", "Enable", "Back")
	_, cmd = d.HandleAction(env, keymap.SelectAccept, "enter")
	a, _ = cmd().(MCPAction)
	if se, ok := a.Msg.(mcpdlg.SetEnabled); !ok || !se.Enabled {
		t.Fatalf("intent %#v", a)
	}
}

func TestInstalledSkillSpaceCyclesAndViewChoosesState(t *testing.T) {
	d, env := installedFixture(t)
	screen(d, env)
	d.Focus(env, skillPrefix+"greet")
	var states []string
	for range 4 {
		_, cmd := d.HandleKey(env, space())
		st, ok := cmd().(SkillState)
		if !ok || st.Name != "greet" {
			t.Fatalf("intent %#v", cmd())
		}
		states = append(states, st.Value)
		if st.Value == "name-only" {
			mustShow(t, screen(d, env), "● greet", "Skill   name-only · user · ~14 tok · 1× today")
		}
		if st.Value == "user-invocable-only" {
			mustShow(t, screen(d, env), "◯ greet", "Skill   user-only · user")
		}
	}
	if got := strings.Join(states, ","); got != "name-only,user-invocable-only,off,on" {
		t.Fatalf("cycle %s", got)
	}
	// The view: description, Source, Usage, Path, State with the current
	// state first.
	d.HandleAction(env, keymap.SelectAccept, "enter")
	mustShow(t, screen(d, env), "greet", "Greet the user warmly", "Source:", "user · ~14 tokens", "Usage:", "1× · last used today",
		"Path:", "/home/u/.sxh/skills/greet", "State:", "❯ ✔ on", "name-only", "user-invocable-only", "off")
	d.HandleAction(env, keymap.SelectNext, "down")
	_, cmd := d.HandleAction(env, keymap.SelectAccept, "enter")
	if st, ok := cmd().(SkillState); !ok || st.Value != "name-only" {
		t.Fatalf("intent %#v", cmd())
	}
	s := screen(d, env)
	if !strings.Contains(s, "❯ ✔ name-only") {
		t.Fatalf("the chosen state moves to the top under the cursor:\n%s", s)
	}
	// A failed write puts the state back.
	d.SkillSaveFailed("greet")
	mustShow(t, screen(d, env), "❯ ✔ on")
}

func TestInstalledSearchIsFlatWithPluginServersNested(t *testing.T) {
	d, env := installedFixture(t)
	screen(d, env)
	d.HandleKey(env, tea.KeyPressMsg{Code: 'e', Text: "e"})
	s := screen(d, env)
	mustShow(t, s, "✔ hello", "✘ └ echoer", "✔ srvone", "✔ greet", "✔ unused")
	if strings.Contains(s, "Needs attention") || strings.Contains(s, "Skills") {
		t.Fatalf("a search lists the items without groups:\n%s", s)
	}
	if strings.Index(s, "hello") > strings.Index(s, "echoer") {
		t.Fatalf("a plugin's server follows it:\n%s", s)
	}
	d.HandleKey(env, tea.KeyPressMsg{Code: 'q', Text: "qq"})
	mustShow(t, screen(d, env), `No installed items match "eqq"`)
}

// f adds the focused item to Claude Code's favorites (plugin id,
// "mcp:<server>", "skill:userSettings:<name>") and takes it out again;
// favorites are listed under "Favorites", a favorite plugin's favorite
// server under it.
func TestInstalledFavorites(t *testing.T) {
	d, env := installedFixture(t)
	d.list.Plugins[0].ID, d.list.Plugins[0].Marketplace = "hello@localmkt", "localmkt"
	echo, _ := d.Server("plugin:hello:echoer")
	echo.Status = "connected"
	srv, _ := d.Server("srvone")
	d.SetServers([]mcpdlg.Server{echo, srv})
	s := screen(d, env)
	mustShow(t, s, "✔ hello", "Plugin  localmkt", "└ echoer", "f to favorite")
	press := func(k string) []string {
		t.Helper()
		d.Focus(env, k)
		_, cmd := d.HandleKey(env, tea.KeyPressMsg{Code: 'f', Text: "f"})
		if cmd == nil {
			t.Fatalf("f on %q: no intent", k)
		}
		return cmd().(ToggleFavorite).Favorites
	}
	press("user/hello")
	press(mcpPrefix + "plugin:hello:echoer")
	got := press(skillPrefix + "greet")
	if strings.Join(got, ",") != "hello@localmkt,mcp:plugin:hello:echoer,skill:userSettings:greet" {
		t.Fatalf("favorites %v", got)
	}
	s = screen(d, env)
	fav, user := strings.Index(s, "Favorites"), strings.Index(s, "User")
	if fav < 0 || user < 0 || fav > user || strings.Index(s, "greet") > user || strings.Index(s, "└ echoer") > user {
		t.Fatalf("Favorites first, with the plugin, its server under it and the skill:\n%s", s)
	}
	// A server whose plugin is elsewhere says where it is from.
	press("user/hello")
	s = screen(d, env)
	mustShow(t, s, "echoer", "MCP     from hello")
	if strings.Contains(s, "└ echoer") {
		t.Fatalf("not nested once its plugin is in another group:\n%s", s)
	}
	// The plugin's view offers the same.
	d.Focus(env, "user/hello")
	d.HandleAction(env, keymap.SelectAccept, "enter")
	mustShow(t, screen(d, env), "Add to favorites")
	d.HandleAction(env, keymap.SelectCancel, "esc")
	// Typing searches: f is a letter there.
	d.HandleKey(env, tea.KeyPressMsg{Code: 'g', Text: "g"})
	if _, cmd := d.HandleKey(env, tea.KeyPressMsg{Code: 'f', Text: "f"}); cmd != nil {
		t.Fatal("f toggled a favorite while searching")
	}
}

// Not used recently: an enabled plugin last used at least 14 days and 10
// client starts ago (Claude Code 2.1.339).
func TestInstalledNotUsedRecently(t *testing.T) {
	d, env := installedFixture(t)
	d.list.NumStartups = 100
	p := &d.list.Plugins[0]
	p.Marketplace, p.LastUsedNumStartups = "localmkt", 90
	p.LastUsedAt = env.Now.Add(-60 * 24 * time.Hour).UnixMilli()
	mustShow(t, screen(d, env), "Not used recently", "✔ hello", "Plugin  localmkt · not used in 60 days")
	for _, c := range []struct {
		days, startups int
		want           bool
	}{{14, 90, true}, {13, 90, false}, {60, 91, false}} {
		p.LastUsedAt = env.Now.Add(-time.Duration(c.days)*24*time.Hour - time.Minute).UnixMilli()
		p.LastUsedNumStartups = c.startups
		if got := strings.Contains(screen(d, env), "Not used recently"); got != c.want {
			t.Errorf("%d days, %d starts ago: listed %v, want %v", c.days, 100-c.startups, got, c.want)
		}
	}
}

// The layout as captured: a blank line before "Show disabled", the first
// group right under "Hide disabled", and the skill's states right under
// "State:".
func TestInstalledLayoutAsCaptured(t *testing.T) {
	d, env := installedFixture(t)
	srv, _ := d.Server("srvone")
	srv.Status, srv.Enabled = "disabled", false
	d.SetServers([]mcpdlg.Server{srv})
	s := screen(d, env)
	if !strings.Contains(s, "never used\n\n    Show disabled (1)") {
		t.Fatalf("one blank line before Show disabled:\n%s", s)
	}
	d.Focus(env, disabledKey)
	d.HandleAction(env, keymap.SelectAccept, "enter")
	if s := screen(d, env); !strings.Contains(s, "Hide disabled (1)\n    User\n") {
		t.Fatalf("the first group right under Hide disabled:\n%s", s)
	}
	d.Focus(env, skillPrefix+"greet")
	d.HandleAction(env, keymap.SelectAccept, "enter")
	if s := screen(d, env); !strings.Contains(s, "State:\n  ❯ ✔ on") {
		t.Fatalf("the states right under State:\n%s", s)
	}
}

// Claude Code 2.1.358 (live, captures cc-2.1.358/extensions-tui): a
// plugin's server is listed by its own name, whatever form the daemon's
// name of it has.
func TestServerLabelOfAPluginServer(t *testing.T) {
	for name, want := range map[string]string{"plugin_alpha_asrv": "asrv", "plugin:alpha:asrv": "asrv", "asrv": "asrv"} {
		if got := serverLabel(mcpdlg.Server{Name: name, Plugin: "alpha"}); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if got := serverLabel(mcpdlg.Server{Name: "plugin_alpha_asrv"}); got != "plugin_alpha_asrv" {
		t.Errorf("a server of no plugin: %q", got)
	}
}
