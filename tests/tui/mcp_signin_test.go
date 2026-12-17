package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Claude Code 2.1.349 (D349-03; the prompt's layout is inferred from the
// 2.1.351 string table, not captured): a tool call to a remote MCP
// server whose grant it no longer accepts asks `Sign in to "remote"`,
// `"remote" needs you to sign in to use this tool. Sign in now?`, with
// the advice for a browser that does not open; Accept opens the
// server's sign-in page (here a stub browser that follows it), and the
// call runs again once signed in.
func TestMCPSignInPromptAtToolCall(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl is not installed")
	}
	as := mcptest.NewOAuth(mcptest.NewServer().HTTPHandler())
	hs := httptest.NewServer(as)
	t.Cleanup(hs.Close)
	as.Base = hs.URL

	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript("testdata/scripts/mcp_signin.json"),
		Config:   map[string]any{"daemon": map[string]any{"mcp": map[string]any{"tool_search": "false"}}},
	})
	home := filepath.Join(f.d.Dir, "home")
	raw, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"remote": map[string]any{"type": "http", "url": hs.URL + "/mcp"}}})
	if err := os.WriteFile(filepath.Join(home, ".sxh.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// The TUI's browser: a stub that follows the sign-in page to the
	// daemon's loopback redirect.
	bin := t.TempDir()
	stub := "#!/bin/sh\nexec " + curl + " -sL -o /dev/null \"$1\"\n"
	for _, name := range []string{"xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(stub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.env = append(f.env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	term := f.start(normal)

	// Signed in once, through /mcp's RPC; then the server forgets every
	// grant.
	sid := f.sessionID()
	c := f.d.Dial("e2e-mcp-signin")
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	if _, err := c.SessionAttach(ctx, sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MCPRestart(ctx, sid, "remote"); err != nil {
		t.Fatal(err)
	}
	start, err := c.MCPAuthenticate(ctx, sid, "remote")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(start.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	eventually(t, "remote connected", func() bool {
		l, err := c.MCPList(ctx, sid)
		if err != nil {
			return false
		}
		for _, s := range l.Servers {
			if s.Name == "remote" {
				return s.Status == "connected"
			}
		}
		return false
	})
	as.RevokeAll()

	submit(term, "e2e mcp signin")
	term.WaitFor(harness.All(`Sign in to "remote"`, `"remote" needs you to sign in to use this tool. Sign in now?`,
		"If it doesn't open, run /mcp to sign back in; its sign-in screen shows the link.", "Accept", "Decline"))
	s := term.Checkpoint("mcp-sign-in-prompt")
	if s.Contains("/authorize") {
		t.Fatalf("the prompt shows the address:\n%s", s.Framed())
	}
	term.Send(harness.KeyEnter)
	term.WaitFlat("Mcp-signin-follow-up-marker.", 30*time.Second)
	s = waitIdle(term)
	if !s.ContainsFlat(`Sign in to "remote"`) || s.ContainsFlat("requested input") {
		t.Fatalf("the sign-in record:\n%s", s.Framed())
	}
}
