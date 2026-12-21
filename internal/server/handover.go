package server

// Socket handover at a planned daemon restart (runtime.restart, SIGHUP,
// `sxh daemon restart`), in the manner of tableflip: the running daemon
// starts its successor with every listening Unix socket (the control
// socket and each session socket) as an inherited descriptor, and a
// manifest naming what each descriptor is. The socket files are never
// unlinked and the listening sockets never close, so no connection
// attempt is refused while the daemons change: attempts made meanwhile
// wait in the socket's queue until the successor accepts them.
//
// Sequence (cmd/sxh-daemon):
//
//  1. the old daemon waits (bounded) for running turns to finish, then
//     freezes its session sockets and starts the successor
//     (StartSuccessor): fd 3 carries the manifest, fd 4 the status pipe,
//     fd 5.. the listening sockets; SXH_HANDOVER_FD=3 marks the start;
//  2. the successor reads the manifest (InheritFromEnv), loads its
//     configuration and reports "armed"; a successor that exits or
//     stays silent instead aborts the restart and the old daemon keeps
//     serving;
//  3. the old daemon stops accepting, closes every connection gracefully
//     (answers being written are flushed), closes its services and exits,
//     which releases the database lock;
//  4. the successor takes the lock, opens the services and serves the
//     inherited sockets (same paths, same session tokens), then reports
//     "ready".
//
// Clients see their connection end at step 3 and reconnect to the same
// path; they resume their event streams from the last sequence they saw.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// HandoverEnv names the descriptor of the handover manifest in a
// successor daemon's environment.
const HandoverEnv = "SXH_HANDOVER_FD"

// FeatureDaemonRestart is advertised in runtime.capabilities when the
// daemon restarts in place on runtime.restart (and SIGHUP), keeping its
// sockets.
const FeatureDaemonRestart = "daemon_restart"

// FeatureDaemonAutoRestart is advertised when sxh-daemon restarts itself
// (the hand-over of runtime.restart) once no turn runs, after a
// daemon-level setting changed or its binary was replaced, and sends
// runtime.restarting to the live sessions first (OWN-101,
// docs/protocol/transport.md "Automatic restarts").
const FeatureDaemonAutoRestart = "daemon_auto_restart"

// Handover socket kinds.
const (
	handoverControl = "control"
	handoverSession = "session"
)

// handoverManifest is what a successor daemon receives on fd 3.
type handoverManifest struct {
	V        int              `json:"v"`
	FromPID  int              `json:"from_pid"`
	StatusFD int              `json:"status_fd"`
	Sockets  []handoverSocket `json:"sockets"`
	// CarriedEnv names the credential variables restarts set from their
	// callers' environments (never the values, which are in the
	// successor's environment).
	CarriedEnv []string `json:"carried_env,omitempty"`
	// SessionKeys is the sessions' launching-shell keys
	// (application.Services.ExportSessionKeys, OWN-100). It holds
	// secrets: the manifest travels through a pipe only.
	SessionKeys []byte `json:"session_keys,omitempty"`
}

type handoverSocket struct {
	FD        int    `json:"fd"`
	Kind      string `json:"kind"`
	Path      string `json:"path"`
	SessionID string `json:"session_id,omitempty"`
	Token     string `json:"token,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"`
}

// SuccessorSpec describes the daemon process StartSuccessor starts.
type SuccessorSpec struct {
	// Binary and Args (without argv[0]) start the successor; Env is its
	// environment (HandoverEnv is set on top).
	Binary string
	Args   []string
	Env    []string
	// Stdout and Stderr are given to the successor (the daemon's log).
	Stdout, Stderr *os.File
	// Control is the listening control socket (ControlPath).
	Control     *os.File
	ControlPath string
	// Sessions are the session sockets (SessionSockets.Freeze).
	Sessions []HandoverSocket
	// CarriedEnv names the variables of Env that restarts carried from
	// their callers (runtime.keys reports them as "restart").
	CarriedEnv []string
	// SessionKeys is application.Services.ExportSessionKeys: the
	// sessions' launching-shell keys, handed to the successor in the
	// manifest (a pipe), never in Env, Args or a file.
	SessionKeys []byte
}

// Successor is a daemon process started by StartSuccessor.
type Successor struct {
	cmd    *exec.Cmd
	exited chan struct{}
	status chan string
}

