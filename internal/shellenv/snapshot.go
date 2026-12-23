package shellenv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
)

// Snapshot states.
const (
	StateDisabled    = "disabled"    // switched off by configuration
	StateUnsupported = "unsupported" // the shell is neither bash nor zsh
	StatePending     = "pending"     // not captured yet
	StateCapturing   = "capturing"   // the first capture is running
	StateReady       = "ready"       // commands source the snapshot
	StateFailed      = "failed"      // capture failed: commands run without one
)

// Capture modes: how the user's shell was started for the snapshot.
const (
	ModeInteractive = "interactive" // login + interactive: profile and rc files
	ModeLogin       = "login"       // login only: the fallback when the interactive shell fails
	// ModeRc is interactive and not a login shell: the rc files only.
	// It is the last fallback, for a login file that replaces the shell
	// (`exec bash`, `exec zsh` in ~/.bash_profile): the capture script
	// of a login shell never runs then, and the functions of the rc
	// files (module, spack) were "command not found" (Claude Code
	// 2.1.353, D353-55).
	ModeRc = "rc"
)

// snapshotFormat is raised when what a capture holds changes, so that a
// file left by an older sxh is captured again.
const snapshotFormat = 2

// SnapshotOptions configures a [Snapshotter].
type SnapshotOptions struct {
	Shell Shell
	// Dir holds the snapshot file (created 0700).
	Dir string
	// Timeout bounds one start of the user's shell (default 10s). A
	// capture tries the interactive mode, then the login mode, then
	// the rc mode, so it takes at most three times this.
	Timeout time.Duration
	// TTL is the age after which the snapshot is captured again
	// (default 24h). It is also refreshed when an rc file is newer.
	TTL time.Duration
	// Disabled switches snapshots off.
	Disabled bool
	// Env is the environment the user's shell starts with (default
	// os.Environ()); Home locates the rc files (default $HOME).
	Env  []string
	Home string
	// Logf receives one line per capture outcome (optional).
	Logf func(format string, args ...any)
}

// SnapshotStatus describes the snapshot for shell.status.
type SnapshotStatus struct {
	State      string     `json:"state"`
	Path       string     `json:"path,omitempty"`
	Mode       string     `json:"mode,omitempty"`
	CapturedAt *time.Time `json:"captured_at,omitempty"`
	DurationMS int64      `json:"duration_ms,omitempty"`
	// Error explains a failed capture (also set, next to a ready
	// snapshot, when the latest refresh failed and the older file is
	// still in use).
	Error string `json:"error,omitempty"`
	// Functions, Aliases and Exports count what the snapshot holds.
	Functions int `json:"functions"`
	Aliases   int `json:"aliases"`
	Exports   int `json:"exports"`
	// Refreshing is set while a newer capture runs.
	Refreshing bool `json:"refreshing,omitempty"`
}

// Snapshotter owns the shell snapshot of one daemon user. It is safe for
// concurrent use.
type Snapshotter struct {
	opts SnapshotOptions
	file string

	mu        sync.Mutex
	st        SnapshotStatus
	running   chan struct{} // non-nil while a capture runs
	lastCheck time.Time
	outdated  bool // the adopted file was made by an older sxh
	// stop is closed by Close: a running capture is killed and no new
	// one starts.
	stop     chan struct{}
	stopOnce sync.Once
}

// NewSnapshotter builds a snapshotter. Nothing runs until [Snapshotter.Start],
// [Snapshotter.Path] or [Snapshotter.Refresh].
func NewSnapshotter(o SnapshotOptions) *Snapshotter {
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	if o.TTL <= 0 {
		o.TTL = 24 * time.Hour
	}
	if o.Env == nil {
		o.Env = os.Environ()
	}
	if o.Home == "" {
		o.Home = lookupEnv(o.Env, "HOME")
	}
	s := &Snapshotter{opts: o, stop: make(chan struct{})}
	switch {
	case o.Disabled:
		s.st.State = StateDisabled
	case o.Shell.Kind == Posix || o.Dir == "":
		s.st.State = StateUnsupported
	default:
		s.file = filepath.Join(o.Dir, fmt.Sprintf("snapshot-%s-%d.sh", o.Shell.Kind, os.Getuid()))
		s.st.State = StatePending
		s.adopt()
		// Capture directories of a daemon that was killed mid-capture.
		if old, _ := filepath.Glob(filepath.Join(o.Dir, "capture-*")); len(old) > 0 {
			for _, d := range old {
				_ = os.RemoveAll(d)
			}
		}
	}
	return s
}

