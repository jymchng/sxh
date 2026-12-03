package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

const authURL = "https://auth.example.com/authorize?client_id=c1&state=s"

func scriptMCPAuth(l *daemonlink.FakeLink) {
	remote := func(status, auth string) obj {
		return obj{"name": "remote", "scope": "user", "source": "config:mcp.servers", "transport": "http", "summary": "https://mcp.example.com/mcp",
			"status": status, "enabled": true, "approval": "not_required", "auth": auth, "error": "the server needs authentication (HTTP 401)"}
	}
	signedIn := false
	l.Handle("mcp.list", func(p any) (any, error) {
		r := remote("needs_auth", "needs_auth")
		if signedIn {
			r = remote("connected", "authenticated")
			r["error"] = ""
			r["tools"] = []obj{{"name": "issues"}}
		}
		return obj{"workspace": "/home/dev/src/calc", "trusted": true, "servers": []obj{
			{"name": "mine", "scope": "local", "source": "/home/dev/.config/sxh/mcp-local.json", "transport": "sse", "summary": "https://legacy.example/sse",
				"status": "connected", "enabled": true, "approval": "not_required", "auth": "none", "tools": []obj{{"name": "a"}}},
			r,
		}}, nil
	})
	l.Handle("mcp.authenticate", func(p any) (any, error) {
		s := remote("needs_auth", "signing_in")
		s["auth_url"] = authURL
		return obj{"server": "remote", "authorize_url": authURL, "redirect_uri": "http://localhost:4567/callback", "state": s}, nil
	})
	l.Handle("mcp.complete_auth", func(p any) (any, error) {
		signedIn = true
		s := remote("connected", "authenticated")
		s["tools"] = []obj{{"name": "issues"}}
		return s, nil
	})
	l.Handle("mcp.clear_auth", func(p any) (any, error) {
		signedIn = false
		return remote("idle", "none"), nil
	})
}

// TestMCPAuthenticateFromDetail (EXT-09): a remote server that needs a
// sign-in shows "needs authentication" and an Authenticate action, which
// opens the browser at the page mcp.authenticate returns; local servers
// are grouped first as "Local MCPs"; /mcp auth <name> <url> finishes a
// sign-in with a pasted redirect URL; an authenticated server offers
// Re-authenticate and Clear authentication.
func TestMCPAuthenticateFromDetail(t *testing.T) {
	var opened []string
	old := openURL
	openURL = func(u string) { opened = append(opened, u) }
	t.Cleanup(func() { openURL = old })

	f := newTUI4Fixture(t, scriptMCPAuth, "mcp")
	f.send(tea.WindowSizeMsg{Width: 110, Height: 50})
	f.command("/mcp")
	f.mustContain("Local MCPs (/home/dev/.config/sxh/mcp-local.json)", "✔ mine", "User MCPs (config:mcp.servers)", "⚠ remote", "needs authentication")
	if s := f.screen(); strings.Index(s, "Local MCPs") > strings.Index(s, "User MCPs") {
		t.Fatalf("local servers must come first:\n%s", s)
	}
	f.key("down")
	f.key("enter") // remote
	f.mustContain("Auth", "needs authentication", "1. Authenticate", "2. Restart (reconnect now)")
	if strings.Contains(f.screen(), "Error: the server needs authentication") {
		t.Fatalf("the 401 is shown as the status, not as an error:\n%s", f.screen())
	}
	f.key("1")
	var p struct{ Name string }
	lastParams(t, f.link, "mcp.authenticate", &p)
	if p.Name != "remote" || len(opened) != 1 || opened[0] != authURL {
		t.Fatalf("authenticate params %+v, opened %v", p, opened)
	}
	f.mustContain("Opening your browser to sign in to remote…")
	f.key("esc")

	// A pasted redirect URL finishes the sign-in.
	f.key("esc")
	f.command("/mcp auth remote http://localhost:4567/callback?code=abc&state=s")
	var cp struct {
		Name        string
		CallbackURL string `json:"callback_url"`
	}
	lastParams(t, f.link, "mcp.complete_auth", &cp)
	if cp.Name != "remote" || !strings.Contains(cp.CallbackURL, "code=abc") {
		t.Fatalf("complete_auth params %+v", cp)
	}
	f.mustContain("Authentication successful. MCP server remote: connected · 1 tool")

	f.command("/mcp")
	f.key("down")
	f.key("enter")
	f.mustContain("authenticated", "1. Re-authenticate", "2. Clear authentication", "3. Restart (reconnect now)")
	f.key("2")
	if len(f.link.CallsTo("mcp.clear_auth")) != 1 {
		t.Fatal("Clear authentication did not call mcp.clear_auth")
	}
	f.mustContain("Authentication cleared")

	// /mcp auth <name> outside the dialog shows the URL.
	f.key("esc")
	f.key("esc")
	f.command("/mcp auth remote")
	f.mustContain("Authenticating with remote… Opening your browser.")
	if len(opened) != 2 {
		t.Fatalf("opened %v", opened)
	}
}
