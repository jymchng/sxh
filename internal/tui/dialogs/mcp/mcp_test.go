package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func env(g *term.GlyphSet) dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: g, Keys: keymap.Default()}
}

func screen(d *Dialog, e dialogs.Env) string {
	return term.StripANSI(strings.Join(d.View(e, 100, 40), "\n"))
}

// The protocol document's example decodes into the dialog's structs.
func TestDecodeProtocolExample(t *testing.T) {
	const doc = `{"workspace": "/abs/ws", "trusted": true, "off": false, "servers": [{
	  "name": "test", "scope": "project", "source": "/abs/ws/.mcp.json", "plugin": "",
	  "transport": "stdio", "summary": "./tools/mcp --stdio",
	  "status": "connected", "enabled": true, "approval": "approved", "error": "",
	  "server_name": "test-server", "server_version": "1.0", "instructions": "",
	  "tools": [{"name": "echo", "tool_name": "mcp__test__echo", "title": "", "description": "Echo text", "read_only_hint": false}],
	  "prompts": [{"name": "greet", "command": "mcp__test__greet", "description": "...", "arguments": [{"name": "who", "required": true}]}],
	  "resources": [{"server": "test", "uri": "test://hello", "name": "hello", "mime_type": "text/plain", "mention": "@test:test://hello"}],
	  "restarts": 0, "next_retry_at": "",
	  "log_path": "/home/me/.sxh/cache/-abs-ws/mcp-logs-test/2026-12-09T16-54-56-604Z.jsonl"}], "problems": [{"path": "/p", "message": "m"}]}`
	var l List
	if err := json.Unmarshal([]byte(doc), &l); err != nil {
		t.Fatal(err)
	}
	s := l.Servers[0]
	if !l.Trusted || l.Workspace != "/abs/ws" || s.Tools[0].ToolName != "mcp__test__echo" || !s.Prompts[0].Arguments[0].Required ||
		s.Resources[0].Mention != "@test:test://hello" || l.Problems[0].Message != "m" || !strings.HasSuffix(s.LogPath, ".jsonl") {
		t.Fatalf("decoded %+v", l)
	}
}

func TestStatusWordsGlyphsAndOutcome(t *testing.T) {
	for status, want := range map[string]string{
		"connected": "✔", "failed": "✘", "pending_approval": "⚠", "denied": "✘", "disabled": "◯", "idle": "◯", "connecting": "◯", "weird\x1b[1m": "◯",
	} {
		d := New(List{Servers: []Server{{Name: "s", Scope: "user", Status: status, Enabled: true}}})
		if s := screen(d, env(term.Unicode)); !strings.Contains(s, want+" s") || strings.Contains(s, "\x1b") {
			t.Fatalf("%s: glyph %s missing or escape leaked:\n%s", status, want, s)
		}
	}
	// The ASCII glyph set has no Unicode status marks.
	d := New(List{Servers: []Server{{Name: "s", Scope: "user", Status: "connected"}}})
	if s := screen(d, env(term.ASCIIGlyphs)); !strings.Contains(s, "+ s") || strings.Contains(s, "✔") {
		t.Fatalf("ascii:\n%s", s)
	}
	if text, ok := Outcome(Server{Name: "a", Status: "connected", Tools: make([]Tool, 2)}); text != "a: connected · 2 tools" || !ok {
		t.Fatalf("%q %v", text, ok)
	}
	if text, ok := Outcome(Server{Name: "a", Status: "failed", Error: "boom\nstack"}); text != "a: failed · boom" || ok {
		t.Fatalf("%q %v", text, ok)
	}
	if !(Server{Status: "pending_approval"}).Gated() || (Server{Status: "failed"}).Gated() {
		t.Fatal("Gated")
	}
}

func TestDeniedServerCanStillBeApproved(t *testing.T) {
	d := New(List{Servers: []Server{{Name: "db", Scope: "project", Status: "denied", Approval: "denied", Enabled: true}}})
	e := env(term.Unicode)
	d.View(e, 100, 40)
	d.HandleAction(e, keymap.SelectAccept, "enter")
	s := screen(d, e)
	if !strings.Contains(s, "Use this MCP server") || strings.Contains(s, "Continue without") || strings.Contains(s, "Restart") {
		t.Fatalf("denied detail:\n%s", s)
	}
	d.HandleAction(e, keymap.SelectNext, "down")
	_, cmd := d.HandleAction(e, keymap.SelectAccept, "enter")
	if cmd == nil {
		t.Fatal("no intent")
	}
	if a, ok := cmd().(Approve); !ok || !a.Approved || !a.All || a.Name != "db" {
		t.Fatalf("intent %#v", cmd())
	}
	// A server that vanished from the list closes its detail.
	d.HandleAction(e, keymap.SelectCancel, "esc")
	d.HandleAction(e, keymap.SelectAccept, "enter")
	d.Set(List{})
	if s := screen(d, e); !strings.Contains(s, "0 servers") {
		t.Fatalf("stale detail:\n%s", s)
	}
}

