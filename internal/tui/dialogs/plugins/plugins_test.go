package plugins

import (
	tea "charm.land/bubbletea/v2"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

const example = `{
  "name": "toolkit", "version": "1.2.0", "description": "Deployment helpers",
  "scope": "user", "dir": "/home/u/.config/sxh/plugins/toolkit",
  "status": "disabled", "digest": "3f9a3f9a3f9a3f9a3f9a3f9a3f9a3f9a", "enabled_digest": "",
  "components": [{"kind": "command", "name": "toolkit:deploy", "path": "...", "detail": "..."}, {"kind": "monitor", "name": "tick"}],
  "counts": {"command": 1, "skill": 0, "agent": 0, "hook": 1, "mcp_server": 1, "output_style": 0, "theme": 0, "monitor": 1},
  "executables": ["file bin/deploy", "hook PreToolUse: /x/check.sh"],
  "hosts": [{"host": "api.example.com", "declared": true, "where": ["commands/deploy.md"]}, {"host": "evil.example.net", "declared": false}],
  "undeclared_hosts": ["evil.example.net"],
  "problems": ["plain text", {"path": "a.md", "message": "bad"}, 7]
}`

func TestDecodeProtocolExample(t *testing.T) {
	var p Plugin
	if err := json.Unmarshal([]byte(example), &p); err != nil {
		t.Fatal(err)
	}
	if p.Name != "toolkit" || p.Scope != "user" || len(p.Components) != 2 || p.Hosts[0].Where[0] != "commands/deploy.md" {
		t.Fatalf("%+v", p)
	}
	// Problems may be strings or {path, message}; anything else is kept verbatim.
	if got := strings.Join(p.Problems, "|"); got != "plain text|a.md: bad|7" {
		t.Fatalf("problems %q", got)
	}
	// Unknown kinds are counted and named too (every component kind is listed).
	if got := p.CountSummary(); got != "1 command · 1 hook · 1 MCP server · 1 monitor" {
		t.Fatalf("summary %q", got)
	}
}

func TestTrustPromptDefaultsToCancelAndSendsReviewedDigest(t *testing.T) {
	var p Plugin
	_ = json.Unmarshal([]byte(example), &p)
	d := New(List{Plugins: []Plugin{p}})
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	if got, ok := (List{Plugins: []Plugin{p}}).Find("toolkit", ""); !ok || got.Scope != "user" {
		t.Fatal("Find")
	}
	d.Review(p)
	s := term.StripANSI(strings.Join(d.View(env, 100, 60), "\n"))
	for _, want := range []string{"Enable plugin toolkit 1.2.0?", "runs code with your rights", "monitor tick", "Runs with your rights (2)",
		"evil.example.net  not declared", "Undeclared hosts (1)", "Digest 3f9a3f9a3f9a…", "❯ 2. Cancel"} {
		if !strings.Contains(s, want) {
			t.Fatalf("lacks %q:\n%s", want, s)
		}
	}
	if _, cmd := d.HandleAction(env, keymap.SelectAccept, "enter"); cmd != nil || d.Opened() != "user/toolkit" {
		t.Fatalf("Cancel must return to the plugin without an intent (open %q)", d.Opened())
	}
	d.Review(p)
	d.View(env, 100, 60)
	_, cmd := d.HandleAction(env, keymap.SelectChoose, "1")
	if cmd == nil {
		t.Fatal("no intent")
	}
	if e, ok := cmd().(Enable); !ok || e.Digest != p.Digest || e.Scope != "user" || e.Name != "toolkit" {
		t.Fatalf("intent %#v", cmd())
	}
	// Esc in the prompt cancels as well.
	d.Review(p)
	if _, cmd := d.HandleAction(env, keymap.SelectCancel, "esc"); cmd != nil {
		t.Fatal("Esc sent an intent")
	}
}

// The Discover and Marketplaces tabs as Claude Code 2.1.339 draws them
// (captured), and the intents their keys send.
func TestDiscoverAndMarketplacesTabs(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	l := List{Marketplaces: []Marketplace{{
		Name: "git-mkt", Source: "directory", InstallLocation: "/m/gitmkt/.claude-plugin/marketplace.json",
		LastUpdated: now.Add(-2 * time.Hour).Format(time.RFC3339),
		Plugins: []Offer{
			{ID: "alpha@git-mkt", Name: "alpha", Description: "Alpha plugin", Version: "1.2.0", Author: "A"},
			{ID: "beta@git-mkt", Name: "beta", Description: "Beta plugin"},
			{ID: "gamma@git-mkt", Name: "gamma", Installed: true},
		},
	}}}
	d := New(l)
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(), Now: now}
	view := func() string { return term.StripANSI(strings.Join(d.View(env, 110, 40), "\n")) }
	has := func(wants ...string) {
		t.Helper()
		s := view()
		for _, w := range wants {
			if !strings.Contains(s, w) {
				t.Fatalf("lacks %q:\n%s", w, s)
			}
		}
	}
	// It opens on Discover: the plugins that are not installed.
	has("Discover", "Installed", "Marketplaces", "Errors", "Search plugins…", "[ ] alpha", "git-mkt", "Alpha plugin", "[ ] beta",
		"↑/↓ to navigate · ←/→ to switch · space to toggle · / to search · enter to select · esc to close")
	if strings.Contains(view(), "gamma") {
		t.Fatal("an installed plugin is offered")
	}
	key := func(s string) tea.Cmd {
		t.Helper()
		code := rune(s[0])
		if s == "space" {
			code = ' '
		}
		_, cmd := d.HandleKey(env, tea.KeyPressMsg{Code: code, Text: string(code)})
		return cmd
	}
	key("space")
	has("[✔] alpha", "i to install 1")
	cmd := key("i")
	if in, ok := cmd().(Install); !ok || len(in.IDs) != 1 || in.IDs[0] != "alpha@git-mkt" || in.Scope != "user" {
		t.Fatalf("install intent %#v", cmd())
	}
	// Enter: the plugin's view with the three scopes.
	d.HandleAction(env, keymap.SelectAccept, "enter")
	has("alpha", "Marketplace:  git-mkt", "Version:      1.2.0", "Author:       A", "Will install:", "Components will be discovered at installation",
		"Plugins can run code on your computer", "Install for you (user scope)",
		"Install for all collaborators on this repository (project scope)", "Install for you, in this repo only (local scope)", "Not now")
	d.HandleAction(env, keymap.SelectNext, "down")
	_, cmd = d.HandleAction(env, keymap.SelectAccept, "enter")
	if in, ok := cmd().(Install); !ok || in.Scope != "project" || in.IDs[0] != "alpha@git-mkt" {
		t.Fatalf("scope intent %#v", cmd())
	}
	// Marketplaces.
	d.Tabs.Index = tabMarkets
	d.HandleAction(env, keymap.SelectPrev, "up")
	has("+ Add marketplace", "git-mkt", "3 available · updated 2h ago", "/m/gitmkt/.claude-plugin/marketplace.json")
	_, cmd = d.HandleAction(env, keymap.SelectAccept, "enter")
	if _, ok := cmd().(AddMarketplace); !ok {
		t.Fatalf("add intent %#v", cmd())
	}
	d.HandleAction(env, keymap.SelectNext, "down")
	has("u to update · d to remove")
	if u, ok := key("u")().(UpdateMarketplace); !ok || u.Name != "git-mkt" {
		t.Fatal("update intent")
	}
	d.HandleAction(env, keymap.SelectAccept, "enter")
	has("Source:       /m/gitmkt/.claude-plugin/marketplace.json", "Available:    3 plugins", "Browse plugins (3)", "Update marketplace (last updated 12/9/2026)", "Turn on auto-update", "Remove marketplace")
	// The auto-update switch (Claude Code's "Turn on auto-update" /
	// "Turn off auto-update"): the view stays and shows the new state.
	d.HandleAction(env, keymap.SelectNext, "down")
	d.HandleAction(env, keymap.SelectNext, "down")
	_, cmd = d.HandleAction(env, keymap.SelectAccept, "enter")
	if a, ok := cmd().(SetAutoUpdate); !ok || a.Name != "git-mkt" || !a.On {
		t.Fatalf("auto-update intent %#v", cmd())
	}
	has("Turn off auto-update", "Remove marketplace")
	_, cmd = d.HandleAction(env, keymap.SelectAccept, "enter")
	if a, ok := cmd().(SetAutoUpdate); !ok || a.On {
		t.Fatalf("auto-update intent %#v", cmd())
	}
	has("Turn on auto-update")
	// The managed pluginTrustMessage follows the trust warning.
	lt := l
	lt.TrustMessage = "Ask #it-help before installing."
	dt := New(lt)
	dt.Tabs.Index = tabDiscover
	dt.View(env, 110, 40)
	dt.HandleAction(env, keymap.SelectAccept, "enter")
	if out := term.StripANSI(strings.Join(dt.View(env, 110, 60), "\n")); !strings.Contains(strings.Join(strings.Fields(out), " "), "See each plugin's homepage for more information. Ask #it-help before installing.") {
		t.Fatalf("trust message missing:\n%s", out)
	}
	// Without a marketplace the dialog opens on Installed.
	if e := New(List{}); e.Tabs.Index != tabInstalled {
		t.Fatalf("empty dialog opens on tab %d", e.Tabs.Index)
	}
}

// j and k type into the /plugin search, as Claude Code 2.1.339's: they
// do not move the cursor (the arrows do).
func TestSearchTypesJAndK(t *testing.T) {
	l := List{Marketplaces: []Marketplace{{Name: "m", Plugins: []Offer{
		{ID: "jakarta@m", Name: "jakarta"}, {ID: "kiwi@m", Name: "kiwi"},
	}}}}
	d := New(l)
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	d.View(env, 110, 40)
	for _, k := range []string{"j", "a", "k"} {
		msg := tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		if res := env.Keys.Resolve(d.Contexts(), msg, time.Time{}); res.Action != "" {
			d.HandleAction(env, res.Action, k)
		} else {
			d.HandleKey(env, msg)
		}
	}
	if env.Keys.Resolve(d.Contexts(), tea.KeyPressMsg{Code: 'j', Text: "j"}, time.Time{}).Action == "" {
		t.Fatal("j is no longer a move: the test checks nothing")
	}
	if d.Query() != "jak" {
		t.Fatalf("query %q, want jak", d.Query())
	}
}
