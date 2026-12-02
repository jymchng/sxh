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

	res := run(t, reg, "write_file", `{"path":"src/main.go","content":"package main\n"}`)
	if res.IsError || !strings.Contains(res.Output, "wrote") {
		t.Fatalf("write: %+v", res)
	}
	res = run(t, reg, "read_file", `{"path":"src/main.go"}`)
	if res.IsError || strings.TrimSpace(res.Output) != "package main" {
		t.Fatalf("read: %+v", res)
	}
	res = run(t, reg, "edit_file", `{"path":"src/main.go","old_string":"main","new_string":"app"}`)
	if res.IsError {
		t.Fatalf("edit: %+v", res)
	}
	if out := run(t, reg, "read_file", `{"path":"src/main.go"}`).Output; !strings.Contains(out, "app") {
		t.Fatalf("edit not applied: %q", out)
	}
	res = run(t, reg, "edit_file", `{"path":"src/main.go","old_string":"absent"}`)
	if !res.IsError {
		t.Fatal("missing old_string must be an error result")
	}
	res = run(t, reg, "list_directory", `{"path":"."}`)
	if res.IsError || !strings.Contains(res.Output, "src") {
		t.Fatalf("list: %+v", res)
	}
	res = run(t, reg, "search_files", `{"pattern":"*.go"}`)
	if res.IsError || !strings.Contains(res.Output, "src/app.go") && !strings.Contains(res.Output, "main.go") {
		t.Fatalf("search files: %+v", res)
	}
	res = run(t, reg, "search_text", `{"query":"app"}`)
	if res.IsError || !strings.Contains(res.Output, "src/main.go") {
		t.Fatalf("search text: %+v", res)
	}
	res = run(t, reg, "read_file", `{"path":"../../etc/passwd"}`)
	if !res.IsError {
		t.Fatal("path escape must be rejected")
	}
	res = run(t, reg, "read_file", `{"path":"/etc/passwd"}`)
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
	res := run(t, reg, "execute_shell", `{"command":"echo hi; pwd"}`)
	if res.IsError || !strings.Contains(res.Output, "hi") {
		t.Fatalf("shell: %+v", res)
	}
	res = run(t, reg, "execute_shell", `{"command":"exit 7"}`)
	if !res.IsError || res.Data["exit_code"] != 7 {
		t.Fatalf("nonzero exit: %+v", res)
	}
	if _, err := regGet(reg, "execute_shell").Execute(context.Background(), json.RawMessage(`{"command":""}`)); err == nil {
		t.Fatal("empty command must fail validation")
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
	res, err := regGet(reg, "execute_shell").Execute(context.Background(), json.RawMessage(`{"command":"sleep 30"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || res.Data["timed_out"] != true {
		t.Fatalf("timeout result: %+v", res)
	}
}

func TestGitTools(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ws, reg := testWorkspace(t)
	root := ws.Root()

	runCmd(t, root, "git", "init", "-q", "-b", "main")
	runCmd(t, root, "git", "config", "user.email", "test@sxh.local")
	runCmd(t, root, "git", "config", "user.name", "sxh test")

	run(t, reg, "write_file", `{"path":"a.txt","content":"hello"}`)
	res := run(t, reg, "git_status", `{}`)
	if res.IsError || !strings.Contains(res.Output, "a.txt") {
		t.Fatalf("status: %+v", res)
	}
	res = run(t, reg, "git_diff", `{}`)
	if res.IsError {
		t.Fatalf("diff: %+v", res)
	}
	res = run(t, reg, "git_commit", `{"message":"initial"}`)
	if res.IsError {
		t.Fatalf("commit: %+v", res)
	}
	res = run(t, reg, "git_status", `{}`)
	if res.IsError || strings.TrimSpace(res.Output) != "clean" {
		t.Fatalf("status after commit: %+v", res)
	}

	res = run(t, reg, "create_worktree", `{"name":"feature-1"}`)
	if res.IsError || !strings.Contains(res.Output, "feature-1") {
		t.Fatalf("worktree add: %+v", res)
	}
	wts, err := workspace.NewGit(root).WorktreeList(context.Background())
	if err != nil || len(wts) < 2 {
		t.Fatalf("worktree list: %v %+v", err, wts)
	}
	res = run(t, reg, "remove_worktree", `{"name":"feature-1"}`)
	if res.IsError {
		t.Fatalf("worktree remove: %+v", res)
	}
	res = run(t, reg, "create_worktree", `{"name":"../escape"}`)
	if !res.IsError {
		t.Fatal("bad worktree name must be rejected")
	}
}

func TestRegistryOperations(t *testing.T) {
	_, reg := testWorkspace(t)
	defs := reg.List()
	if len(defs) != 12 {
		t.Fatalf("builtin count = %d", len(defs))
	}
	if reg.Unregister("read_file") != true {
		t.Fatal("unregister existing must be true")
	}
	if reg.Unregister("read_file") != false {
		t.Fatal("unregister missing must be false")
	}
	if _, err := reg.Get("read_file"); err == nil {
		t.Fatal("removed tool must be gone")
	}
	if err := regGet(reg, "write_file").Definition(); err.Name != "write_file" {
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
