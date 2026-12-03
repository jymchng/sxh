package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

func runCmd(t *testing.T, ctx context.Context, c *client.Client, fn subcmd, args ...string) (string, error) {
	t.Helper()
	var b bytes.Buffer
	err := fn(ctx, c, &b, args)
	return b.String(), err
}

// MSG-21: `sxh message send|list` and `sxh peers` against a daemon.
func TestMessageAndPeersCommands(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	a, err := c.SessionCreate(ctx, "alpha", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	aid := a["id"].(string)
	if _, err := c.SessionCreate(ctx, "beta", ws, ""); err != nil {
		t.Fatal(err)
	}

	out, err := runCmd(t, ctx, c, messageCmd, "send", "alpha", "please", "check", "the", "build")
	if err != nil || !strings.Contains(out, "to alpha ("+aid+")") {
		t.Fatalf("send: %q %v", out, err)
	}
	out, err = runCmd(t, ctx, c, messageCmd, "list", aid)
	if err != nil || !strings.Contains(out, "please check the build") {
		t.Fatalf("list: %q %v", out, err)
	}
	if _, err := runCmd(t, ctx, c, messageCmd, "send", "nobody", "hi"); err == nil || !strings.Contains(err.Error(), `no session named "nobody"`) {
		t.Fatalf("unknown target: %v", err)
	}
	var u errSubUsage
	if _, err := runCmd(t, ctx, c, messageCmd, "send", "alpha"); !errors.As(err, &u) {
		t.Fatalf("missing text: %v", err)
	}

	out, err = runCmd(t, ctx, c, peersCmd, "--session", "beta", "--all")
	if err != nil || !strings.Contains(out, "peers of beta") || !strings.Contains(out, aid) {
		t.Fatalf("peers: %q %v", out, err)
	}
}

// MEM-17 (CLI part): `sxh memory` and `sxh instructions show`.
func TestMemoryAndInstructionsCommands(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("Use tabs.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := c.SessionCreate(ctx, "mem", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := s["id"].(string)
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}

	out, err := runCmd(t, ctx, c, memoryCmd, "save", "the build uses make check")
	if err != nil || !strings.Contains(out, "saved to project:") {
		t.Fatalf("save: %q %v", out, err)
	}
	out, err = runCmd(t, ctx, c, memoryCmd, "list")
	if err != nil || !strings.Contains(out, "project") {
		t.Fatalf("list: %q %v", out, err)
	}
	path := strings.Fields(out)[1]
	out, err = runCmd(t, ctx, c, memoryCmd, "show", "--session", sid, path)
	if err != nil || !strings.Contains(out, "the build uses make check") {
		t.Fatalf("show: %q %v", out, err)
	}
	out, err = runCmd(t, ctx, c, memoryCmd, "search", "MAKE CHECK")
	if err != nil || !strings.Contains(out, "project:"+path+":") {
		t.Fatalf("search: %q %v", out, err)
	}
	exp, err := runCmd(t, ctx, c, memoryCmd, "export")
	if err != nil || !strings.Contains(exp, `"files"`) {
		t.Fatalf("export: %q %v", exp, err)
	}
	out, err = runCmd(t, ctx, c, memoryCmd, "forget", path)
	if err != nil || !strings.Contains(out, "deleted project:") {
		t.Fatalf("forget: %q %v", out, err)
	}
	if _, err := runCmd(t, ctx, c, memoryCmd, "search", "make check"); err == nil {
		t.Fatal("search found a forgotten memory")
	}
	file := filepath.Join(t.TempDir(), "mem.json")
	if err := os.WriteFile(file, []byte(exp), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = runCmd(t, ctx, c, memoryCmd, "import", file)
	if err != nil || !strings.Contains(out, "imported 1 files") {
		t.Fatalf("import: %q %v", out, err)
	}
	if out, err := runCmd(t, ctx, c, memoryCmd, "search", "make check"); err != nil {
		t.Fatalf("search after import: %q %v", out, err)
	}
	if _, err := runCmd(t, ctx, c, memoryCmd, "restore", path); err == nil || !strings.Contains(err.Error(), "no memory revisions") {
		t.Fatalf("restore: %v", err)
	}

	out, err = runCmd(t, ctx, c, instructionsCmd, "show")
	if err != nil || !strings.Contains(out, "AGENTS.md") {
		t.Fatalf("instructions show: %q %v", out, err)
	}
}
