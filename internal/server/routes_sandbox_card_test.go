package server_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// sandbox.network.allow answers the question about a site a sandboxed
// command could not reach (Claude Code 2.1.349, D349-43): the session's
// hosts at once, and "always" as the SandboxNetworkAccess(domain:) rule
// in the project's local settings (2.1.353, D353-100). "Always" is the
// rule alone: the site is on the sandbox's allow list while the rule is
// there and off it as soon as the rule is deleted, with no restart
// (D353-101).
func TestSandboxNetworkAllow(t *testing.T) {
	t.Setenv(settings.EnvUserFile, filepath.Join(t.TempDir(), "settings.json"))
	e := startE1(t, nil)
	ctx := context.Background()
	if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Host   string `json:"host"`
		Scope  string `json:"scope"`
		TurnID string `json:"turn_id"`
	}
	if err := e.c.Do(ctx, "sandbox.network.allow", map[string]any{"session_id": e.sid, "host": "Example.COM.", "scope": "session"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Host != "example.com" || res.Scope != "session" || res.TurnID != "" {
		t.Fatalf("session: %+v", res)
	}
	var st struct {
		Network struct {
			SessionHosts []string `json:"session_hosts"`
		} `json:"network"`
	}
	if err := e.c.Do(ctx, "sandbox.status", map[string]any{"session_id": e.sid}, &st); err != nil {
		t.Fatal(err)
	}
	if strings.Join(st.Network.SessionHosts, ",") != "example.com" {
		t.Fatalf("session hosts %v", st.Network.SessionHosts)
	}
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx, "sandbox.network.allow", map[string]any{"session_id": e.sid, "host": "api.example.org", "scope": "local"}, &res); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(settings.LocalPath(e.ws))
	if !strings.Contains(string(raw), `"SandboxNetworkAccess(domain:api.example.org)"`) || strings.Contains(string(raw), "WebFetch(") {
		t.Fatalf("local settings: %s", raw)
	}
	status := func() (session, allowed string) {
		var st struct {
			Network struct {
				SessionHosts   []string `json:"session_hosts"`
				AllowedDomains []string `json:"allowed_domains"`
			} `json:"network"`
		}
		if err := e.c.Do(ctx, "sandbox.status", map[string]any{"session_id": e.sid}, &st); err != nil {
			t.Fatal(err)
		}
		return strings.Join(st.Network.SessionHosts, ","), "," + strings.Join(st.Network.AllowedDomains, ",") + ","
	}
	session, allowed := status()
	if session != "example.com" {
		t.Fatalf("always put the site on the session's own list: %q", session)
	}
	if !strings.Contains(allowed, ",api.example.org,") {
		t.Fatalf("the rule does not allow the site: allowed domains %q", allowed)
	}
	// The rule deleted (as /permissions does): the allowance ends.
	if err := e.c.Do(ctx, "settings.update", map[string]any{"session_id": e.sid, "scope": "local", "key": "permissions.allow",
		"op": "remove", "value": []string{"SandboxNetworkAccess(domain:api.example.org)"}}, nil); err != nil {
		t.Fatal(err)
	}
	if session, allowed = status(); strings.Contains(allowed, "api.example.org") || strings.Contains(session, "api.example.org") {
		t.Fatalf("the site is still allowed after its rule was deleted: session %q, allowed %q", session, allowed)
	}
	for _, bad := range []map[string]any{
		{"session_id": e.sid, "host": "*.example.com", "scope": "session"},
		{"session_id": e.sid, "host": "example.com", "scope": "user"},
	} {
		if err := e.c.Do(ctx, "sandbox.network.allow", bad, nil); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}