// Close kills a running capture (its whole process group) and waits for
// it, at most for timeout; later calls of Start, Path and Refresh start
// nothing. Call it when the daemon stops, so that no shell started for
// the snapshot outlives it.
func (s *Snapshotter) Close(timeout time.Duration) {
	s.stopOnce.Do(func() { close(s.stop) })
	s.mu.Lock()
	done := s.running
	s.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func (s *Snapshotter) stopped() bool {
	select {
	case <-s.stop:
		return true
	default:
		return false
	}
}

func lookupEnv(env []string, key string) string {
	val := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			val = v
		}
	}
	return val
}

func (s *Snapshotter) enabled() bool { return s.file != "" }

// adopt reuses a snapshot file left by an earlier daemon run.
func (s *Snapshotter) adopt() {
	st, err := os.Stat(s.file)
	if err != nil || st.Size() == 0 {
		return
	}
	raw, err := os.ReadFile(s.file)
	if err != nil {
		return
	}
	mt := st.ModTime()
	format := 0
	s.st = SnapshotStatus{State: StateReady, Path: s.file, CapturedAt: &mt}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "# sxh-snapshot "); ok {
			for _, f := range strings.Fields(v) {
				k, val, _ := strings.Cut(f, "=")
				n, _ := strconv.Atoi(val)
				switch k {
				case "mode":
					s.st.Mode = val
				case "functions":
					s.st.Functions = n
				case "aliases":
					s.st.Aliases = n
				case "exports":
					s.st.Exports = n
				case "format":
					format = n
				}
			}
			break
		}
	}
	s.outdated = format != snapshotFormat
}

// Start captures the snapshot in the background when there is none or it
// is stale. Call it at daemon start.
func (s *Snapshotter) Start() {
	if !s.enabled() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.State != StateReady || s.staleLocked() {
		s.beginLocked()
	}
}

// Status reports the snapshot state.
func (s *Snapshotter) Status() SnapshotStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st
	st.Refreshing = s.running != nil && st.State == StateReady
	return st
}

// Path returns the snapshot file commands should source, or "" when
// there is none. It never starts the user's shell on the caller's
// goroutine: while the first capture runs it waits for it, at most for
// the capture timeout and no longer than ctx; a stale snapshot keeps
// being served while its replacement is captured in the background.
func (s *Snapshotter) Path(ctx context.Context) string {
	if !s.enabled() {
		return ""
	}
	s.mu.Lock()
	if s.st.State == StateReady {
		if time.Since(s.lastCheck) > 30*time.Second {
			s.lastCheck = time.Now()
			if s.staleLocked() {
				s.beginLocked()
			}
		}
		p := s.st.Path
		s.mu.Unlock()
		return p
	}
	if s.st.State == StatePending {
		s.beginLocked()
	}
	wait := s.running
	s.mu.Unlock()
	if wait == nil {
		return "" // failed: run without
	}
	t := time.NewTimer(s.opts.Timeout)
	defer t.Stop()
	select {
	case <-wait:
	case <-t.C:
	case <-ctx.Done():
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.State == StateReady {
		return s.st.Path
	}
	return ""
}

// Refresh captures the snapshot now and waits for the outcome (bounded
// by the capture timeouts and ctx).
func (s *Snapshotter) Refresh(ctx context.Context) SnapshotStatus {
	if !s.enabled() {
		return s.Status()
	}
	s.mu.Lock()
	if s.running != nil {
		// Let the running capture finish, then capture again so the
		// result reflects the rc files as they are now.
		wait := s.running
		s.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return s.Status()
		}
		s.mu.Lock()
	}
	if s.running == nil {
		s.beginLocked()
	}
	wait := s.running
	s.mu.Unlock()
	if wait == nil {
		return s.Status() // closed
	}
	select {
	case <-wait:
	case <-ctx.Done():
	}
	return s.Status()
}