// StartSuccessor starts the next daemon with the listening sockets of
// spec as inherited descriptors. The caller keeps (and later closes) its
// own copies of the files.
func StartSuccessor(spec SuccessorSpec) (*Successor, error) {
	manR, manW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stR, stW, err := os.Pipe()
	if err != nil {
		_ = manR.Close()
		_ = manW.Close()
		return nil, err
	}
	// fd 3: manifest, fd 4: status, fd 5..: sockets.
	extra := []*os.File{manR, stW}
	m := handoverManifest{V: 1, FromPID: os.Getpid(), StatusFD: 4, CarriedEnv: spec.CarriedEnv, SessionKeys: spec.SessionKeys}
	if spec.Control != nil {
		m.Sockets = append(m.Sockets, handoverSocket{FD: 3 + len(extra), Kind: handoverControl, Path: spec.ControlPath})
		extra = append(extra, spec.Control)
	}
	for _, h := range spec.Sessions {
		m.Sockets = append(m.Sockets, handoverSocket{FD: 3 + len(extra), Kind: handoverSession, Path: h.Path,
			SessionID: h.SessionID, Token: h.Token, StartedAt: h.StartedAt.UnixMilli()})
		extra = append(extra, h.File)
	}
	cmd := exec.Command(spec.Binary, spec.Args...)
	env := make([]string, 0, len(spec.Env)+1)
	for _, kv := range spec.Env {
		if !strings.HasPrefix(kv, HandoverEnv+"=") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, HandoverEnv+"=3")
	cmd.Stdout, cmd.Stderr = spec.Stdout, spec.Stderr
	cmd.ExtraFiles = extra
	// The successor outlives this process: its own session, as an
	// autostarted daemon.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = manR.Close()
	_ = stW.Close()
	if err != nil {
		_ = manW.Close()
		_ = stR.Close()
		return nil, err
	}
	s := &Successor{cmd: cmd, exited: make(chan struct{}), status: make(chan string, 4)}
	go func() {
		raw, _ := json.Marshal(m)
		_, _ = manW.Write(raw)
		_ = manW.Close()
	}()
	go func() { _ = cmd.Wait(); close(s.exited) }()
	go func() {
		defer stR.Close()
		sc := bufio.NewScanner(stR)
		for sc.Scan() {
			select {
			case s.status <- sc.Text():
			default:
			}
		}
		close(s.status)
	}()
	return s, nil
}

// PID is the successor's process id.
func (s *Successor) PID() int { return s.cmd.Process.Pid }

// WaitArmed waits until the successor reports that it has read its
// configuration and is ready to take over. On failure (it exited, went
// silent, or the wait ended) it is killed and the error says why: the
// caller keeps serving.
func (s *Successor) WaitArmed(ctx context.Context, timeout time.Duration) error {
	t := time.NewTimer(timeout)
	defer t.Stop()
	fail := func(err error) error {
		_ = s.cmd.Process.Kill()
		return err
	}
	for {
		select {
		case line, ok := <-s.status:
			if !ok {
				<-s.exited
				return fail(fmt.Errorf("the new daemon exited during start-up (%v)", s.cmd.ProcessState))
			}
			if line == "armed" {
				return nil
			}
			if msg, failed := strings.CutPrefix(line, "failed: "); failed {
				return fail(errors.New(msg))
			}
		case <-t.C:
			return fail(fmt.Errorf("the new daemon did not report within %s", timeout))
		case <-ctx.Done():
			return fail(ctx.Err())
		}
	}
}

// Inheritance is what a successor daemon received from its predecessor.
type Inheritance struct {
	FromPID int
	// CarriedEnv names the variables restarts carried from their
	// callers' environments.
	CarriedEnv []string
	// SessionKeys is the predecessor's ExportSessionKeys, for
	// application.Services.ImportSessionKeys (then dropped: TakeSessionKeys).
	SessionKeys []byte
	status      *os.File
	control     net.Listener
	ctlPath     string
	sessions    []InheritedSocket
}

