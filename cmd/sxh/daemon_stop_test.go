package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
)

// `sxh daemon stop` with the -config/-socket a daemon was started with
// stops that daemon and no other, against the real binaries. Two
// daemons share the default data directory (their configurations set
// only the socket and the database), which used to give them one pid
// file, <data_dir>/sxh.pid: the second overwrote the first's, so
// stopping one could signal the other, and the first to stop deleted the
// file the other needed. The flags may come before the subcommand.
func TestDaemonStopStopsTheConfiguredDaemonOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("builds sxh and sxh-daemon")
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin+string(filepath.Separator), "./cmd/sxh", "./cmd/sxh-daemon")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	// A short private folder: Unix socket paths are limited to ~100 bytes.
	dir, err := os.MkdirTemp("", "sxhstop")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home := filepath.Join(dir, "home")
	env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_RUNTIME_DIR=" + filepath.Join(dir, "run"), "PATH=" + os.Getenv("PATH")}

	type daemon struct {
		cfg, sock string
		cmd       *exec.Cmd
		done      chan error
	}
	start := func(name string) *daemon {
		d := &daemon{cfg: filepath.Join(dir, name+".json"), sock: filepath.Join(dir, name+".sock"), done: make(chan error, 1)}
		body := fmt.Sprintf(`{"daemon":{"socket":{"path":%q},"database":{"path":%q},"http":{"enabled":false},"log":{"level":"error"}}}`,
			d.sock, filepath.Join(dir, name, "sxh.db"))
		if err := os.WriteFile(d.cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		d.cmd = exec.Command(filepath.Join(bin, "sxh-daemon"), "-settings", d.cfg)
		d.cmd.Env = env
		var stderr bytes.Buffer
		d.cmd.Stderr = &stderr
		if err := d.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { d.done <- d.cmd.Wait() }()
		t.Cleanup(func() { _ = d.cmd.Process.Kill() })
		deadline := time.Now().Add(15 * time.Second)
		for {
			if raw, err := os.ReadFile(config.PIDPath(d.sock)); err == nil && strings.TrimSpace(string(raw)) == fmt.Sprint(d.cmd.Process.Pid) && runtimedir.Live(d.sock) {
				return d
			}
			select {
			case err := <-d.done:
				t.Fatalf("%s exited: %v\n%s", name, err, stderr.String())
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not start\n%s", name, stderr.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	sxh := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, filepath.Join(bin, "sxh"), args...)
		c.Env = env
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("sxh %q: %v\n%s", args, err, out)
		}
		return string(out)
	}
	stopped := func(d *daemon) bool {
		select {
		case <-d.done:
			return true
		case <-time.After(10 * time.Second):
			return false
		}
	}
	alive := func(d *daemon) bool {
		select {
		case <-d.done:
			return false
		default:
			return runtimedir.Live(d.sock)
		}
	}

	a, b := start("a"), start("b")
	if _, err := os.Stat(config.LegacyPIDPath(filepath.Join(home, ".sxh"))); err == nil {
		t.Fatal("a daemon wrote the shared <data_dir>/sxh.pid")
	}
	// Flags before the subcommand.
	if out := sxh("--daemon-settings", a.cfg, "daemon", "stop"); !strings.Contains(out, fmt.Sprintf("stopped, pid %d", a.cmd.Process.Pid)) {
		t.Fatalf("stop a: %s", out)
	}
	if !stopped(a) {
		t.Fatal("daemon a is still running")
	}
	if !alive(b) {
		t.Fatal("stopping a stopped b")
	}
	if _, err := os.Stat(config.PIDPath(a.sock)); err == nil {
		t.Fatal("a left its pid file")
	}
	// The socket form, flags after the subcommand.
	if out := sxh("daemon", "stop", "-socket", b.sock); !strings.Contains(out, fmt.Sprintf("stopped, pid %d", b.cmd.Process.Pid)) {
		t.Fatalf("stop b: %s", out)
	}
	if !stopped(b) {
		t.Fatal("daemon b is still running")
	}
	// stop returns once the process is gone (it held the database lock
	// after closing its socket), so a start right after succeeds.
	again := start("b")
	if out := sxh("daemon", "stop", "-settings", again.cfg); !strings.Contains(out, "stopped, pid") {
		t.Fatalf("stop b again: %s", out)
	}
	if again2 := start("b"); !alive(again2) {
		t.Fatal("restart after stop failed")
	}
}
