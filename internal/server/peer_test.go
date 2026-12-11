package server

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// AUTH-09 (security review 2026-12-11 and re-review): runtime.restart
// takes env only over the control Unix socket, from a client judged at
// accept not to be a process an sxh session started; the check fails
// closed. HTTP and WebSocket never carry env.
func TestEnvRefusal(t *testing.T) {
	for _, ci := range []*ConnInfo{
		nil,
		{transport: "http", loopback: true},
		{transport: "ws", loopback: true},
		{transport: "http", loopback: false},
		{transport: "unix", scope: "ses-1"},
		{transport: "unix", peerVerdict: judgePeer(0)},
	} {
		if envRefusal(ci) == "" {
			t.Errorf("%+v: env accepted", ci)
		}
	}
	if why := envRefusal(&ConnInfo{transport: "unix", peerVerdict: judgePeer(os.Getpid())}); why != "" {
		t.Errorf("the daemon's own process: %q", why)
	}
	for addr, want := range map[string]bool{"127.0.0.1:5000": true, "[::1]:80": true, "10.0.0.2:80": false, "example.com:80": false} {
		if loopbackAddr(addr) != want {
			t.Errorf("loopbackAddr(%s) != %v", addr, want)
		}
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		if judgePeer(os.Getppid()) == "" {
			t.Error("an unsupported platform accepts env")
		}
		return
	}
	// The test's parent (go test, under the user's shell) is a plain
	// client.
	if why := judgePeer(os.Getppid()); why != "" {
		t.Errorf("the test's parent: %q", why)
	}
	// A child of this process (as a session's command is the daemon's).
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	if why := judgePeer(child.Process.Pid); !strings.Contains(why, "a process an sxh session started") {
		t.Errorf("child: %q", why)
	}
	// A detached process (setsid -f, nohup … & exit): its parent is a
	// reaper.
	out, err := exec.Command("sh", "-c", "sleep 30 >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		t.Skip(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})
	time.Sleep(100 * time.Millisecond)
	if why := judgePeer(pid); why == "" {
		t.Errorf("a detached process (pid %d) may carry env", pid)
	}
	// Run by a detached shell (setsid -f sh -c '…').
	out, err = exec.Command("sh", "-c", "sh -c 'sleep 30; true' >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		t.Skip(err)
	}
	shpid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	t.Cleanup(func() {
		if p, err := os.FindProcess(shpid); err == nil {
			_ = p.Kill()
		}
	})
	time.Sleep(100 * time.Millisecond)
	if kids, _ := exec.Command("pgrep", "-P", strconv.Itoa(shpid)).Output(); len(kids) > 0 {
		kid, _ := strconv.Atoi(strings.Fields(string(kids))[0])
		t.Cleanup(func() {
			if p, err := os.FindProcess(kid); err == nil {
				_ = p.Kill()
			}
		})
		if why := judgePeer(kid); why == "" {
			t.Errorf("a command of a detached shell (pid %d) may carry env", kid)
		}
	}
	// A process that has exited, or never was.
	dead := exec.Command("true")
	_ = dead.Run()
	if why := judgePeer(dead.Process.Pid); why == "" {
		t.Error("an exited process may carry env")
	}
	if runtime.GOOS != "linux" {
		return
	}
	// The session markers in an ancestor's environment (an adopted
	// background shell that is still under a terminal).
	marked := exec.Command("sh", "-c", "sleep 30")
	marked.Env = append(os.Environ(), "SXH_SESSION_ID=ses-1")
	if err := marked.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = marked.Process.Kill(); _ = marked.Wait() })
	time.Sleep(50 * time.Millisecond)
	p, err := procStat(marked.Process.Pid)
	if err != nil || !p.sessionEnv || p.start == 0 || p.uid != os.Getuid() {
		t.Errorf("procStat of a marked process: %+v %v", p, err)
	}
}
