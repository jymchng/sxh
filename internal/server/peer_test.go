package server

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// AUTH-09 (security review 2026-12-11): runtime.restart takes env only
// from a client that is not a process an sxh session started, and over
// HTTP or WebSocket only from loopback.
func TestEnvRefusal(t *testing.T) {
	if why := envRefusal(&ConnInfo{transport: "http", loopback: false}); !strings.Contains(why, "no TLS") {
		t.Errorf("remote http: %q", why)
	}
	if why := envRefusal(&ConnInfo{transport: "ws", loopback: true}); why != "" {
		t.Errorf("loopback ws: %q", why)
	}
	if why := envRefusal(&ConnInfo{transport: "unix", peerPID: os.Getpid()}); why != "" {
		t.Errorf("the daemon's own process: %q", why)
	}
	if why := envRefusal(nil); why != "" {
		t.Errorf("no connection: %q", why)
	}
	for addr, want := range map[string]bool{"127.0.0.1:5000": true, "[::1]:80": true, "10.0.0.2:80": false, "example.com:80": false} {
		if loopbackAddr(addr) != want {
			t.Errorf("loopbackAddr(%s) != %v", addr, want)
		}
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return
	}
	// A child of this process (as a session's command is the daemon's).
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	if !sessionChild(child.Process.Pid) {
		t.Error("a child of the daemon is not a session's process")
	}
	if why := envRefusal(&ConnInfo{transport: "unix", peerPID: child.Process.Pid}); !strings.Contains(why, "a process an sxh session started") {
		t.Errorf("child: %q", why)
	}
	if runtime.GOOS != "linux" {
		return
	}
	// A process that is not our child but carries a session's markers
	// (an adopted background shell): its environment says so. Started
	// through a shell that exits, so it is reparented away from us.
	out, err := exec.Command("sh", "-c", "SXH_SESSION_ID=ses-1 sleep 30 >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		t.Skip(err)
	}
	pid := 0
	for _, c := range strings.TrimSpace(string(out)) {
		pid = pid*10 + int(c-'0')
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})
	time.Sleep(100 * time.Millisecond)
	if !procHasSessionEnv(pid) || !sessionChild(pid) {
		t.Errorf("a process with SXH_SESSION_ID (pid %d) is not a session's process", pid)
	}
	// This test process's parent is no session's.
	if sessionChild(os.Getppid()) {
		t.Error("the test's parent counts as a session's process")
	}
}
