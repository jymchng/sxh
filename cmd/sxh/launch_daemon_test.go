package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// LAUNCH-11 and LAUNCH-19 against a real in-process sxh-daemon: -w creates a
// session in a linked worktree of the repository, and --add-dir and
// --effort reach the session.
func TestLaunchFlagsAgainstDaemon(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", repo}, args...)...)
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "init")
	shared, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "launch-test", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !caps.Gate(daemonlink.GateWorktreeSessions) || !caps.Gate(daemonlink.GateRoots) || !caps.Gate(daemonlink.GateEffort) {
		t.Fatalf("sxh-daemon does not open the launch gates: features %v", caps.FeatureList())
	}

	o, err := parseFlags([]string{"-w", "feature-x", "--effort", "high", "--add-dir", shared, "--workspace", repo}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	sel := selection{name: o.name, workspace: repo, worktree: o.worktree.set, worktreeName: o.worktree.val, gate: caps.Gate}
	sid, code, err := selectSession(ctx, link, sel, nil, &bytes.Buffer{})
	if err != nil || code != exitOK || sid == "" {
		t.Fatalf("worktree session: %q %d %v", sid, code, err)
	}
	if code := applySessionFlags(ctx, link, caps, sid, o); code != 0 {
		t.Fatalf("applySessionFlags exit %d", code)
	}

	var s struct {
		WorkspacePath string            `json:"workspace_path"`
		Metadata      map[string]string `json:"metadata"`
		Config        map[string]string `json:"config"`
	}
	if err := link.Call(ctx, "session.get", map[string]any{"session_id": sid}, &s); err != nil {
		t.Fatal(err)
	}
	if s.Metadata["worktree_name"] != "feature-x" || s.Metadata["worktree_path"] == "" || s.WorkspacePath != s.Metadata["worktree_path"] {
		t.Fatalf("session is not in the worktree: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(s.WorkspacePath, "README.md")); err != nil {
		t.Fatalf("worktree checkout: %v", err)
	}
	if s.Config["effort"] != "high" {
		t.Fatalf("effort not configured: %v", s.Config)
	}
	var roots struct {
		Roots []string `json:"roots"`
	}
	if err := link.Call(ctx, "workspace.roots", map[string]any{"session_id": sid}, &roots); err != nil {
		t.Fatal(err)
	}
	if len(roots.Roots) != 1 || roots.Roots[0] != shared {
		t.Fatalf("roots %v, want [%s]", roots.Roots, shared)
	}
}

// SHELL-1 launcher: the launching shell's allow-listed environment reaches
// the session's commands, is redacted in the session record, and follows
// the shell that resumes the session.
func TestLaunchEnvAgainstDaemon(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Tools.ShellEnvAllow = []string{"MY_SITE_VAR"}
	}})
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "launch-env-test", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := link.CreateSession(ctx, "env", ws, "launch-env-1")
	if err != nil {
		t.Fatal(err)
	}
	o, _ := parseFlags(nil, &bytes.Buffer{})
	echo := func() string {
		t.Helper()
		if _, err := link.Attach(ctx, s.ID, daemonlink.RoleApprover); err != nil {
			t.Fatal(err)
		}
		var r struct {
			Stdout string `json:"stdout"`
		}
		if err := link.Call(ctx, "session.shell", map[string]any{"session_id": s.ID, "command": `echo "$VIRTUAL_ENV|$MY_SITE_VAR|$LD_PRELOAD"`}, &r); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(r.Stdout)
	}
	var warn bytes.Buffer
	applyLaunchEnv(ctx, link, caps, s.ID, o, []string{"PATH=" + os.Getenv("PATH"), "VIRTUAL_ENV=/venv/a", "MY_SITE_VAR=site", "LD_PRELOAD=/x.so"}, &warn)
	if warn.Len() != 0 {
		t.Fatalf("warning: %s", warn.String())
	}
	if got := echo(); got != "/venv/a|site|" {
		t.Fatalf("command environment: %q", got)
	}
	var rec struct {
		Config map[string]string `json:"config"`
	}
	if err := link.Call(ctx, "session.get", map[string]any{"session_id": s.ID}, &rec); err != nil {
		t.Fatal(err)
	}
	if v := rec.Config["shell.env"]; !strings.Contains(v, "<redacted>") || strings.Contains(v, "/venv/a") {
		t.Fatalf("session record shell.env not redacted: %q", v)
	}
	// Resumed from another terminal: its environment replaces the stored one.
	applyLaunchEnv(ctx, link, caps, s.ID, o, []string{"VIRTUAL_ENV=/venv/b"}, &warn)
	if got := echo(); got != "/venv/b||" || warn.Len() != 0 {
		t.Fatalf("after resume: %q %s", got, warn.String())
	}
}