// InheritFromEnv reads the handover manifest when this process was
// started by StartSuccessor (nil, nil otherwise). It removes HandoverEnv
// from the environment, and no inherited descriptor reaches the
// daemon's own child processes.
func InheritFromEnv() (*Inheritance, error) {
	v, ok := os.LookupEnv(HandoverEnv)
	if !ok {
		return nil, nil
	}
	_ = os.Unsetenv(HandoverEnv)
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil, fmt.Errorf("handover: bad %s=%q", HandoverEnv, v)
	}
	mf := os.NewFile(uintptr(fd), "handover-manifest")
	raw, err := io.ReadAll(io.LimitReader(mf, 16<<20))
	_ = mf.Close()
	if err != nil {
		return nil, fmt.Errorf("handover: read manifest: %w", err)
	}
	var m handoverManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("handover: manifest: %w", err)
	}
	in := &Inheritance{FromPID: m.FromPID, CarriedEnv: m.CarriedEnv, SessionKeys: m.SessionKeys}
	m.SessionKeys = nil
	if m.StatusFD >= 3 {
		syscall.CloseOnExec(m.StatusFD)
		in.status = os.NewFile(uintptr(m.StatusFD), "handover-status")
	}
	for _, s := range m.Sockets {
		f := os.NewFile(uintptr(s.FD), s.Path)
		if f == nil {
			continue
		}
		// FileListener duplicates the descriptor close-on-exec; the
		// inherited one is closed.
		ln, err := net.FileListener(f)
		_ = f.Close()
		if err != nil {
			in.Report("failed: handover: socket " + s.Path + ": " + err.Error())
			in.Close()
			return nil, fmt.Errorf("handover: socket %s: %w", s.Path, err)
		}
		switch s.Kind {
		case handoverControl:
			in.control, in.ctlPath = ln, s.Path
		case handoverSession:
			in.sessions = append(in.sessions, InheritedSocket{SessionID: s.SessionID, Path: s.Path, Token: s.Token,
				StartedAt: time.UnixMilli(s.StartedAt), Listener: ln})
		default:
			closeInherited(ln, s.Path)
		}
	}
	return in, nil
}

// TakeSessionKeys hands out the predecessor's session keys once, and
// forgets them.
func (in *Inheritance) TakeSessionKeys() []byte {
	if in == nil {
		return nil
	}
	k := in.SessionKeys
	in.SessionKeys = nil
	return k
}

// Control returns the inherited control socket when it is bound at path
// (nil otherwise: the configuration moved the socket, and the inherited
// one is closed by Close).
func (in *Inheritance) Control(path string) net.Listener {
	if in == nil || in.control == nil || in.ctlPath != path {
		return nil
	}
	ln := in.control
	in.control = nil
	return ln
}

// Sessions hands out the inherited session sockets (once).
func (in *Inheritance) Sessions() []InheritedSocket {
	if in == nil {
		return nil
	}
	out := in.sessions
	in.sessions = nil
	return out
}

// Report tells the predecessor how the start-up goes: "armed" (it may
// stop now), "ready", or "failed: <why>".
func (in *Inheritance) Report(state string) {
	if in == nil || in.status == nil {
		return
	}
	_, _ = in.status.WriteString(state + "\n")
}

// Close ends the handover: the status pipe closes and inherited sockets
// nobody claimed are closed (their files removed).
func (in *Inheritance) Close() {
	if in == nil {
		return
	}
	if in.status != nil {
		_ = in.status.Close()
		in.status = nil
	}
	if in.control != nil {
		closeInherited(in.control, in.ctlPath)
		in.control = nil
	}
	CloseInherited(in.sessions)
	in.sessions = nil
}

// CloseInherited closes inherited session sockets nobody serves.
func CloseInherited(list []InheritedSocket) {
	for _, s := range list {
		if s.Listener != nil {
			closeInherited(s.Listener, s.Path)
		}
	}
}

// SetRestartHandler installs what runtime.restart calls (the daemon's
// handover); without one runtime.restart is refused. drain bounds the
// wait for running turns; env holds the credential variables the caller
// sent for the new daemon (already filtered: KeyEnvNames).
func (s *Server) SetRestartHandler(fn func(drain time.Duration, env map[string]string) error) {
	s.restart = fn
}

// MergeEnv returns base (KEY=VALUE entries) with the variables of set
// replacing or added to it: the environment of a successor daemon.
func MergeEnv(base []string, set map[string]string) []string {
	out := make([]string, 0, len(base)+len(set))
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if _, ok := set[name]; ok {
			continue
		}
		out = append(out, kv)
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, n+"="+set[n])
	}
	return out
}
