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

// procEnv reads a process's environment (Linux).
func procEnv(t *testing.T, pid int) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		t.Skipf("no /proc environ: %v", err)
	}
	out := map[string]string{}
	for _, kv := range strings.Split(string(raw), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// AUTH-04, AUTH-09: `sxh daemon restart` carries the provider key variables of
// the calling shell to the new daemon, and only those; a variable the
// caller has not set keeps the old daemon's value; SIGHUP (no caller)
// keeps the old environment. No value reaches the log.
func TestDaemonRestartCarriesKeys(t *testing.T) {
	if testing.Short() {
		t.Skip("builds sxh and sxh-daemon")
	}
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skip("needs /proc")
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin+string(filepath.Separator), "./cmd/sxh", "./cmd/sxh-daemon")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	dir, err := os.MkdirTemp("", "sxhkey")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	base := []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + filepath.Join(dir, ".config"), "SXH_CREDENTIAL_STORE=file",
		"XDG_RUNTIME_DIR=" + filepath.Join(dir, "run"), "PATH=" + os.Getenv("PATH")}
	cfg, sock := filepath.Join(dir, "c.json"), filepath.Join(dir, "d.sock")
	body := fmt.Sprintf(`{"daemon":{"socket":{"path":%q},"database":{"path":%q},"http":{"enabled":false},"log":{"level":"debug"}},
	  "providers":{"gw":{"type":"openai","model":"m","baseUrl":"http://127.0.0.1:9/v1","apiKeyEnv":"GW_KEY","headerEnv":{"X-Team":"GW_TEAM"}}}}`,
		sock, filepath.Join(dir, "db", "sxh.db"))
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "d.log")
	logf, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logf.Close()
	d := exec.Command(filepath.Join(bin, "sxh-daemon"), "-settings", cfg)
	d.Env = append(append([]string{}, base...), "GW_KEY=sk-test-old-key", "GW_TEAM=team-old")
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
			raw, _ := os.ReadFile(logPath)
			t.Fatalf("daemon did not start\n%s", raw)
		}
		time.Sleep(50 * time.Millisecond)
	}
	pidNow := func() int {
		raw, _ := os.ReadFile(config.PIDPath(sock))
		p, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		return p
	}
	waitNew := func(old int) int {
		deadline := time.Now().Add(60 * time.Second)
		for time.Now().Before(deadline) {
			if p := pidNow(); p != 0 && p != old && runtimedir.Live(sock) {
				pids = append(pids, p)
				return p
			}
			time.Sleep(100 * time.Millisecond)
		}
		raw, _ := os.ReadFile(logPath)
		t.Fatalf("no new daemon after %d\n%s", old, raw)
		return 0
	}

	// The caller has a new GW_KEY, no GW_TEAM, and a variable no
	// provider names.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, filepath.Join(bin, "sxh"), "daemon", "restart", "-settings", cfg, "-drain", "1s")
	c.Env = append(append([]string{}, base...), "GW_KEY=sk-test-new-key", "NOT_A_KEY=sk-test-not-named")
	out, err := c.CombinedOutput()
	if err != nil {
		raw, _ := os.ReadFile(logPath)
		t.Fatalf("sxh daemon restart: %v\n%s\n%s", err, out, raw)
	}
	if !strings.Contains(string(out), "Provider key variables taken from this shell: GW_KEY") || strings.Contains(string(out), "sk-test") {
		t.Fatalf("restart output:\n%s", out)
	}
	second := waitNew(d.Process.Pid)
	env := procEnv(t, second)
	if env["GW_KEY"] != "sk-test-new-key" {
		t.Errorf("the new daemon's GW_KEY = %q, want the caller's", env["GW_KEY"])
	}
	if env["GW_TEAM"] != "team-old" {
		t.Errorf("GW_TEAM (unset in the caller) = %q, want the old daemon's", env["GW_TEAM"])
	}
	if _, ok := env["NOT_A_KEY"]; ok {
		t.Error("a variable no provider names was carried")
	}

	// `sxh daemon env` reports the carried variable by name only.
	e := exec.CommandContext(ctx, filepath.Join(bin, "sxh"), "daemon", "env", "-settings", cfg)
	e.Env = append(append([]string{}, base...), "GW_KEY=sk-test-new-key")
	envOut, err := e.CombinedOutput()
	if err != nil || !strings.Contains(string(envOut), "GW_KEY") || !strings.Contains(string(envOut), "carried by a restart") ||
		!strings.Contains(string(envOut), "same as this shell") || strings.Contains(string(envOut), "sk-test") {
		t.Errorf("sxh daemon env: %v\n%s", err, envOut)
	}

	// From inside an sxh session (security review 2026-12-11), the
	// shell's keys are not carried: a project's settings env may have
	// set them for that session only.
	in := exec.CommandContext(ctx, filepath.Join(bin, "sxh"), "daemon", "restart", "-settings", cfg, "-drain", "1s")
	in.Env = append(append([]string{}, base...), "GW_KEY=sk-test-session-only", "SXH_SESSION_ID=ses-test")
	inOut, err := in.CombinedOutput()
	if err != nil || !strings.Contains(string(inOut), "no provider key was taken from this shell") || strings.Contains(string(inOut), "taken from this shell: GW_KEY") {
		t.Fatalf("restart inside a session: %v\n%s", err, inOut)
	}
	second2 := waitNew(second)
	if env := procEnv(t, second2); env["GW_KEY"] != "sk-test-new-key" {
		t.Errorf("a restart inside a session carried GW_KEY=%q", env["GW_KEY"])
	}
	second = second2

	// SIGHUP has no caller: the next daemon keeps this environment.
	if err := syscall.Kill(second, syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	third := waitNew(second)
	if env := procEnv(t, third); env["GW_KEY"] != "sk-test-new-key" || env["GW_TEAM"] != "team-old" {
		t.Errorf("after SIGHUP: GW_KEY=%q GW_TEAM=%q", env["GW_KEY"], env["GW_TEAM"])
	}
	time.Sleep(300 * time.Millisecond)
	if raw, _ := os.ReadFile(logPath); strings.Contains(string(raw), "sk-test") {
		t.Errorf("a key value reached the daemon log:\n%s", raw)
	}
}
