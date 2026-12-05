package tui

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/pkg/client"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

// The real daemon binary and the runtime directory (ARCH-12..14): no
// socket flag, no socket setting; the environment alone decides.

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type bareDaemon struct {
	t    *testing.T
	cmd  *exec.Cmd
	logs *lockedBuf
	done chan struct{}
}

// startBare runs the daemon binary with nothing but an environment.
func startBare(t *testing.T, env []string) *bareDaemon {
	t.Helper()
	d := &bareDaemon{t: t, logs: &lockedBuf{}, done: make(chan struct{})}
	d.cmd = exec.Command(harness.DaemonBinary(t), "-log-level", "warn")
	d.cmd.Env = env
	d.cmd.Stdout, d.cmd.Stderr = d.logs, d.logs
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = d.cmd.Wait(); close(d.done) }()
	t.Cleanup(func() { d.stop(syscall.SIGKILL) })
	return d
}

func (d *bareDaemon) stop(sig syscall.Signal) {
	select {
	case <-d.done:
		return
	default:
	}
	_ = d.cmd.Process.Signal(sig)
	select {
	case <-d.done:
	case <-time.After(30 * time.Second):
		_ = d.cmd.Process.Kill()
		<-d.done
	}
}

// capabilities waits until the daemon answers on socket and returns the
// runtime object and the features of runtime.capabilities.
type runtimeCaps struct {
	Features []string `json:"features"`
	Runtime  struct {
		Dir     string `json:"dir"`
		Source  string `json:"source"`
		Socket  string `json:"socket"`
		Refused []struct {
			Dir, Source, Reason string
		} `json:"refused"`
	} `json:"runtime"`
}

func (d *bareDaemon) capabilities(socket string) runtimeCaps {
	d.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		select {
		case <-d.done:
			d.t.Fatalf("the daemon exited:\n%s", d.logs.String())
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c, err := client.DialUnix(ctx, socket, client.Options{})
		if err == nil {
			var caps runtimeCaps
			err = c.Do(ctx, "runtime.capabilities", map[string]any{}, &caps)
			_ = c.Close()
			cancel()
			if err == nil {
				return caps
			}
		}
		cancel()
		if time.Now().After(deadline) {
			d.t.Fatalf("no daemon on %s: %v\n%s", socket, err, d.logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// shortBase is a private directory with a short path (socket addresses
// are limited to about 104 bytes).
func shortBase(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sxr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestDaemonSocketInXDGRuntimeDir(t *testing.T) {
	base := shortBase(t)
	xdg, data := filepath.Join(base, "x"), filepath.Join(base, "d")
	if err := os.Mkdir(xdg, 0o700); err != nil {
		t.Fatal(err)
	}
	env := harness.HermeticEnv(filepath.Join(base, "h"), "XDG_RUNTIME_DIR="+xdg, "SXH_DATA_DIR="+data, "TMPDIR="+base)

	// What a client computes from the same environment, before any
	// daemon exists.
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	t.Setenv("SXH_RUNTIME_DIR", "")
	socket := runtimedir.ClientSocket(data)
	if !strings.HasPrefix(socket, filepath.Join(xdg, "sxh")+"/") || filepath.Base(socket) != "sxh.sock" {
		t.Fatalf("client socket %s is not under %s/sxh", socket, xdg)
	}

	d := startBare(t, env)
	caps := d.capabilities(socket)
	rt := caps.Runtime
	if rt.Socket != socket || rt.Dir != filepath.Dir(socket) || rt.Source != "XDG_RUNTIME_DIR" || len(rt.Refused) != 0 {
		t.Fatalf("runtime: %+v", rt)
	}
	if !strings.Contains(strings.Join(caps.Features, " "), "runtime_dir") {
		t.Fatalf("feature runtime_dir is not advertised: %v", caps.Features)
	}
	// Private directory, private socket, nothing at the old place.
	for path, want := range map[string]os.FileMode{filepath.Join(xdg, "sxh"): 0o700, rt.Dir: 0o700, socket: 0o600} {
		fi, err := os.Lstat(path)
		if err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %o (%v)", path, fi.Mode().Perm(), want, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(data, "sxh.sock")); err == nil {
		t.Error("a socket was created in the data directory")
	}

	// A crash leaves the socket file; the next daemon removes it only
	// because nobody answers on it, and listens again.
	d.stop(syscall.SIGKILL)
	if _, err := os.Lstat(socket); err != nil {
		t.Fatalf("no stale socket after SIGKILL: %v", err)
	}
	d2 := startBare(t, env)
	if got := d2.capabilities(socket).Runtime.Socket; got != socket {
		t.Fatalf("second daemon listens on %s", got)
	}
	// A clean stop removes the socket and the daemon's empty folder.
	d2.stop(syscall.SIGTERM)
	if _, err := os.Lstat(socket); err == nil {
		t.Error("the socket outlived a clean stop")
	}
	if _, err := os.Lstat(rt.Dir); err == nil {
		t.Error("the empty runtime folder outlived a clean stop")
	}
}

// XDG_RUNTIME_DIR that cannot be used (on the machine this was written
// on it is /run/user/0, root's): the daemon says why and uses the next
// candidate. It never binds in the refused one. Where the fallback puts a
// file at XDG_RUNTIME_DIR (CI), the reason quotes its sxh subdirectory,
// so the reason is matched on the quoted prefix.
func TestDaemonFallsBackFromUnusableXDGRuntimeDir(t *testing.T) {
	base := shortBase(t)
	data := filepath.Join(base, "d")
	xdg := "/run/user/0"
	if fi, err := os.Stat(xdg); err != nil || !fi.IsDir() || os.Geteuid() == 0 {
		// No foreign runtime directory here: a file in the way.
		xdg = filepath.Join(base, "x")
		if err := os.WriteFile(xdg, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := harness.HermeticEnv(filepath.Join(base, "h"), "XDG_RUNTIME_DIR="+xdg, "SXH_DATA_DIR="+data, "TMPDIR="+base)
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	t.Setenv("SXH_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", base)
	socket := runtimedir.ClientSocket(data)
	if !strings.HasPrefix(socket, base+"/sxh-") {
		t.Fatalf("client socket %s is not in the per-user temp folder", socket)
	}

	d := startBare(t, env)
	rt := d.capabilities(socket).Runtime
	if rt.Source != "tmp" || rt.Socket != socket {
		t.Fatalf("runtime: %+v", rt)
	}
	if len(rt.Refused) != 1 || rt.Refused[0].Source != "XDG_RUNTIME_DIR" || !strings.Contains(rt.Refused[0].Reason, "'"+xdg) ||
		!strings.Contains(rt.Refused[0].Reason, "SXH_RUNTIME_DIR / XDG_RUNTIME_DIR") {
		t.Fatalf("refused: %+v", rt.Refused)
	}
	logs := d.logs.String()
	if !strings.Contains(logs, "runtime directory refused") || !strings.Contains(logs, xdg) {
		t.Fatalf("the daemon log does not explain the refusal:\n%s", logs)
	}
	d.stop(syscall.SIGTERM)
}