// rcFiles lists the files whose change makes the snapshot stale.
func (s *Snapshotter) rcFiles() []string {
	if s.opts.Home == "" {
		return nil
	}
	names := []string{".profile"}
	switch s.opts.Shell.Kind {
	case Bash:
		names = append(names, ".bashrc", ".bash_profile", ".bash_login", ".bash_aliases")
	case Zsh:
		names = append(names, ".zshrc", ".zshenv", ".zprofile", ".zlogin")
	}
	// A package that adds a script to /etc/profile.d changes the folder.
	out := []string{"/etc/profile", "/etc/profile.d"}
	for _, n := range names {
		out = append(out, filepath.Join(s.opts.Home, n))
	}
	return out
}

func (s *Snapshotter) staleLocked() bool {
	if s.st.CapturedAt == nil {
		return true
	}
	at := *s.st.CapturedAt
	if s.outdated || time.Since(at) > s.opts.TTL {
		return true
	}
	for _, f := range s.rcFiles() {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(at) {
			return true
		}
	}
	return false
}

// beginLocked starts a capture goroutine unless one runs.
func (s *Snapshotter) beginLocked() {
	if s.running != nil || s.stopped() {
		return
	}
	done := make(chan struct{})
	s.running = done
	if s.st.State != StateReady {
		s.st.State = StateCapturing
	}
	go func() {
		st, err := s.capture()
		s.mu.Lock()
		switch {
		case err == nil:
			s.st = st
			s.outdated = false
		case s.st.State == StateReady:
			// Keep serving the older snapshot; do not retry before the
			// next staleness check finds a newer rc file.
			now := time.Now()
			_ = os.Chtimes(s.file, now, now)
			s.st.CapturedAt = &now
			s.outdated = false
			s.st.Error = err.Error()
		default:
			s.st = SnapshotStatus{State: StateFailed, Error: err.Error()}
		}
		s.running = nil
		s.lastCheck = time.Now()
		s.mu.Unlock()
		close(done)
		if s.opts.Logf != nil {
			if err != nil {
				s.opts.Logf("shell snapshot failed: %v", err)
			} else {
				s.opts.Logf("shell snapshot captured (%s, %d functions, %d aliases, %d exports, %dms)", st.Mode, st.Functions, st.Aliases, st.Exports, st.DurationMS)
			}
		}
	}()
}

// captureScripts print the functions, options and aliases of the running
// shell into $SXH_SNAPSHOT_OUT and its environment into
// $SXH_SNAPSHOT_ENV. Functions whose name starts with one underscore are
// completion helpers and are left out; names starting with two
// underscores stay (conda's helpers), and so do the helpers `module`,
// `spack` and `z` call, the names Claude Code 2.1.354 keeps. The hook
// for a missing command (command_not_found_handle, zsh's command_not_found_handler) is left
// out too: an interactive shell's rc file defines it (Ubuntu's
// /etc/bash.bashrc), and a missing command must read as the shell
// reports it, "/bin/bash: line 1: x: command not found", as in Claude
// Code.
var captureScripts = map[Kind]string{
	Bash: `{
echo '#@functions'
declare -F | while read -r _ _ f; do
  case "$f" in command_not_found_handle) ;; __*|_module_raw|_moduleraw|_spack_shell_wrapper|_spack_pathadd|_spack_fn_exists|_z) declare -f -- "$f" ;; _*|-*) ;; *) declare -f -- "$f" ;; esac
done
echo '#@options'
shopt -p
echo '#@aliases'
alias -p
} > "$SXH_SNAPSHOT_OUT" 2>/dev/null
env -0 > "$SXH_SNAPSHOT_ENV" 2>/dev/null
exit 0
`,
	Zsh: `{
echo '#@functions'
for f in ${(ok)functions}; do
  case $f in command_not_found_handler) ;; __*|_module_raw|_moduleraw|_spack_shell_wrapper|_spack_pathadd|_spack_fn_exists|_z) typeset -f -- $f ;; _*|-*) ;; *) typeset -f -- $f ;; esac
done
echo '#@options'
setopt | while read -r o; do
  case $o in interactive|login|monitor|zle|shinstdin|restricted|privileged|singlecommand) ;; *) echo "setopt $o" ;; esac
done
echo '#@aliases'
alias -L
} > "$SXH_SNAPSHOT_OUT" 2>/dev/null
env -0 > "$SXH_SNAPSHOT_ENV" 2>/dev/null
exit 0
`,
}

