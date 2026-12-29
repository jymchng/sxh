package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Claude Code 2.1.358 (live, OWN-122): a server of --mcp-config has no
// Command row and reads "Config location:  Dynamically configured".
// sxh showed the command and "--mcp-config".
func TestDynamicServerDetail(t *testing.T) {
	e := env(term.Unicode)
	d := New(List{Servers: []Server{
		{Name: "labsrv", Scope: "dynamic", Status: "connected", Enabled: true, Summary: "python3 /x/srv.py", Source: "--mcp-config",
			Tools: []Tool{{Name: "echo"}}},
	}})
	d.HandleAction(e, keymap.SelectAccept, "enter")
	s := screen(d, e)
	if !strings.Contains(s, "Status:           ✔ connected\n  Config location:  Dynamically configured\n  Capabilities:     1 tool") {
		t.Fatalf("detail:\n%s", s)
	}
	if strings.Contains(s, "Command:") || strings.Contains(s, "--mcp-config") {
		t.Fatalf("detail names the command:\n%s", s)
	}
}

// Claude Code 2.1.358 (live, captures cc-2.1.358/extensions-tui): the
// details of /mcp stand in one column over all groups, three cells after
// the longest name that has one; a plugin's server is
// "plugin:<plugin>:<server>"; a failed server's Issue is Claude Code's
// wording, and its Log and Config location are whole, wrapped.
func TestList358(t *testing.T) {
	e := env(term.Unicode)
	const log = "/var/x/.sxh/cache/-root--cache-ws-rt-tui1-w/mcp-logs-bad/2026-12-28T23-31-43-317Z.jsonl"
	d := New(List{Servers: []Server{
		{Name: "averyveryverylongfailed", Scope: "local", Status: "failed", Error: "boom", Enabled: true},
		{Name: "bad", Scope: "local", Status: "failed", Enabled: true, LogPath: log, Source: "/home/u/.sxh.json [project: /home/u/some/long/folder/of/the/project/w]",
			Error: "mcp: connection closed: server process exited: exit status 2", Issue: "CONNECTION_CLOSED: Connection closed"},
		{Name: "srv", Scope: "local", Status: "connected", Enabled: true, Tools: []Tool{{Name: "a"}, {Name: "b"}}},
		{Name: "usrv", Scope: "user", Status: "connected", Enabled: true, Tools: []Tool{{Name: "a"}, {Name: "b"}}},
		{Name: "plugin_alpha_asrv", Scope: "plugin", Plugin: "alpha", Status: "failed", Error: "boom", Enabled: true},
	}})
	d.View(e, 80, 24)
	s := screen(d, e)
	for _, want := range []string{"✔ srv    2 tools", "✔ usrv   2 tools", "✘ plugin:alpha:asrv", "✘ averyveryverylongfailed\n"} {
		if !strings.Contains(s, want) {
			t.Fatalf("list lacks %q:\n%s", want, s)
		}
	}
	d.HandleAction(e, keymap.SelectNext, "down")
	d.HandleAction(e, keymap.SelectAccept, "enter")
	lines := strings.Split(term.StripANSI(strings.Join(d.View(e, 80, 24), "\n")), "\n")
	s = strings.Join(lines, "\n")
	if !strings.Contains(s, "Issue:            CONNECTION_CLOSED: Connection closed") || strings.Contains(s, "exit status") {
		t.Fatalf("issue:\n%s", s)
	}
	if strings.Contains(s, "…") || !strings.Contains(s, "317Z.jsonl") || !strings.Contains(s, "/project/w]") {
		t.Fatalf("the paths are not whole:\n%s", s)
	}
	for _, l := range lines {
		if term.Width(l) > 80 {
			t.Fatalf("a line is wider than the pane: %q", l)
		}
	}
}

// Claude Code 2.1.358 (live): a stdio server whose process ended stays
// "✘ … failed"; sxh's daemon tries it again on its own, and the list
// does not show that attempt as "connecting…".
func TestRetriedServerStaysFailed(t *testing.T) {
	var l List
	if err := json.Unmarshal([]byte(`{"servers": [
	  {"name": "bad", "scope": "local", "transport": "stdio", "status": "connecting", "enabled": true,
	   "retrying_after": "the server process exited", "issue": "CONNECTION_CLOSED: Connection closed"},
	  {"name": "new", "scope": "local", "transport": "stdio", "status": "connecting", "enabled": true}
	]}`), &l); err != nil {
		t.Fatal(err)
	}
	if s := l.Servers[0]; s.Status != "failed" || s.Error != "the server process exited" {
		t.Fatalf("a retried server = %+v", s)
	}
	if s := l.Servers[1]; s.Status != "connecting" {
		t.Fatalf("a first attempt = %+v", s)
	}
}
