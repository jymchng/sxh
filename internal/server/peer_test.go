package server

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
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
	// A new session: no controlling terminal, as setsid -f gives.
	detached := func(script string) *exec.Cmd {
		c := exec.Command("sh", "-c", script)
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return c
	}
	out, err := detached("sleep 30 >/dev/null 2>&1 & echo $!").Output()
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
	out, err = detached("sh -c 'sleep 30; true' >/dev/null 2>&1 & echo $!").Output()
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

// Third review (2026-12-11): a reaper or pid 1 as the parent counts
// only for a client without a controlling terminal. WSL's /init, a
// container's pid 1 or tini, and docker exec's ppid 0 under a terminal
// are ordinary terminals; detached clients are still refused.
func TestJudgePeerChains(t *testing.T) {
	uid := os.Getuid()
	const sxh, sh, parent = 900001, 900002, 900003
	type chain map[int]procInfo
	run := func(c chain, mutate func(n int) chain) string {
		old := procStat
		t.Cleanup(func() { procStat = old })
		n := 0
		procStat = func(pid int) (procInfo, error) {
			cur := c
			if pid == sxh {
				n++
				if mutate != nil {
					cur = mutate(n)
				}
			}
			p, ok := cur[pid]
			if !ok {
				return procInfo{}, os.ErrNotExist
			}
			return p, nil
		}
		return judgePeer(sxh)
	}
	user := func(ppid int, comm string, tty bool) procInfo {
		return procInfo{ppid: ppid, uid: uid, start: 7, comm: comm, tty: tty, envKnown: true}
	}
	// pid 1's environment can be read by root alone.
	initd := procInfo{ppid: 1, uid: 0, comm: "init", envKnown: uid == 0}
	ok := map[string]chain{
		"WSL2 shell under /init": {sxh: user(sh, "sxh", true), sh: user(parent, "bash", true), parent: initd},
		"sxh run by /init":       {sxh: user(parent, "sxh", true), parent: initd},
		"docker exec -it":        {sxh: user(sh, "sxh", true), sh: user(0, "bash", true)},
		"docker run -it, tini":   {sxh: user(sh, "sxh", true), sh: user(parent, "sh", true), parent: user(0, "tini", true)},
		"docker run -it, pid 1":  {sxh: user(sh, "sxh", true), sh: user(1, "bash", true)},
		"a desktop terminal":     {sxh: user(sh, "sxh", true), sh: user(parent, "zsh", true), parent: user(1, "kitty", false)},
	}
	for name, c := range ok {
		if why := run(c, nil); why != "" {
			t.Errorf("%s: refused: %s", name, why)
		}
	}
	refused := map[string]chain{
		"setsid -f sxh":         {sxh: user(1, "sxh", false)},
		"setsid -f sh -c":       {sxh: user(sh, "sxh", false), sh: user(parent, "sh", false), parent: user(1, "systemd", false)},
		"nohup under tini":      {sxh: user(parent, "sxh", false), parent: user(0, "tini", false)},
		"a session's marker":    {sxh: user(sh, "sxh", true), sh: procInfo{ppid: 1, uid: uid, start: 3, comm: "bash", tty: true, envKnown: true, sessionEnv: true}},
		"an unreadable process": {},
	}
	if runtime.GOOS == "linux" {
		refused["an unreadable environment"] = chain{sxh: {ppid: sh, uid: uid, start: 7, comm: "sxh", tty: true}, sh: user(1, "bash", true)}
	}
	for name, c := range refused {
		if why := run(c, nil); why == "" {
			t.Errorf("%s: env accepted", name)
		}
	}
	// The pid is reused between the first and the last look.
	base := chain{sxh: user(sh, "sxh", true), sh: user(1, "bash", true)}
	if why := run(base, func(n int) chain {
		if n == 1 {
			return base
		}
		return chain{sxh: {ppid: sh, uid: uid, start: 99, comm: "sxh", tty: true, envKnown: true}, sh: base[sh]}
	}); !strings.Contains(why, "exited") {
		t.Errorf("reused pid: %q", why)
	}
}

// TestAtTerminal (OWN-120): application.Caller.Terminal, which lets a
// session take plugin directories as a person's own choice, holds only
// for an admin on the Unix control socket whose process was cleared at
// accept and has a controlling terminal. Everything else fails closed.
func TestAtTerminal(t *testing.T) {
	ok := func() *ConnInfo {
		return &ConnInfo{transport: "unix", role: attachment.Admin, peerTTY: true}
	}
	if !atTerminal(ok()) {
		t.Fatal("an admin at a terminal on the control socket is not at a terminal")
	}
	for name, change := range map[string]func(*ConnInfo){
		"http":               func(c *ConnInfo) { c.transport, c.loopback = "http", true },
		"websocket":          func(c *ConnInfo) { c.transport, c.loopback = "ws", true },
		"a session's socket": func(c *ConnInfo) { c.scope = "ses-1" },
		"no terminal":        func(c *ConnInfo) { c.peerTTY = false },
		"a session's child":  func(c *ConnInfo) { c.peerVerdict = "env is refused from a process an sxh session started" },
		"unknown process":    func(c *ConnInfo) { c.peerVerdict = judgePeer(0) },
		"approver":           func(c *ConnInfo) { c.role = attachment.Approver },
		"controller":         func(c *ConnInfo) { c.role = attachment.Controller },
		"observer":           func(c *ConnInfo) { c.role = attachment.Observer },
	} {
		c := ok()
		change(c)
		if atTerminal(c) {
			t.Errorf("%s: at a terminal", name)
		}
	}
	if atTerminal(nil) {
		t.Error("no connection: at a terminal")
	}
	if peerHasTTY(0) || peerHasTTY(-1) {
		t.Error("an unknown process has a terminal")
	}
	saved := procStat
	defer func() { procStat = saved }()
	procStat = func(pid int) (procInfo, error) { return procInfo{tty: pid == 7}, nil }
	if !peerHasTTY(7) || peerHasTTY(8) {
		t.Error("peerHasTTY does not follow the process")
	}
}