// envSkip lists variables the snapshot never exports: per-shell
// bookkeeping and everything that changes how a later shell starts.
var envSkip = map[string]bool{
	"PWD": true, "OLDPWD": true, "SHLVL": true, "_": true, "PS1": true, "PS2": true, "PS3": true, "PS4": true,
	"PROMPT_COMMAND": true, "BASH_ENV": true, "ENV": true, "SHELLOPTS": true, "BASHOPTS": true, "IFS": true,
	"TERM": true, "COLUMNS": true, "LINES": true, "HISTFILE": true, "HISTSIZE": true, "HISTFILESIZE": true,
	"HISTCONTROL": true, "SHELL": true, "HOME": true, "USER": true, "LOGNAME": true, "TMUX": true, "TMUX_PANE": true,
}

func (s *Snapshotter) capture() (SnapshotStatus, error) {
	if err := os.MkdirAll(s.opts.Dir, 0o700); err != nil {
		return SnapshotStatus{}, err
	}
	start := time.Now()
	var firstErr error
	modes := []string{ModeInteractive, ModeLogin, ModeRc}
	for _, mode := range modes {
		body, env, err := s.runShell(mode)
		if err == nil {
			var st SnapshotStatus
			st, err = s.install(mode, body, env)
			if err == nil {
				st.DurationMS = time.Since(start).Milliseconds()
				return st, nil
			}
		}
		if firstErr == nil {
			firstErr = fmt.Errorf("%s shell: %w", mode, err)
		} else {
			firstErr = fmt.Errorf("%v; %s shell: %w", firstErr, mode, err)
		}
		if s.stopped() {
			break
		}
	}
	return SnapshotStatus{}, firstErr
}

// runShell starts the user's shell once and returns what it captured.
// The shell runs in its own session without a terminal and with no
// stdin, and its whole process group is killed at the timeout: an rc
// file that waits for input or hangs cannot outlive it.
func (s *Snapshotter) runShell(mode string) (body string, env map[string]string, err error) {
	tmp, err := os.MkdirTemp(s.opts.Dir, "capture-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(tmp)
	outFile, envFile := filepath.Join(tmp, "out"), filepath.Join(tmp, "env")
	script := captureScripts[s.opts.Shell.Kind]
	args := []string{"-l", "-c", script}
	switch mode {
	case ModeInteractive:
		// A login shell also for an account without startup files of its
		// own: /etc/profile reads /etc/profile.d, where `module`, `ml`
		// and `spack` are defined (Claude Code 2.1.354, D354-83).
		if s.opts.Shell.Kind == Bash && !s.bashLoginReadsRc() {
			script = sourceBashrc + script
		}
		args = []string{"-i", "-l", "-c", script}
	case ModeRc:
		args = []string{"-i", "-c", script}
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	cmd := exec.Command(s.opts.Shell.Path, args...)
	cmd.Env = append(append([]string{}, s.opts.Env...), "SXH_SNAPSHOT_OUT="+outFile, "SXH_SNAPSHOT_ENV="+envFile)
	cmd.Dir = s.opts.Home
	if st, serr := os.Stat(cmd.Dir); serr != nil || !st.IsDir() {
		cmd.Dir = tmp
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return "", nil, err
	}
	grp := execution.GroupOf(cmd.Process.Pid)
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err = <-waited:
	case <-ctx.Done():
		_ = grp.Signal(syscall.SIGKILL)
		_ = cmd.Process.Kill()
		<-waited
		return "", nil, fmt.Errorf("timed out after %s (an rc file hangs or waits for input)", s.opts.Timeout)
	case <-s.stop:
		_ = grp.Signal(syscall.SIGKILL)
		_ = cmd.Process.Kill()
		<-waited
		return "", nil, errors.New("the daemon is stopping")
	}
	// Anything the rc files left running goes with the shell; the
	// group's id is checked, since the shell has been reaped
	// (execution.Group).
	_ = grp.Signal(syscall.SIGKILL)
	raw, rerr := os.ReadFile(outFile)
	if rerr != nil || !bytes.Contains(raw, []byte("#@aliases")) {
		if err != nil {
			return "", nil, fmt.Errorf("the shell failed before the capture: %w", err)
		}
		return "", nil, errors.New("the shell produced no capture (an rc file exits early)")
	}
	env = map[string]string{}
	if rawEnv, eerr := os.ReadFile(envFile); eerr == nil {
		for _, kv := range bytes.Split(rawEnv, []byte{0}) {
			if k, v, ok := strings.Cut(string(kv), "="); ok {
				env[k] = v
			}
		}
	}
	return string(raw), env, nil
}

// sourceBashrc reads ~/.bashrc in a login bash whose own files do not.
const sourceBashrc = "[ -r ~/.bashrc ] && . ~/.bashrc </dev/null\n"

// bashLoginReadsRc reports whether the login file bash reads (the first
// of the three that is readable) names ~/.bashrc outside a comment. When
// it does not, or there is none, the capture reads ~/.bashrc itself, as
// Claude Code does.
func (s *Snapshotter) bashLoginReadsRc() bool {
	for _, n := range []string{".bash_profile", ".bash_login", ".profile"} {
		raw, err := os.ReadFile(filepath.Join(s.opts.Home, n))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if line = strings.TrimSpace(line); !strings.HasPrefix(line, "#") && strings.Contains(line, "bashrc") {
				return true
			}
		}
		return false
	}
	return false
}

