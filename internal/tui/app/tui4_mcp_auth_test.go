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
// sign-in shows "needs sign-in" and an Authenticate action, which opens
// the browser at the page mcp.authenticate returns and Claude Code's
// "Authenticate with <name>" view; a pasted redirect URL finishes the
// sign-in (mcp.complete_auth); an authenticated server offers
// Re-authenticate and Clear authentication.
func TestMCPAuthenticateFromDetail(t *testing.T) {
	var opened []string
	old := openURL
	openURL = func(u string) { opened = append(opened, u) }
	t.Cleanup(func() { openURL = old })

	f := newTUI4Fixture(t, scriptMCPAuth, "mcp")
	f.send(tea.WindowSizeMsg{Width: 110, Height: 50})
	f.command("/mcp")
	f.mustContain("Local MCPs (/home/dev/.config/sxh/mcp-local.json [project: /home/dev/src/calc])", "✔ mine", "User MCPs (config:mcp.servers)", "⚠ remote", "needs sign-in")
	if s := f.screen(); strings.Index(s, "Local MCPs") > strings.Index(s, "User MCPs") {
		t.Fatalf("local servers come before user ones:\n%s", s)
	}
	f.key("down")
	f.key("enter") // remote
	f.mustContain("⚠ needs sign-in", "Issue:", "the server needs authentication (HTTP 401)", "❯ Authenticate", "Disable in this project")
	if strings.Contains(f.screen(), "Reconnect") {
		t.Fatalf("reconnect offered while a sign-in is needed:\n%s", f.screen())
	}
	f.key("enter")
	var p struct{ Name string }
	lastParams(t, f.link, "mcp.authenticate", &p)
	if p.Name != "remote" || len(opened) != 1 || opened[0] != authURL {
		t.Fatalf("authenticate params %+v, opened %v", p, opened)
	}
	f.mustContain("Authenticate with remote", "Waiting for you to sign in with your browser…",
		"Browser didn't open? Use the URL below to sign in", authURL,
		"If the redirect page shows a connection error, paste the URL from your browser's address bar")
	// Not this sign-in's redirect URL.
	f.paste("http://elsewhere/cb?code=x")
	f.key("enter")
	f.mustContain("That isn't this sign-in's redirect URL — paste the address from the browser page this sign-in opened.")
	f.paste("http://localhost:4567/callback?code=abc&state=s")
	f.key("enter")
	var cp struct {
		Name        string
		CallbackURL string `json:"callback_url"`
	}
	lastParams(t, f.link, "mcp.complete_auth", &cp)
	if cp.Name != "remote" || !strings.Contains(cp.CallbackURL, "code=abc") {
		t.Fatalf("complete_auth params %+v", cp)
	}
	if f.topID() != "mcp" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("✔ connected", "Auth:", "◉ authenticated", "❯ View tools", "Re-authenticate", "Clear authentication", "Reconnect")
	f.key("down")
	f.key("down")
	f.key("enter") // Clear authentication
	if len(f.link.CallsTo("mcp.clear_auth")) != 1 {
		t.Fatal("Clear authentication did not call mcp.clear_auth")
	}
}
