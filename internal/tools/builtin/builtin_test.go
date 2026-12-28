package builtin

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

func testWorkspace(t *testing.T) (*workspace.Workspace, *tools.Registry) {
	t.Helper()
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := RegisterAll(reg, ws, DefaultShellConfig()); err != nil {
		t.Fatal(err)
	}
	return ws, reg
}

func run(t *testing.T, reg *tools.Registry, name, input string) tools.Result {
	t.Helper()
	res, err := regGet(reg, name).Execute(context.Background(), json.RawMessage(input))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func regGet(reg *tools.Registry, name string) tools.Tool {
	tool, err := reg.Get(name)
	if err != nil {
		panic(err)
	}
	return tool
}

func TestFileToolsLifecycle(t *testing.T) {
	_, reg := testWorkspace(t)

	res := run(t, reg, "Write", `{"path":"src/main.go","content":"package main\n"}`)
	if res.IsError || res.Output != "File created successfully at: src/main.go (file state is current in your context — no need to Read it back)" {
		t.Fatalf("write: %+v", res)
	}
	res = run(t, reg, "Read", `{"path":"src/main.go"}`)
	if res.IsError || res.Output != "1\tpackage main\n2\t" {
		t.Fatalf("read: %+v", res)
	}
	res = run(t, reg, "Edit", `{"path":"src/main.go","old_string":"main","new_string":"app"}`)
	if res.IsError || res.Output != "The file src/main.go has been updated successfully. (file state is current in your context — no need to Read it back)" {
		t.Fatalf("edit: %+v", res)
	}
	if out := run(t, reg, "Read", `{"path":"src/main.go"}`).Output; !strings.Contains(out, "app") {
		t.Fatalf("edit not applied: %q", out)
	}
	res = run(t, reg, "Edit", `{"path":"src/main.go","old_string":"absent"}`)
	if !res.IsError {
		t.Fatal("missing old_string must be an error result")
	}
	res = run(t, reg, "Glob", `{"pattern":"*.go"}`)
	if res.IsError || !strings.Contains(res.Output, "src/app.go") && !strings.Contains(res.Output, "main.go") {
		t.Fatalf("search files: %+v", res)
	}
	res = run(t, reg, "Grep", `{"query":"app"}`)
	if res.IsError || !strings.Contains(res.Output, "src/main.go") {
		t.Fatalf("search text: %+v", res)
	}
	res = run(t, reg, "Read", `{"path":"../../etc/passwd"}`)
	if !res.IsError {
		t.Fatal("path escape must be rejected")
	}
	res = run(t, reg, "Read", `{"path":"/etc/passwd"}`)
	if !res.IsError {
		t.Fatal("absolute escape must be rejected")
	}
}

func TestSymlinkEscapeRejected(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ws")
	ws, err := workspace.New(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(root, "leak")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ws.Resolve("leak/passwd"); err == nil {
		t.Fatal("symlink escape must be rejected")
	}
}

func TestShellTool(t *testing.T) {
	_, reg := testWorkspace(t)
	res := run(t, reg, "Bash", `{"command":"echo hi; pwd"}`)
	if res.IsError || !strings.Contains(res.Output, "hi") {
		t.Fatalf("shell: %+v", res)
	}
	res = run(t, reg, "Bash", `{"command":"exit 7"}`)
	if !res.IsError || res.Data["exit_code"] != 7 {
		t.Fatalf("nonzero exit: %+v", res)
	}
	// Claude Code 2.1.358 (live, OWN-122): an empty command runs and
	// prints nothing.
	if res := run(t, reg, "Bash", `{"command":""}`); res.IsError || res.Output != "(Bash completed with no output)" {
		t.Fatalf("empty command: %+v", res)
	}
}

func TestShellToolTimeout(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ws")
	ws, _ := workspace.New(root)
	reg := tools.NewRegistry()
	cfg := DefaultShellConfig()
	cfg.Timeout = 300 * time.Millisecond
	if err := RegisterAll(reg, ws, cfg); err != nil {
		t.Fatal(err)
	}
	res, err := regGet(reg, "Bash").Execute(context.Background(), json.RawMessage(`{"command":"sleep 30"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || res.Data["timed_out"] != true {
		t.Fatalf("timeout result: %+v", res)
	}
}

func TestRegistryOperations(t *testing.T) {
	_, reg := testWorkspace(t)
	defs := reg.List()
	if len(defs) != 7 {
		t.Fatalf("builtin count = %d", len(defs))
	}
	if reg.Unregister("Read") != true {
		t.Fatal("unregister existing must be true")
	}
	if reg.Unregister("Read") != false {
		t.Fatal("unregister missing must be false")
	}
	if _, err := reg.Get("Read"); err == nil {
		t.Fatal("removed tool must be gone")
	}
	if err := regGet(reg, "Write").Definition(); err.Name != "Write" {
		t.Fatal("definition name")
	}
	names := reg.Names()
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Fatalf("names not sorted: %v", names)
		}
	}
}

func runCmd(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

// PERF-GUARD-09: Read, Write and Edit name the file they really touched
// (its links resolved), so the daemon's after-call hooks do not ask the
// file system again where the call's path leads.
func TestFileToolsReportRealPath(t *testing.T) {
	ws, reg := testWorkspace(t)
	if err := os.MkdirAll(filepath.Join(ws.Root(), "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(ws.Root(), "link")); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(ws.Root())
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "real", "a.md")
	for _, c := range []struct{ tool, input string }{
		{"Write", `{"file_path":"link/a.md","content":"one\n"}`},
		{"Read", `{"file_path":"link/a.md"}`},
		{"Edit", `{"file_path":"link/a.md","old_string":"one","new_string":"two"}`},
	} {
		res := run(t, reg, c.tool, c.input)
		if res.IsError || res.Real != want {
			t.Errorf("%s: real %q, want %q (%+v)", c.tool, res.Real, want, res)
		}
	}
	if res := run(t, reg, "Read", `{"file_path":"link/missing.md"}`); !res.IsError || res.Real != "" {
		t.Errorf("a failed Read names a file: %+v", res)
	}
}
