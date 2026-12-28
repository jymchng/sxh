package mcp

import (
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
