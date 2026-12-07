package trust_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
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

// TOOL-82: the shipped configuration requires trust (daemontest switches
// it off for the other suites): a session in a folder nobody trusted is
// refused with -32006 until the folder is trusted, as Claude Code asks
// before it works in a folder.
func TestL3TrustRequiredByDefault(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Workspace = config.Default().Workspace
	}})
	ctx := context.Background()
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	c := d.Client(t)
	if _, err := c.SessionCreate(ctx, "s", ws, ""); !client.IsUntrustedWorkspace(err) {
		t.Fatalf("create in an untrusted workspace with the default configuration: %v", err)
	}
	if st, err := c.WorkspaceTrustGet(ctx, ws); err != nil || !st.Required || st.Trusted {
		t.Fatalf("trust.get: %v %+v", err, st)
	}
	caps, err := c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	feats := map[string]bool{}
	for _, f := range caps.Features {
		feats[f] = true
	}
	if !feats["workspace_trust"] || !feats["session_create_untrusted"] {
		t.Fatalf("features lack workspace_trust or session_create_untrusted: %v", caps.Features)
	}
	if _, err := c.WorkspaceTrustSet(ctx, ws, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionCreate(ctx, "s", ws, ""); err != nil {
		t.Fatalf("create after trusting: %v", err)
	}
}

// TOOL-83: a client that cannot ask (sxh -p, Claude Code's -p) creates
// its session with untrusted "allow": the workspace stays untrusted, a
// recorded "not trusted" decision still refuses, and sessions derived
// from the session (forks) are not asked again.
func TestL3TrustUntrustedAllow(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Workspace.RequireTrust = true }})
	ctx := context.Background()
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	c := d.Client(t)
	if _, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: ws, Untrusted: "yes"}); !isCode(err, -32602) {
		t.Fatalf("untrusted: yes: %v", err)
	}
	sess, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: ws, Untrusted: "allow"})
	if err != nil {
		t.Fatalf("untrusted allow: %v", err)
	}
	if st, err := c.WorkspaceTrustGet(ctx, ws); err != nil || st.Trusted || st.Decided {
		t.Fatalf("the workspace became trusted: %v %+v", err, st)
	}
	if _, err := c.Attach(ctx, sess.ID, "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionFork(ctx, sess.ID, client.ForkOptions{}); err != nil {
		t.Fatalf("fork of a session in an untrusted workspace: %v", err)
	}
	// Without the parameter the same workspace is still refused.
	if _, err := c.SessionCreate(ctx, "s2", ws, ""); !client.IsUntrustedWorkspace(err) {
		t.Fatalf("plain create: %v", err)
	}
	// Somebody said no: nothing is created there.
	if _, err := c.WorkspaceTrustSet(ctx, ws, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "s3", WorkspacePath: ws, Untrusted: "allow"}); !client.IsUntrustedWorkspace(err) {
		t.Fatalf("untrusted allow on a distrusted workspace: %v", err)
	}
}

// TOOL-84: the home folder. workspace.trust.get says home, a Yes is
// refused (-32602), and a session there needs untrusted "allow".
func TestL3TrustHomeFolder(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Workspace.RequireTrust = true }})
	ctx := context.Background()
	home := filepath.Join(d.Dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	m, ok := d.App.Module("trust").(*trust.Module)
	if !ok {
		t.Fatal("no trust module")
	}
	m.Service().SetHome(home)
	c := d.Client(t)
	st, err := c.WorkspaceTrustGet(ctx, home)
	if err != nil || !st.Home || st.Trusted || !st.Required {
		t.Fatalf("trust.get(home) = %+v %v", st, err)
	}
	if _, err := c.WorkspaceTrustSet(ctx, home, true); !isCode(err, -32602) {
		t.Fatalf("trust.set(home, true): %v", err)
	}
	if _, err := c.SessionCreate(ctx, "s", home, ""); !client.IsUntrustedWorkspace(err) {
		t.Fatalf("plain create at home: %v", err)
	}
	if _, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: home, Untrusted: "allow"}); err != nil {
		t.Fatalf("create at home with untrusted allow: %v", err)
	}
	if st, err := c.WorkspaceTrustGet(ctx, home); err != nil || st.Trusted || st.Decided {
		t.Fatalf("home after the session: %+v %v", st, err)
	}
}

// TOOL-82: a session in a new git worktree (-w) is gated on the folder
// the user was asked about, not on the worktree's own path (which is
// under the data directory and covered by no decision).
func TestL3TrustWorktreeSession(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Workspace.RequireTrust = true }})
	ctx := context.Background()
	repo := filepath.Join(d.Dir, "repo")
	sub := filepath.Join(repo, "svc")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	c := d.Client(t)
	if _, err := c.SessionCreateWorktree(ctx, "wt", sub, client.WorktreeOptions{Name: "one"}); !client.IsUntrustedWorkspace(err) {
		t.Fatalf("worktree session of an untrusted folder: %v", err)
	}
	if _, err := c.WorkspaceTrustSet(ctx, sub, true); err != nil {
		t.Fatal(err)
	}
	wt, err := c.SessionCreateWorktree(ctx, "wt", sub, client.WorktreeOptions{Name: "two"})
	if err != nil {
		t.Fatalf("worktree session of a trusted folder: %v", err)
	}
	if filepath.Base(wt.WorkspacePath) != "svc" || wt.WorkspacePath == sub {
		t.Fatalf("worktree session workspace = %q", wt.WorkspacePath)
	}
}

// With require_trust off (an explicit false; daemontest's setting)
// untrusted workspaces are accepted, and trust.set needs an admin.
func TestL3TrustOptionalByDefaultAndSetNeedsAdmin(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Workspace.RequireTrust = false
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
