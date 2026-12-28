package server_test

// L3 tests of session sockets across daemon restarts, against the real
// sxh-daemon binary (docs/protocol/transport.md "Session sockets across
// restarts"): a planned restart hands every listening socket to the new
// process (no refused connection, the socket file never disappears), and
// a daemon started after kill -9 binds every open session's socket again
// at the same path with the same token.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/pkg/client"
)

var (
	daemonBinOnce sync.Once
	daemonBinDir  string
	daemonBinErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if daemonBinDir != "" {
		_ = os.RemoveAll(daemonBinDir)
	}
	os.Exit(code)
}

// daemonBinary builds cmd/sxh-daemon once per test run.
func daemonBinary(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds and runs sxh-daemon")
	}
	daemonBinOnce.Do(func() {
		daemonBinDir, daemonBinErr = os.MkdirTemp("", "sxhbin")
		if daemonBinErr != nil {
			return
		}
		build := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(daemonBinDir, "sxh-daemon"), "./cmd/sxh-daemon")
		build.Dir = filepath.Join("..", "..")
		if out, err := build.CombinedOutput(); err != nil {
			daemonBinErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if daemonBinErr != nil {
		t.Fatal(daemonBinErr)
	}
	return filepath.Join(daemonBinDir, "sxh-daemon")
}

// realDaemon is an sxh-daemon process tree on one configuration.
type realDaemon struct {
	t                    *testing.T
	bin, dir, cfg, sock  string
	data, log, sessions  string
	cmd                  *exec.Cmd
	done                 chan struct{}
	logFile              *os.File
	lastPID              int
	stopped              bool
	mu                   sync.Mutex
	pidsToStopOnCleanups []int
}

func newRealDaemon(t *testing.T) *realDaemon { t.Helper(); return newRealDaemonWith(t, "") }

// newRealDaemonWith is newRealDaemon with extra "daemon" section configuration
// members (a JSON fragment such as `"permissions":{...}`) and, when
// script is set, the fake provider scripted by that JSON.
func newRealDaemonWith(t *testing.T, extra string, script ...string) *realDaemon {
	t.Helper()
	bin := daemonBinary(t)
	// A short private folder: Unix socket paths are limited to ~100 bytes.
	dir, err := os.MkdirTemp("", "sxhrs")
	if err != nil {
		t.Fatal(err)
	}
	d := &realDaemon{t: t, bin: bin, dir: dir, cfg: filepath.Join(dir, "cfg.json"),
		sock: filepath.Join(dir, "rt", "sxh.sock"), data: filepath.Join(dir, "data"), log: filepath.Join(dir, "daemon.log")}
	d.sessions = filepath.Join(d.data, "sessions")
	if err := os.MkdirAll(filepath.Dir(d.sock), 0o700); err != nil {
		t.Fatal(err)
	}
	scriptPath := ""
	if len(script) > 0 {
		scriptPath = filepath.Join(dir, "script.json")
		if err := os.WriteFile(scriptPath, []byte(script[0]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if extra != "" {
		extra = "," + extra
	}
	// extra holds further keys of the "daemon" section.
	body := fmt.Sprintf(`{"daemon":{"dataDir":%q,"socket":{"path":%q},"http":{"enabled":false},"log":{"level":"info"},"workspace":{"requireTrust":false}%s},
		"model":"f/fake-1","providers":{"f":{"type":"fake","scriptPath":%q}}}`, d.data, d.sock, extra, scriptPath)
	if err := os.WriteFile(d.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if d.logFile, err = os.OpenFile(d.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.stopAll()
		_ = d.logFile.Close()
		if t.Failed() {
			raw, _ := os.ReadFile(d.log)
			t.Logf("daemon log:\n%s", raw)
		}
		_ = os.RemoveAll(dir)
	})
	return d
}

// start runs a daemon and waits until it answers.
func (d *realDaemon) start() int {
	d.t.Helper()
	cmd := exec.Command(d.bin, "-settings", d.cfg)
	cmd.Env = append(os.Environ(), "HOME="+d.dir, "XDG_CONFIG_HOME="+filepath.Join(d.dir, "cfghome"),
		"XDG_STATE_HOME="+filepath.Join(d.dir, "statehome"))
	cmd.Stdout, cmd.Stderr = d.logFile, d.logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		d.t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	d.mu.Lock()
	d.cmd, d.done = cmd, done
	d.pidsToStopOnCleanups = append(d.pidsToStopOnCleanups, cmd.Process.Pid)
	d.mu.Unlock()
	return d.waitPID(func(pid int) bool { return pid == cmd.Process.Pid }, 20*time.Second)
}

// waitPID waits until the pid file names a process accepted by ok and
// the control socket answers runtime.health.
func (d *realDaemon) waitPID(ok func(int) bool, within time.Duration) int {
	d.t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(config.PIDPath(d.sock))
		pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err == nil && pid > 0 && ok(pid) && runtimedir.Live(d.sock) {
			c, err := client.DialUnix(context.Background(), d.sock, client.Options{})
			if err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, err = c.Health(ctx)
				cancel()
				_ = c.Close()
				if err == nil {
					d.mu.Lock()
					d.lastPID = pid
					d.pidsToStopOnCleanups = append(d.pidsToStopOnCleanups, pid)
					d.mu.Unlock()
					return pid
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	d.t.Fatalf("no daemon answered on %s within %s", d.sock, within)
	return 0
}

func (d *realDaemon) stopAll() {
	d.mu.Lock()
	pids := append([]int(nil), d.pidsToStopOnCleanups...)
	d.mu.Unlock()
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(15 * time.Second)
	for _, pid := range pids {
		for alive(pid) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if alive(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

func alive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	// A zombie (exited, not yet reaped) counts as gone.
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	if i := strings.LastIndexByte(string(raw), ')'); i > 0 && i+2 < len(raw) {
		return raw[i+2] != 'Z'
	}
	return true
}

func (d *realDaemon) control(t *testing.T) *client.Client {
	t.Helper()
	c, err := client.DialUnix(context.Background(), d.sock, client.Options{ClientID: "restart-test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func (d *realDaemon) session(t *testing.T, c *client.Client, name string) (string, client.SessionSocket) {
	t.Helper()
	ws := filepath.Join(d.dir, name)
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := c.SessionCreate(context.Background(), name, ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := s["id"].(string)
	return sid, attachSock(t, c, sid, "controller")
}

// onSession connects to a session socket, attaches as controller and
// subscribes after cursor.
func onSession(t *testing.T, ss client.SessionSocket, sid string, cursor int64) (*client.Client, *client.EventStream) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sc, err := client.DialSession(ctx, ss, client.Options{ClientID: "restart-test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sc.Close() })
	if _, err := sc.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	st, err := sc.Subscribe(ctx, sid, cursor, 1024)
	if err != nil {
		t.Fatal(err)
	}
	return sc, st
}

// runTurn submits a prompt and returns the durable sequences seen up to its
// turn.completed, checking they follow cursor without gaps or repeats.
func runTurn(t *testing.T, sc *client.Client, st *client.EventStream, sid, input string, cursor int64) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := sc.TurnSubmit(ctx, sid, input, ""); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case env, ok := <-st.C:
			if !ok {
				t.Fatalf("stream ended at cursor %d", cursor)
			}
			if env.Sequence > 0 {
				if env.Sequence != cursor+1 {
					t.Fatalf("event %s #%d after #%d: gap or repeat", env.Type, env.Sequence, cursor)
				}
				cursor = env.Sequence
			}
			if env.Type == client.EventTurnCompleted {
				return cursor
			}
		case <-ctx.Done():
			t.Fatalf("no turn.completed (cursor %d)", cursor)
		}
	}
}

func inode(t *testing.T, p string) uint64 {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

// watch records, until stop, every moment a path is missing and every
// refused connection attempt on the control socket.
func watch(paths []string, dial string) (stop func() (missing, refused []string, dials int64)) {
	var mu sync.Mutex
	var missing, refused []string
	var dials atomic.Int64
	quit := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-quit:
				return
			default:
			}
			for _, p := range paths {
				if _, err := os.Lstat(p); err != nil {
					mu.Lock()
					missing = append(missing, p+": "+err.Error())
					mu.Unlock()
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-quit:
				return
			default:
			}
			c, err := net.DialTimeout("unix", dial, time.Second)
			dials.Add(1)
			if err != nil {
				mu.Lock()
				refused = append(refused, err.Error())
				mu.Unlock()
			} else {
				_ = c.Close()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	return func() ([]string, []string, int64) {
		close(quit)
		wg.Wait()
		mu.Lock()
		defer mu.Unlock()
		return missing, refused, dials.Load()
	}
}

func registryPID(t *testing.T, d *realDaemon, ss client.SessionSocket) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(d.sessions, strings.TrimSuffix(filepath.Base(ss.Path), ".sock")+".json"))
	if err != nil {
		return 0
	}
	var r struct {
		PID int `json:"pid"`
	}
	_ = json.Unmarshal(raw, &r)
	return r.PID
}

func waitRegistryPID(t *testing.T, d *realDaemon, ss client.SessionSocket, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for registryPID(t, d, ss) != pid {
		if time.Now().After(deadline) {
			t.Fatalf("registry pid %d, want %d", registryPID(t, d, ss), pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A planned restart (runtime.restart) hands the control socket and every
// session socket to the new daemon process: the socket files (same
// inodes) never disappear, no connection attempt is refused, the session
// socket keeps its path and token, and a client resumes its event stream
// from its last sequence and runs a new turn.
func TestSessionSocketsSurviveRestartHandover(t *testing.T) {
	d := newRealDaemon(t)
	oldPID := d.start()
	c := d.control(t)
	sid, ss := d.session(t, c, "ho")
	sc, st := onSession(t, ss, sid, 0)
	cursor := runTurn(t, sc, st, sid, "before the restart", 0)
	ctlIno, sockIno := inode(t, d.sock), inode(t, ss.Path)

	stop := watch([]string{d.sock, ss.Path}, d.sock)
	var res map[string]any
	if err := c.Do(context.Background(), "runtime.restart", map[string]any{"drain_ms": 5000}, &res); err != nil {
		t.Fatalf("runtime.restart: %v", err)
	}
	if res["restarting"] != true {
		t.Fatalf("runtime.restart: %v", res)
	}
	newPID := d.waitPID(func(pid int) bool { return pid != oldPID }, 60*time.Second)
	// The old process is gone; the old connections ended.
	select {
	case <-d.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the old daemon did not exit")
	}
	select {
	case <-sc.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the session connection of the old daemon is still open")
	}
	time.Sleep(100 * time.Millisecond)
	missing, refused, dials := stop()
	if len(missing) > 0 || len(refused) > 0 {
		t.Fatalf("during the restart (%d dials): missing %v; refused %v", dials, missing, refused)
	}
	if inode(t, d.sock) != ctlIno || inode(t, ss.Path) != sockIno {
		t.Fatal("a socket file was replaced: the listening sockets were not handed over")
	}
	t.Logf("restart %d -> %d, %d connection attempts during it, none refused", oldPID, newPID, dials)
	if os.Getenv("SXH_TEST_DUMP_LOG") != "" {
		raw, _ := os.ReadFile(d.log)
		t.Logf("log:\n%s", raw)
	}

	// Same path, same token: the client reconnects and resumes.
	sc2, st2 := onSession(t, ss, sid, cursor)
	if again := attachSock(t, d.control(t), sid, "controller"); again != ss {
		t.Fatalf("session.attach after the restart: %+v, want %+v", again, ss)
	}
	runTurn(t, sc2, st2, sid, "after the restart", cursor)
	waitRegistryPID(t, d, ss, newPID)
}

// SIGHUP restarts the same way, and a restart whose new process cannot
// start (a configuration it refuses) leaves the old daemon serving.
func TestDaemonRestartSIGHUPAndFailedRestart(t *testing.T) {
	d := newRealDaemon(t)
	oldPID := d.start()
	c := d.control(t)
	_, ss := d.session(t, c, "hup")

	// A broken configuration: the successor exits before it is armed.
	good, _ := os.ReadFile(d.cfg)
	if err := os.WriteFile(d.cfg, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(oldPID, syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	// The daemon says when its restart has failed: wait for that line
	// (a fixed 1.5 s was too short on a busy machine: the successor had
	// not yet been started, read its configuration and exited), then
	// check that the old daemon is still there and answers.
	var raw []byte
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if raw, _ = os.ReadFile(d.log); bytes.Contains(raw, []byte("restart failed")) || !alive(oldPID) {
			break
		}
	}
	if !alive(oldPID) {
		t.Fatal("a failed restart stopped the daemon")
	}
	if !bytes.Contains(raw, []byte("restart failed")) {
		t.Fatalf("no restart failure logged:\n%s", raw)
	}
	if _, err := c.Health(context.Background()); err != nil {
		t.Fatalf("the old daemon no longer answers after a failed restart: %v", err)
	}

	if err := os.WriteFile(d.cfg, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(oldPID, syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	newPID := d.waitPID(func(pid int) bool { return pid != oldPID }, 60*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sc, err := client.DialSession(ctx, ss, client.Options{})
	if err != nil {
		t.Fatalf("session socket after SIGHUP: %v", err)
	}
	defer sc.Close()
	waitRegistryPID(t, d, ss, newPID)
}

// After kill -9 the next daemon binds the socket of every open session
// again, at the same path with the same token (from its 0600 key file);
// the files of a session that no longer exists are reaped. A client
// resumes its stream from its last sequence.
func TestSessionSocketsRebindAfterCrash(t *testing.T) {
	d := newRealDaemon(t)
	pid := d.start()
	c := d.control(t)
	sid, ss := d.session(t, c, "crash")
	sc, st := onSession(t, ss, sid, 0)
	cursor := runTurn(t, sc, st, sid, "before the crash", 0)

	// A key file of a session that does not exist, with a dead socket.
	ghostSock := filepath.Join(filepath.Dir(ss.Path), "0badc0de.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: ghostSock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	ghostKey := filepath.Join(d.sessions, "0badc0de.0000.key")
	ghostReg := filepath.Join(d.sessions, "0badc0de.json")
	gk, _ := json.Marshal(map[string]any{"token": "00112233445566778899aabbccddeeff", "session_id": "ses_0badc0de00000000", "socket_path": ghostSock})
	gr, _ := json.Marshal(map[string]any{"session_id": "ses_0badc0de00000000", "socket_path": ghostSock})
	if err := os.WriteFile(ghostKey, gk, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ghostReg, gr, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-d.done
	<-sc.Done()
	if _, err := os.Lstat(ss.Path); err != nil {
		t.Fatalf("socket file after kill -9: %v", err)
	}
	keys, _ := filepath.Glob(filepath.Join(d.sessions, "*.key"))
	for _, k := range keys {
		if fi, err := os.Stat(k); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("key file %s: %v %v", k, fi, err)
		}
	}

	newPID := d.start()
	sc2, st2 := onSession(t, ss, sid, cursor)
	runTurn(t, sc2, st2, sid, "after the crash", cursor)
	if again := attachSock(t, d.control(t), sid, "controller"); again != ss {
		t.Fatalf("session.attach after the crash: %+v, want %+v", again, ss)
	}
	waitRegistryPID(t, d, ss, newPID)
	for _, p := range []string{ghostSock, ghostKey, ghostReg} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s of a session that does not exist was not reaped: %v", p, err)
		}
	}
}
