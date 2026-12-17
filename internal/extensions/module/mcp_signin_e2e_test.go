package extmodule_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestMCPSignInAtToolCall (Claude Code 2.1.349, D349-03; the prompt's
// layout is inferred from the 2.1.351 string table): a call to a remote
// server whose grant it no longer accepts asks the person to sign in (a
// url-mode request with purpose sign_in and the server's sign-in page);
// once signed in, the call runs again. Declined, the call fails with
// Claude Code's text.
func TestMCPSignInAtToolCall(t *testing.T) {
	t.Parallel()
	as := mcptest.NewOAuth(mcptest.NewServer().HTTPHandler())
	hs := httptest.NewServer(as)
	t.Cleanup(hs.Close)
	as.Base = hs.URL
	e := newEnv(t, envOpts{interactions: true, configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"remote": {URL: hs.URL + "/mcp"}}
		allowMCP(c)
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if st, _ := e.c.MCPRestart(ctx, sid, "remote"); st.Status != "needs_auth" {
		t.Fatalf("remote = %+v", st)
	}
	start, err := e.c.MCPAuthenticate(ctx, sid, "remote")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(start.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	waitFor(t, "remote connected", func() bool {
		l, err := e.c.MCPList(ctx, sid)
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

	call := func(answer func(in client.Interaction)) string {
		t.Helper()
		as.RevokeAll()
		e.d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "e1", Tool: "mcp__remote__echo", Args: json.RawMessage(`{"text":"hi"}`)},
			fake.TextStep{Chunks: []string{"ok"}},
		)
		tr := e.submit(sid, "use remote")
		in := e.pendingElicitation(sid)
		var p struct {
			Server, Message, Mode, URL, Purpose, Tool string
		}
		_ = json.Unmarshal(in.Payload, &p)
		if p.Server != "remote" || p.Mode != "url" || p.Purpose != "sign_in" || p.Tool != "echo" || p.URL == "" ||
			p.Message != `"remote" needs you to sign in to use this tool. Sign in now?` || p.Message != extmodule.SignInMessage("remote") {
			t.Fatalf("sign-in request = %+v", p)
		}
		answer(in)
		e.waitTurn(sid, tr.ID)
		reqs := e.d.Fake().Requests()
		return lastToolResult(reqs[len(reqs)-1])
	}

	// Signed in: the call runs again.
	out := call(func(in client.Interaction) {
		var p struct{ URL string }
		_ = json.Unmarshal(in.Payload, &p)
		if _, err := e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "accept"}, ""); err != nil {
			t.Fatal(err)
		}
		resp, err := http.Get(p.URL) // the browser
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	})
	if out != "echo: hi" {
		t.Fatalf("after the sign-in = %q", out)
	}

	// Declined: Claude Code's error.
	out = call(func(in client.Interaction) {
		if _, err := e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "decline"}, ""); err != nil {
			t.Fatal(err)
		}
	})
	if out != `MCP server "remote" needs you to sign in again (run /mcp to re-authenticate)` {
		t.Fatalf("declined = %q", out)
	}
}
