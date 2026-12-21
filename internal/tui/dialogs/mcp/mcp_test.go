package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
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
		// A project server waiting for approval, or rejected, is listed
		// under its own heading as `s · ◯ from this project's .mcp.json`
		// (Claude Code 2.1.352/2.1.353, D352-51): checked below.
		"connected": "✔", "failed": "✘", "disabled": "◯", "idle": "◯", "connecting": "◯", "weird\x1b[1m": "◯",
	} {
		d := New(List{Servers: []Server{{Name: "s", Scope: "user", Status: status, Enabled: true}}})
		if s := screen(d, env(term.Unicode)); !strings.Contains(s, want+" s") || strings.Contains(s, "\x1b") {
			t.Fatalf("%s: glyph %s missing or escape leaked:\n%s", status, want, s)
		}
	}
	for status, heading := range map[string]string{"pending_approval": "Pending approval", "denied": "Rejected"} {
		s := screen(New(List{Servers: []Server{{Name: "s", Scope: "project", Status: status, Enabled: true}}}), env(term.Unicode))
		if !strings.Contains(s, heading) || !strings.Contains(s, "s · ◯ from this project's .mcp.json") || strings.Contains(s, "\x1b") {
			t.Fatalf("%s row:\n%s", status, s)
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

// D352-51, Claude Code 2.1.353 (live, captures cc-2.1.353/mcp-pending):
// the project's .mcp.json servers that wait for approval or were
// rejected stand under their own headings below the loaded servers,
// with what to do; they are not counted and cannot be opened.
func TestUnapprovedServersAsClaudeCode(t *testing.T) {
	e := env(term.Unicode)
	d := New(List{State: kit.State{Trusted: true}, Servers: []Server{
		{Name: "gamma", Scope: "project", Status: "pending_approval", Approval: "pending", Enabled: true},
		{Name: "beta", Scope: "project", Status: "denied", Approval: "denied", Enabled: true},
		{Name: "alpha", Scope: "project", Status: "denied", Approval: "denied", Enabled: true},
	}})
	raw := strings.Join(d.View(e, 120, 40), "\n")
	got := strings.Split(term.StripANSI(raw), "\n")
	for i := range got {
		got[i] = strings.TrimRight(got[i], " ")
	}
	want := []string{
		"  MCP servers",
		"  0 servers",
		"",
		"    Pending approval (restart sxh and approve when asked)",
		"    gamma · ◯ from this project's .mcp.json",
		"",
		"    Rejected (run `sxh mcp reset-project-choices`, restart, and approve)",
		"    alpha · ◯ from this project's .mcp.json",
		"    beta · ◯ from this project's .mcp.json",
		"",
		"  Learn more: " + Docs,
		"",
		"  esc to close",
	}
	if len(got) < len(want)+1 || strings.Join(got[1:1+len(want)], "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The headings' first words are bold, the rest dim; a row's name is
	// plain and the rest dim.
	dim := e.Theme.Render(theme.Subtle, " · ◯ from this project's .mcp.json")
	for _, part := range []string{theme.Spec{Bold: true}.Render("  Pending approval"), theme.Spec{Bold: true}.Render("  Rejected"),
		e.Theme.Render(theme.Subtle, "(restart sxh and approve when asked)"), "  gamma" + dim} {
		if !strings.Contains(raw, part) {
			t.Fatalf("missing %q in:\n%q", part, raw)
		}
	}
	// Nothing opens.
	d.HandleAction(e, keymap.SelectNext, "down")
	d.HandleAction(e, keymap.SelectAccept, "enter")
	if s := screen(d, e); strings.Contains(s, "Status:") || strings.Contains(s, "Use this MCP server") || !strings.Contains(s, "0 servers") {
		t.Fatalf("an unapproved server opened:\n%s", s)
	}

	// With a loaded server: counted alone, first and focused; the two
	// groups follow the scope groups.
	d = New(List{State: kit.State{Trusted: true}, Servers: []Server{
		{Name: "gamma", Scope: "project", Status: "pending_approval", Approval: "pending", Enabled: true},
		{Name: "usrv", Scope: "user", Source: "/h/.sxh.json", Status: "failed", Enabled: true},
		{Name: "alpha", Scope: "project", Approval: "denied", Status: "denied", Enabled: true},
	}})
	s := screen(d, e)
	for _, part := range []string{"  1 server\n", "    User MCPs (/h/.sxh.json)\n  ❯ ✘ usrv\n\n    Pending approval (", "    gamma · ◯ from this project's .mcp.json\n\n    Rejected (",
		"  enter to view · esc to close"} {
		if !strings.Contains(s, part) {
			t.Fatalf("missing %q in:\n%s", part, s)
		}
	}
	d.HandleAction(e, keymap.SelectNext, "down")
	d.HandleAction(e, keymap.SelectAccept, "enter")
	if s := screen(d, e); !strings.Contains(s, "usrv") || !strings.Contains(s, "Status:") {
		t.Fatalf("the loaded server did not open:\n%s", s)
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