// A failed server's view gives its log beside the Issue, as Claude
// Code's does; a connected one's has no Log line.
func TestFailedServerShowsLog(t *testing.T) {
	const log = "/var/x/.sxh/cache/-ws/mcp-logs-db/2026-12-09T16-54-56-604Z.jsonl"
	e := env(term.Unicode)
	for _, tc := range []struct {
		status string
		want   bool
	}{{"failed", true}, {"connected", false}} {
		d := New(List{Servers: []Server{{Name: "db", Scope: "user", Status: tc.status, Error: "boom", Enabled: true, LogPath: log}}})
		d.View(e, 100, 40)
		d.HandleAction(e, keymap.SelectAccept, "enter")
		s := screen(d, e)
		if got := strings.Contains(s, "Log:") && strings.Contains(s, "mcp-logs-db/2026-12-09T16-54-56-604Z.jsonl"); got != tc.want {
			t.Fatalf("%s: Log line shown = %v, want %v:\n%s", tc.status, got, tc.want, s)
		}
		if tc.want && strings.Index(s, "Issue:") > strings.Index(s, "Log:") {
			t.Fatalf("Log before Issue:\n%s", s)
		}
	}
}

// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-mcp-*): the
// detail three cells after each name (no column), no detail for a failed
// server, a dim "Learn more:", and in the server view bold labels two
// cells after the longest with tools · resources · prompts.
func TestListAndDetailAsClaudeCode(t *testing.T) {
	e := env(term.Unicode)
	d := New(List{Servers: []Server{
		{Name: "broken-server", Scope: "user", Status: "failed", Error: "boom", Enabled: true, NextRetryAt: "2026-12-11T08:10:00Z"},
		{Name: "demo", Scope: "user", Status: "connected", Enabled: true, Summary: "/bin/mcpsrv", Source: "/home/u/.sxh.json",
			Tools: []Tool{{Name: "echo"}, {Name: "add"}}, Prompts: []Prompt{{Name: "p"}}, Resources: []Resource{{Name: "r"}}},
	}})
	s := screen(d, e)
	for _, want := range []string{"✘ broken-server\n", "✔ demo   2 tools"} {
		if !strings.Contains(s, want) {
			t.Fatalf("list lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "retrying") {
		t.Fatalf("failed server shows a detail:\n%s", s)
	}
	d.HandleAction(e, keymap.SelectNext, "down")
	d.HandleAction(e, keymap.SelectAccept, "enter")
	s = screen(d, e)
	for _, want := range []string{"Status:           ✔ connected", "Config location:  /home/u/.sxh.json", "Capabilities:     2 tools · 1 resource · 1 prompt"} {
		if !strings.Contains(s, want) {
			t.Fatalf("detail lacks %q:\n%s", want, s)
		}
	}
}

// Claude Code 2.1.341 (live, cc-bad-null_required-*): a connected server
// whose tools/list was refused.
func TestToolsErrorAsClaudeCode(t *testing.T) {
	e := env(term.Unicode)
	const msg = "Invalid result for tools/list: tools.2.inputSchema.required: Invalid input: expected array, received null"
	d := New(List{Servers: []Server{{Name: "demo", Scope: "user", Status: "connected", Enabled: true, ToolsError: msg, Summary: "/bin/mcpsrv", Source: "/home/u/.sxh.json",
		Prompts: []Prompt{{Name: "p"}}, Resources: []Resource{{Name: "r"}}}}})
	s := screen(d, e)
	if !strings.Contains(s, "❯ ⚠ demo   couldn't load tools · connected") {
		t.Fatalf("list:\n%s", s)
	}
	d.HandleAction(e, keymap.SelectAccept, "enter")
	s = screen(d, e)
	for _, want := range []string{"Status:           ⚠ connected · couldn't load tools", "Issue:            Invalid result for tools/list: tools.2.inputSchema.required:", "Capabilities:     1 resource · 1 prompt", "❯ Reconnect"} {
		if !strings.Contains(s, want) {
			t.Fatalf("detail lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "View tools") || strings.Contains(s, "Log:") {
		t.Fatalf("detail:\n%s", s)
	}
}

// Claude Code 2.1.341 (live, cc-bad-string_property-*): a tool left out.
func TestLeftOutToolAsClaudeCode(t *testing.T) {
	e := env(term.Unicode)
	d := New(List{Servers: []Server{{Name: "demo", Scope: "user", Status: "connected", Enabled: true,
		Tools:        []Tool{{Name: "echo"}, {Name: "add"}, {Name: "crash"}, {Name: "add_tool"}},
		ToolsLeftOut: []LeftOut{{Name: "fail", Reason: "schema/properties/x must be object,boolean"}}}}})
	s := screen(d, e)
	if !strings.Contains(s, "❯ ✔ demo   4 tools · 1 tool left out") {
		t.Fatalf("list:\n%s", s)
	}
	d.HandleAction(e, keymap.SelectAccept, "enter")
	s = screen(d, e)
	for _, want := range []string{"Capabilities:  4 tools", "  Issue:  The model wasn't given 1 tool because the API would reject its input schema.", "  “fail”: “schema/properties/x must be object,boolean”", "❯ View tools"} {
		if !strings.Contains(s, want) {
			t.Fatalf("detail lacks %q:\n%s", want, s)
		}
	}
}
