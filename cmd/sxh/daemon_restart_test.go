package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
)

// `sxh daemon restart` restarts the daemon in place against the real
// binaries: a new process serves the same socket file (same inode), and
// the command reports both pids.
func TestDaemonRestartKeepsTheSocket(t *testing.T) {
	if testing.Short() {
		t.Skip("builds sxh and sxh-daemon")
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin+string(filepath.Separator), "./cmd/sxh", "./cmd/sxh-daemon")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	dir, err := os.MkdirTemp("", "sxhrst")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	env := []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + filepath.Join(dir, ".config"),
		"XDG_RUNTIME_DIR=" + filepath.Join(dir, "run"), "PATH=" + os.Getenv("PATH")}
	cfg, sock := filepath.Join(dir, "c.json"), filepath.Join(dir, "d.sock")
	body := fmt.Sprintf(`{"daemon":{"socket":{"path":%q},"database":{"path":%q},"http":{"enabled":false},"log":{"level":"error"}}}`,
		sock, filepath.Join(dir, "db", "sxh.db"))
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	logf, err := os.Create(filepath.Join(dir, "d.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logf.Close()
	d := exec.Command(filepath.Join(bin, "sxh-daemon"), "-settings", cfg)
	d.Env = env
	d.Stdout, d.Stderr = logf, logf
	d.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = d.Wait() }()
	pids := []int{d.Process.Pid}
	t.Cleanup(func() {
		for _, p := range pids {
			_ = syscall.Kill(p, syscall.SIGTERM)
		}
		time.Sleep(500 * time.Millisecond)
	})
	deadline := time.Now().Add(15 * time.Second)
	for !runtimedir.Live(sock) {
		if time.Now().After(deadline) {
			raw, _ := os.ReadFile(logf.Name())
			t.Fatalf("daemon did not start\n%s", raw)
		}
		time.Sleep(50 * time.Millisecond)
	}
	ino := func() uint64 {
		fi, err := os.Lstat(sock)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Sys().(*syscall.Stat_t).Ino
	}
	before := ino()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, filepath.Join(bin, "sxh"), "daemon", "restart", "-settings", cfg, "-drain", "2s")
	c.Env = env
	out, err := c.CombinedOutput()
	if err != nil {
		raw, _ := os.ReadFile(logf.Name())
		t.Fatalf("sxh daemon restart: %v\n%s\n%s", err, out, raw)
	}
	raw, _ := os.ReadFile(config.PIDPath(sock))
	newPID, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	pids = append(pids, newPID)
	want := fmt.Sprintf("restarted, pid %d -> %d", d.Process.Pid, newPID)
	if !strings.Contains(string(out), want) || newPID == d.Process.Pid {
		t.Fatalf("output %q, want %q", out, want)
	}
	if ino() != before {
		t.Fatal("the socket file was replaced")
	}
}
