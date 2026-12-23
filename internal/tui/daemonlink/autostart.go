package daemonlink

import (
	"context"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/procwrap"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/version"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// AutostartOptions configure EnsureDaemon.
type AutostartOptions struct {
	Socket     string
	DataDir    string // daemon.log goes here
	ConfigPath string // the daemon's flag settings (a file or a JSON object), forwarded as sxh-daemon -settings
	ClientID   string
	// ExtraArgs are appended to the daemon's arguments (`sxh daemon start`).
	ExtraArgs []string
	// Disabled turns autostart off (--no-autostart): only dial.
	Disabled bool
	// Binary overrides the sxh-daemon lookup (tests).
	Binary string
	// Wait is how long the health poll after spawning waits before it
	// says the daemon is slow (default 5s); a daemon whose process is
	// still alive is waited for up to startCap (2 minutes) in all.
	Wait time.Duration
	// Progress is called once when autostart begins ("Starting sxh-daemon…").
	Progress func(msg string)
	// Upgrade restarts a running daemon in place when its binary was
	// replaced since it started (runtime.restart: it re-executes its
	// binary and keeps its sockets, so attached clients carry on): the
	// file at the path it runs from is another build (runtime.health
	// build_id), not of an older version. A daemon that reports no
	// build is restarted when older than Version (staleDaemon).
	Upgrade bool
	Version string
	// ProcessWrapper is the processWrapper setting (config.
	// ProcessWrapperSetting): the corporate launcher sxh-daemon is
	// started under when CLAUDE_CODE_PROCESS_WRAPPER is not set.
	ProcessWrapper string
}

// StartError explains why sxh-daemon could not be reached or started; Hint is a
// one-line actionable next step.
type StartError struct {
	Err  error
	Hint string
	Log  string
}

func (e *StartError) Error() string {
	msg := e.Err.Error()
	if e.Hint != "" {
		msg += "\n" + e.Hint
	}
	return msg
}

func (e *StartError) Unwrap() error { return e.Err }

// IsNotRunning reports whether a dial error means no daemon is listening
// (socket missing or connection refused).
func IsNotRunning(err error) bool {
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist)
}

// FindDaemon locates sxh-daemon: next to the running executable first, then PATH.
func FindDaemon() (string, error) {
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "sxh-daemon")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return cand, nil
		}
	}
	return exec.LookPath("sxh-daemon")
}

