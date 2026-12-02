package trust_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/trust"
	"github.com/sxh-io/sxh/pkg/client"
)

// L3 tests: workspace trust over a real socket.

func TestL3TrustGatesSessionCreate(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Workspace.RequireTrust = true }})
	ctx := context.Background()
	root := filepath.Join(d.Dir, "projects")
	ws := filepath.Join(root, "app")
	if err := os.MkdirAll(filepath.Join(ws, ".sxh"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"AGENTS.md":             "# rules",
		".mcp.json":             `{"mcpServers":{"a":{},"b":{}}}`,
		".sxh/hooks.json":       `{"hooks":{"PreToolUse":[]}}`,
		".sxh/permissions.json": `{"rules":[{"tools":["execute_shell"],"effect":"allow"}]}`,
	} {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := d.Client(t)

	_, err := c.SessionCreate(ctx, "s", ws, "")
	var re *client.RPCError
	if !errors.As(err, &re) || re.Code != trust.CodeUntrustedWorkspace || re.Message != "untrusted_workspace" || !client.IsUntrustedWorkspace(err) {
		t.Fatalf("untrusted create: %v", err)
	}
	if data, _ := re.Data.(map[string]any); data["path"] != ws {
		t.Fatalf("error data = %#v", re.Data)
	}

	st, err := c.WorkspaceTrustGet(ctx, ws)
	if err != nil || st.Trusted || st.Decided || !st.Required {
		t.Fatalf("trust.get: %v %+v", err, st)
	}
	kinds := map[string]bool{}
	for _, e := range st.Loads {
		kinds[e.Kind] = true
	}
	for _, k := range []string{"instructions", "mcp", "hooks", "permissions"} {
		if !kinds[k] {
			t.Fatalf("listing lacks %s: %+v", k, st.Loads)
		}
	}

	// Trusting an ancestor covers the workspace.
	set, err := c.WorkspaceTrustSet(ctx, root, true)
	if err != nil || !set.Trusted || set.DecidedBy == "" {
		t.Fatalf("trust.set: %v %+v", err, set)
	}
	st, err = c.WorkspaceTrustGet(ctx, ws)
	if err != nil || !st.Trusted || !st.Inherited || st.DecidedPath != root || st.DecidedAt == nil {
		t.Fatalf("inherited trust: %v %+v", err, st)
	}
	if _, err := c.SessionCreate(ctx, "s", ws, ""); err != nil {
		t.Fatalf("trusted create: %v", err)
	}
	// An explicit decision on a subdirectory overrides the ancestor.
	if _, err := c.WorkspaceTrustSet(ctx, ws, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionCreate(ctx, "s2", ws, ""); !client.IsUntrustedWorkspace(err) {
		t.Fatalf("distrusted create: %v", err)
	}

	// Decisions survive a restart; other modules see them through the
	// "trust" module without importing this package.
	d.Restart(t)
	m, ok := d.App.Module("trust").(interface {
		Trusted(ctx context.Context, path string) (bool, error)
	})
	if !ok {
		t.Fatal("no trust module")
	}
	if ok, err := m.Trusted(ctx, filepath.Join(root, "other")); err != nil || !ok {
		t.Fatalf("Trusted(other) = %v %v", ok, err)
	}
	if ok, err := m.Trusted(ctx, ws); err != nil || ok {
		t.Fatalf("Trusted(ws) = %v %v", ok, err)
	}

	// Errors: a relative path, a missing directory.
	c = d.Client(t)
	if _, err := c.WorkspaceTrustGet(ctx, "relative/dir"); !isCode(err, -32602) {
		t.Fatalf("relative path: %v", err)
	}
	if _, err := c.WorkspaceTrustSet(ctx, filepath.Join(root, "missing"), true); !isCode(err, -32602) {
		t.Fatalf("missing directory: %v", err)
	}
}

func TestL3TrustOptionalByDefaultAndSetNeedsAdmin(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Auth.Tokens = map[string]string{"ctl-token": "controller", "adm-token": "admin"}
	}})
	ctx := context.Background()
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	ctl := d.Client(t, client.Options{Token: "ctl-token"})
	if err := ctl.Do(ctx, "runtime.auth", map[string]any{"token": "ctl-token"}, nil); err != nil {
		t.Fatal(err)
	}
	// require_trust is off: untrusted workspaces are accepted.
	if _, err := ctl.SessionCreate(ctx, "s", ws, ""); err != nil {
		t.Fatalf("create without require_trust: %v", err)
	}
	if st, err := ctl.WorkspaceTrustGet(ctx, ws); err != nil || st.Required || st.Trusted {
		t.Fatalf("trust.get: %v %+v", err, st)
	}
	if _, err := ctl.WorkspaceTrustSet(ctx, ws, true); !isCode(err, -32000) {
		t.Fatalf("controller trust.set: %v", err)
	}
	adm := d.Client(t, client.Options{Token: "adm-token"})
	if err := adm.Do(ctx, "runtime.auth", map[string]any{"token": "adm-token"}, nil); err != nil {
		t.Fatal(err)
	}
	if st, err := adm.WorkspaceTrustSet(ctx, ws, true); err != nil || !st.Trusted {
		t.Fatalf("admin trust.set: %v %+v", err, st)
	}
}

func isCode(err error, code int) bool {
	var re *client.RPCError
	return errors.As(err, &re) && re.Code == code
}
