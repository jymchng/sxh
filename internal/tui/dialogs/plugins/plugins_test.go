package plugins

import (
	"encoding/json"
	"strings"
	"testing"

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