// install assembles the snapshot file, checks that the shell can source
// it and moves it into place.
func (s *Snapshotter) install(mode, body string, env map[string]string) (SnapshotStatus, error) {
	st := SnapshotStatus{State: StateReady, Path: s.file, Mode: mode}
	var fn, opt, al strings.Builder
	section := ""
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "#@") {
			section = line
			continue
		}
		switch section {
		case "#@functions":
			fn.WriteString(line + "\n")
			if s.opts.Shell.Kind == Bash && strings.HasSuffix(line, " () ") || s.opts.Shell.Kind == Zsh && strings.HasSuffix(line, " () {") {
				st.Functions++
			}
		case "#@options":
			if line == "" || strings.Contains(line, "login_shell") || strings.Contains(line, "restricted_shell") {
				continue
			}
			opt.WriteString(line + " 2>/dev/null\n")
		case "#@aliases":
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "alias ") {
				st.Aliases++
			}
			al.WriteString(line + "\n")
		}
	}
	base := map[string]string{}
	for _, kv := range s.opts.Env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			base[k] = v
		}
	}
	var exports []string
	for k, v := range env {
		if !ValidName(k) || envSkip[k] || strings.HasPrefix(k, "SXH_SNAPSHOT_") || strings.HasPrefix(k, "BASH_FUNC_") {
			continue
		}
		if old, ok := base[k]; ok && old == v {
			continue
		}
		exports = append(exports, "export "+k+"="+Quote(v))
	}
	sort.Strings(exports)
	st.Exports = len(exports)

	var b strings.Builder
	fmt.Fprintf(&b, "# sxh shell snapshot: sourced before every shell command. Regenerated automatically; do not edit.\n")
	fmt.Fprintf(&b, "# sxh-snapshot format=%d shell=%s mode=%s functions=%d aliases=%d exports=%d\n", snapshotFormat, s.opts.Shell.Kind, mode, st.Functions, st.Aliases, st.Exports)
	b.WriteString("unalias -a 2>/dev/null || true\n")
	b.WriteString("# functions\n" + fn.String())
	b.WriteString("# options\n" + opt.String())
	if s.opts.Shell.Kind == Bash {
		b.WriteString("shopt -s expand_aliases\n")
	}
	b.WriteString("# aliases\n" + al.String())
	b.WriteString(procShadows(selfExecutables()))
	b.WriteString(findShadow)
	b.WriteString("# environment set by the rc files\n" + strings.Join(exports, "\n") + "\n:\n")

	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return SnapshotStatus{}, err
	}
	if err := s.check(tmp); err != nil {
		_ = os.Remove(tmp)
		return SnapshotStatus{}, fmt.Errorf("the captured snapshot does not load: %w", err)
	}
	if err := os.Rename(tmp, s.file); err != nil {
		_ = os.Remove(tmp)
		return SnapshotStatus{}, err
	}
	now := time.Now()
	st.CapturedAt = &now
	return st, nil
}

// check sources the snapshot in a plain shell.
func (s *Snapshotter) check(file string) error {
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.opts.Shell.Path, "-c", ". "+Quote(file)+" >/dev/null 2>&1 && echo sxh-snapshot-ok")
	cmd.Env = s.opts.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return fmt.Errorf("timed out after %s", s.opts.Timeout)
	}
	if err != nil {
		return err
	}
	if !bytes.Contains(out, []byte("sxh-snapshot-ok")) {
		return errors.New("sourcing it fails")
	}
	return nil
}