// EnsureDaemon makes sure sxh-daemon answers on the socket, spawning it
// detached (setsid, output to <data_dir>/daemon.log) when the socket is
// missing or refuses connections, then polling runtime.health.
func EnsureDaemon(ctx context.Context, o AutostartOptions) error {
	// The processWrapper setting counts when the environment names no
	// launcher (the variable takes precedence). It is set for this
	// process too: a teammate's pane starts under it.
	procwrap.Materialize(o.ProcessWrapper)
	h, err := pingHealth(ctx, o.Socket, o.ClientID)
	if err == nil {
		if o.Upgrade {
			if to, ok := staleDaemon(ctx, h, o.Version); ok {
				upgrade(ctx, o, h, to)
			}
		}
		return nil
	}
	if errors.Is(err, ErrDaemonBusy) {
		hint := "The machine may be overloaded; try again."
		if o.DataDir != "" {
			hint += " Daemon log: " + filepath.Join(o.DataDir, sxhhome.DaemonLogFile)
		}
		return &StartError{Err: fmt.Errorf("sxh-daemon at %s is not answering: %w", o.Socket, err), Hint: hint}
	}
	if !IsNotRunning(err) {
		return &StartError{Err: fmt.Errorf("cannot reach sxh-daemon at %s: %w", o.Socket, err), Hint: "Check the socket path (--socket, SXH_SOCKET_PATH) and its permissions."}
	}
	if o.Disabled {
		return &StartError{Err: fmt.Errorf("sxh-daemon is not running (%s)", o.Socket), Hint: "Start it with `sxh daemon start`, or drop --no-autostart."}
	}
	bin := o.Binary
	if bin == "" {
		if bin, err = FindDaemon(); err != nil {
			return &StartError{Err: errors.New("sxh-daemon is not running and the sxh-daemon binary was not found"), Hint: "Install sxh-daemon next to sxh or on PATH (re-run install.sh), or start it yourself."}
		}
	}
	if o.Progress != nil {
		o.Progress("Starting sxh-daemon…")
		if err := ctx.Err(); err != nil {
			return err // the caller gave up (sxh's version policy refused)
		}
	}
	logPath := ""
	if o.DataDir != "" {
		_ = os.MkdirAll(o.DataDir, 0o700)
		logPath = filepath.Join(o.DataDir, sxhhome.DaemonLogFile)
	}
	exited, ready, err := spawn(bin, o, logPath)
	if err != nil {
		return &StartError{Err: fmt.Errorf("start sxh-daemon: %w", err), Log: logPath}
	}
	wait := o.Wait
	if wait <= 0 {
		wait = 5 * time.Second
	}
	started := time.Now()
	deadline := started.Add(wait)
	// Past wait, a daemon whose process is still alive is still starting
	// (a loaded machine opens its database and binds its sockets
	// slowly): the wait goes on, up to startCap, with one more progress
	// line. Only a daemon that exited, or one that is still silent at
	// the cap, fails the start.
	limit := max(startCap, wait)
	gone, slow := false, false
	for {
		// A daemon that starts in two phases (PERF-BOOT-11) answers
		// once its sockets are bound and says on the readiness pipe when
		// its recovery is done: the start succeeds then, and a failure
		// during the recovery is reported as any failed start.
		if err = ping(ctx, o.Socket, o.ClientID); err == nil && !ready.recovering() {
			return nil
		}
		hint := "See " + logPath
		if logPath == "" {
			hint = ""
		}
		if !gone {
			select {
			case <-exited:
				// The daemon gave up (bad configuration, port in use): do
				// not wait out the deadline. It also exits when another
				// daemon holds the database, so give that one a moment to
				// answer before reporting a failure.
				gone = true
				if soon := time.Now().Add(1500 * time.Millisecond); soon.Before(deadline) {
					deadline = soon
				}
			default:
			}
		}
		if now := time.Now(); now.After(deadline) && !gone && ctx.Err() == nil && now.Before(started.Add(limit)) {
			deadline = started.Add(limit)
			if !slow && o.Progress != nil {
				o.Progress("sxh-daemon is still starting (the machine may be busy)…")
			}
			slow = true
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			if gone {
				return &StartError{Err: errors.New("sxh-daemon exited during start-up"), Hint: hint, Log: logPath}
			}
			waited := wait
			if slow {
				waited = limit
				hint = strings.TrimSpace("It is still running and may answer later; try again, or stop it with `sxh daemon stop`. " + hint)
			}
			return &StartError{Err: fmt.Errorf("sxh-daemon did not become healthy within %s: %w", waited, err), Hint: hint, Log: logPath}
		}
		// The daemon says when it listens (the readiness pipe,
		// PERF-BOOT-04): no polling. The slow poll stays as a safety net;
		// a daemon that cannot signal (an older one, a launcher that
		// closes the pipe) is polled as before.
		interval := 100 * time.Millisecond
		var signalled, closed, bound <-chan struct{} // nil: not waited on
		if ready.waiting() {
			interval, signalled, closed = readyPollFallback, ready.signalled, ready.closed
			if !ready.recovering() {
				bound = ready.bound // a two-phase daemon's sockets answer
			}
		}
		select {
		case <-ctx.Done():
		case <-signalled:
		case <-closed:
		case <-bound:
		case <-time.After(interval):
		}
	}
}

// readyPollFallback is the health poll's interval while the readiness
// pipe is open (it should not be needed).
var readyPollFallback = 500 * time.Millisecond

// readyEnv names the readiness pipe's descriptor in the daemon
// (cmd/sxh-daemon/ready.go).
const readyEnv = "SXH_DAEMON_READY_FD"

// readiness is the client end of the readiness pipe: signalled is
// closed when the daemon wrote its byte, closed when the pipe closed
// without it (the daemon exited, or a launcher did not pass it on).
// bound is closed when a daemon that starts in two phases
// (PERF-BOOT-11) wrote boundByte: its sockets answer, its recovery
// runs; signalled follows when it is done.
type readiness struct {
	signalled, closed, bound chan struct{}
}

// boundByte is the first byte of a two-phase start
// (cmd/sxh-daemon/main.go, readyBound).
const boundByte = 'b'

// recovering reports a daemon whose sockets answered while its start
// is not done: bound, and not signalled (still recovering, or the pipe
// closed unwritten: the start failed and the process exits).
func (r readiness) recovering() bool {
	if r.bound == nil {
		return false
	}
	select {
	case <-r.bound:
	default:
		return false
	}
	select {
	case <-r.signalled:
		return false
	default:
		return true
	}
}

// waiting reports a pipe still open and not yet signalled.
func (r readiness) waiting() bool {
	if r.signalled == nil {
		return false
	}
	select {
	case <-r.signalled:
		return false
	case <-r.closed:
		return false
	default:
		return true
	}
}

// readyPipe makes the readiness pipe for cmd: the write end goes to the
// daemon as descriptor 3. The returned function is called once the
// daemon started (it closes this process's write end and watches the
// read end) or failed to (it closes both).
func readyPipe(cmd *exec.Cmd) (readiness, func(started bool)) {
	r, w, err := os.Pipe()
	if err != nil {
		return readiness{}, func(bool) {}
	}
	cmd.ExtraFiles = append(cmd.ExtraFiles, w)
	cmd.Env = append(cmd.Env, readyEnv+"="+strconv.Itoa(2+len(cmd.ExtraFiles)))
	rd := readiness{signalled: make(chan struct{}), closed: make(chan struct{}), bound: make(chan struct{})}
	return rd, func(started bool) {
		_ = w.Close()
		if !started {
			_ = r.Close()
			close(rd.closed)
			return
		}
		go func() {
			defer r.Close()
			var b [1]byte
			n, _ := r.Read(b[:])
			if n == 1 && b[0] == boundByte {
				close(rd.bound)
				n, _ = r.Read(b[:])
			}
			if n == 1 {
				close(rd.signalled)
				return
			}
			close(rd.closed)
		}()
	}
}

// startCap bounds the wait for a spawned daemon whose process is still
// alive (AutostartOptions.Wait is the wait before it is reported as
// slow).
var startCap = 2 * time.Minute

// spawn starts the daemon detached; the returned channel is closed when
// the process exits, and the readiness pipe says when it listens.
func spawn(bin string, o AutostartOptions, logPath string) (<-chan struct{}, readiness, error) {
	args := []string{"-socket", o.Socket}
	if o.ConfigPath != "" {
		args = append(args, "-settings", o.ConfigPath)
	}
	args = append(args, o.ExtraArgs...)
	// Under the corporate launcher when one is configured
	// (CLAUDE_CODE_PROCESS_WRAPPER); a launcher that cannot be used
	// refuses the start instead of running sxh-daemon unwrapped.
	argv, err := procwrap.Wrap(append([]string{bin}, args...), procwrap.ForBackground)
	if err != nil {
		return nil, readiness{}, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = os.Environ()
	if logPath != "" {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, readiness{}, err
		}
		defer f.Close()
		cmd.Stdout, cmd.Stderr = f, f
	}
	ready, started := readyPipe(cmd)
	if err := cmd.Start(); err != nil {
		started(false)
		return nil, readiness{}, err
	}
	started(true)
	// Detach: the daemon outlives us; reap it if it exits early.
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	return exited, ready, nil
}

// pingDial bounds connecting to the socket; pingAnswer bounds the health
// answer once connected. A loaded machine (seen at load 90) can take
// seconds to answer, and that is a busy daemon, not an unreachable one.
var (
	pingDial   = 2 * time.Second
	pingAnswer = 15 * time.Second
)

// ErrDaemonBusy reports a daemon that accepted the connection but did not
// answer runtime.health in time.
var ErrDaemonBusy = errors.New("sxh-daemon accepted the connection but did not answer in time")

func ping(ctx context.Context, socket, clientID string) error {
	_, err := pingHealth(ctx, socket, clientID)
	return err
}

func pingHealth(ctx context.Context, socket, clientID string) (Health, error) {
	dctx, cancel := context.WithTimeout(ctx, pingDial)
	c, err := client.DialUnix(dctx, socket, client.Options{ClientID: clientID})
	cancel()
	if err != nil {
		return Health{}, err
	}
	defer c.Close()
	hctx, cancel := context.WithTimeout(ctx, pingAnswer)
	defer cancel()
	var h Health
	if err := c.Do(hctx, "runtime.health", map[string]any{}, &h); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return h, fmt.Errorf("%w (%s): %v", ErrDaemonBusy, pingAnswer, err)
		}
		return h, err
	}
	return h, nil
}

// Seams of staleDaemon (tests replace them: no binary is run or
// replaced).
var (
	fileIDOf     = version.FileID
	probeVersion = version.ProbeVersion
)

// staleDaemon reports whether a running daemon should restart onto the
// binary installed at its path, and the version it will then run.
//
// A daemon that reports its build (build_id, executable): when the file
// at its executable's path is another build than the one it started
// from (an install, `sxh update`, a rebuild with the same version), and
// that file's version is not older than the daemon's: a client never
// downgrades a daemon, whatever its own version. A restart onto the
// same file would change nothing, so none is asked for.
//
// An older daemon without build_id: when its version is older than
// this client's (the rule before OWN-101).
func staleDaemon(ctx context.Context, h Health, clientVersion string) (string, bool) {
	if h.BuildID == "" || h.Executable == "" {
		return clientVersion, versionLess(h.Version, clientVersion)
	}
	_, running := version.SplitBuildID(h.BuildID)
	installed, err := fileIDOf(h.Executable)
	if err != nil || running == "" || installed == running {
		return "", false
	}
	v, err := probeVersion(ctx, h.Executable)
	if err != nil || version.Less(v, h.Version) {
		return "", false
	}
	return v, true
}

// upgrade asks a stale daemon to restart in place and waits (bounded)
// for the new process to answer. Failures are not fatal: the running
// daemon keeps serving (an older one without runtime.restart, or one
// whose binary was not replaced).
func upgrade(ctx context.Context, o AutostartOptions, old Health, to string) {
	dctx, cancel := context.WithTimeout(ctx, pingDial)
	c, err := client.DialUnix(dctx, o.Socket, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN"), ClientID: o.ClientID})
	cancel()
	if err != nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, pingAnswer)
	err = c.Do(rctx, "runtime.restart", map[string]any{}, nil)
	cancel()
	_ = c.Close()
	if err != nil {
		return
	}
	if o.Progress != nil {
		o.Progress(fmt.Sprintf("Upgrading sxh-daemon %s to %s…", old.Version, to))
	}
	// The daemon lets running turns finish first (up to 30 s).
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if h, err := pingHealth(ctx, o.Socket, o.ClientID); err == nil && (h.Version != old.Version || h.UptimeMs < old.UptimeMs) {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// versionLess compares "major.minor.patch" versions (a leading v and a
// pre-release or build suffix are ignored); anything else is not less.
func versionLess(a, b string) bool {
	pa, oka := parseVersion(a)
	pb, okb := parseVersion(b)
	if !oka || !okb {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
