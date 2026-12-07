package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// tmuxPoll is the screen polling interval of the tmux backend (every
	// look is a tmux client round trip).
	tmuxPoll = 25 * time.Millisecond
	// tmuxCmdTimeout bounds one tmux client command, so a wedged server
	// fails the test instead of hanging it.
	tmuxCmdTimeout = 15 * time.Second
	tmuxSession    = "e2e"
)

// tmuxWrapper keeps the pane alive after the program exits: tmux clears
// the pane's cursor flag and closes its tty when the pane dies, so the
// restored terminal state could not be inspected otherwise. It also
// holds the program back until output capture (pipe-pane) is attached,
// and ignores keyboard signals once the program has gone, so a Ctrl+C
// sent after the exit cannot take the pane down.
const tmuxWrapper = `#!/bin/sh
d=$1
shift
while [ ! -e "$d/go" ]; do sleep 0.01; done
"$@"
code=$?
printf '%s\n' "$code" >"$d/exit.tmp" && mv "$d/exit.tmp" "$d/exit"
trap '' INT QUIT TSTP
exec sleep 2147483647
`

// TmuxTerminal runs a program in a pane of a private tmux server: one
// server per terminal, addressed with `tmux -S <short socket path>`
// (never -L: the default socket directory is not usable everywhere, and
// developer sessions must not be touched), no user configuration.
type TmuxTerminal struct {
	bin string
	dir string // private state directory: socket, config, wrapper, logs

	mu      sync.Mutex
	cols    int
	rows    int
	tracker *modeTracker
	logOff  int64

	started   bool
	closeOnce sync.Once
	exitCode  int
}

// NewTmux returns an unstarted tmux-backed terminal using the tmux
// binary at bin ("" looks it up in PATH at Start).
func NewTmux(bin string) *TmuxTerminal { return &TmuxTerminal{bin: bin, exitCode: -1} }

// Backend implements Terminal.
func (t *TmuxTerminal) Backend() string { return BackendTmux }

// SocketPath returns the private server socket (for `tmux -S <path>
// attach` while debugging).
func (t *TmuxTerminal) SocketPath() string { return filepath.Join(t.dir, "t.sock") }

func (t *TmuxTerminal) file(name string) string { return filepath.Join(t.dir, name) }

// tmux runs one tmux client command against the private server.
func (t *TmuxTerminal) tmux(args ...string) (string, error) {
	return t.tmuxEnv(nil, args...)
}

func (t *TmuxTerminal) tmuxEnv(env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tmuxCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.bin, append([]string{"-u", "-S", t.SocketPath(), "-f", t.file("tmux.conf")}, args...)...)
	if env != nil {
		cmd.Env = env
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("tmux %s: timed out after %v", args[0], tmuxCmdTimeout)
		}
		return "", fmt.Errorf("tmux %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func envValue(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, key+"=") {
			v = kv[len(key)+1:]
		}
	}
	return v
}

// Start implements Terminal.
func (t *TmuxTerminal) Start(c Command, cols, rows int) error {
	if t.started {
		return errors.New("harness: terminal already started")
	}
	if t.bin == "" {
		p, err := exec.LookPath("tmux")
		if err != nil {
			return fmt.Errorf("harness: %s", tmuxMissingMsg)
		}
		t.bin = p
	}
	dir, err := shortTempDir("sxh-tmux-")
	if err != nil {
		return err
	}
	t.dir, t.cols, t.rows, t.tracker = dir, cols, rows, newModeTracker()

	term := envValue(c.Env, "TERM")
	if term == "" {
		term = "xterm-256color"
	}
	// -q: options missing in older tmux (extended-keys before 3.2) are
	// skipped silently.
	conf := strings.Join([]string{
		"set -g status off",
		"set -sq escape-time 0", // or Esc and Alt+key are merged or delayed
		"set -gq history-limit 5000",
		"set -sq extended-keys on", // Shift+Enter etc. when the program asks
		"set -gq focus-events off",
		"set -gq remain-on-exit off",
		"set -gq set-titles off",
		"set -gq allow-rename on",
		fmt.Sprintf("set -gq default-terminal %q", term),
		"",
	}, "\n")
	if err := os.WriteFile(t.file("tmux.conf"), []byte(conf), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(t.file("run.sh"), []byte(tmuxWrapper), 0o700); err != nil {
		return err
	}
	// The server inherits this environment and hands it to the pane.
	env := c.Env
	if env == nil {
		env = []string{}
	}
	args := []string{"new-session", "-d", "-s", tmuxSession, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)}
	if c.Dir != "" {
		args = append(args, "-c", c.Dir)
	}
	args = append(args, "/bin/sh", t.file("run.sh"), t.dir, c.Path)
	args = append(args, c.Args...)
	if _, err := t.tmuxEnv(env, args...); err != nil {
		_ = os.RemoveAll(t.dir)
		return fmt.Errorf("harness: start tmux server: %w", err)
	}
	t.started = true
	// Capture everything the program writes, from its first byte.
	if _, err := t.tmux("pipe-pane", "-O", "-t", tmuxSession, "cat >"+shellQuote(t.file("out.log"))); err != nil {
		t.Close()
		return fmt.Errorf("harness: %w", err)
	}
	if err := os.WriteFile(t.file("go"), nil, 0o600); err != nil {
		t.Close()
		return err
	}
	return nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// tmuxArg protects an argument whose trailing semicolon tmux would take
// as a command separator.
func tmuxArg(s string) string {
	if strings.HasSuffix(s, ";") {
		return s[:len(s)-1] + `\;`
	}
	return s
}

// Send implements Terminal. Keys with a tmux name go through `send-keys
// <name>`, so tmux encodes them for the pane's keyboard mode; others are
// written as their bytes.
func (t *TmuxTerminal) Send(keys ...Key) error {
	for i := 0; i < len(keys); {
		if keys[i].tmux != "" {
			args := []string{"send-keys", "-t", tmuxSession}
			for ; i < len(keys) && keys[i].tmux != ""; i++ {
				args = append(args, tmuxArg(keys[i].tmux))
			}
			if _, err := t.tmux(args...); err != nil {
				return fmt.Errorf("harness: %w", err)
			}
			continue
		}
		if err := t.sendBytes(keys[i].legacy); err != nil {
			return fmt.Errorf("harness: send %s: %w", keys[i].Name, err)
		}
		i++
	}
	return nil
}

func (t *TmuxTerminal) sendBytes(s string) error {
	args := []string{"send-keys", "-t", tmuxSession, "-H"}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			_, err := t.tmux("send-keys", "-t", tmuxSession, "-l", "--", tmuxArg(s))
			return err
		}
		args = append(args, strconv.FormatUint(uint64(s[i]), 16))
	}
	_, err := t.tmux(args...)
	return err
}

// Type implements Terminal.
func (t *TmuxTerminal) Type(text string) error {
	if text == "" {
		return nil
	}
	if _, err := t.tmux("send-keys", "-t", tmuxSession, "-l", "--", tmuxArg(text)); err != nil {
		return fmt.Errorf("harness: type: %w", err)
	}
	return nil
}

// Paste implements Terminal: tmux pastes with brackets when the program
// requested bracketed paste (paste-buffer -p).
func (t *TmuxTerminal) Paste(text string) error {
	f := t.file("paste.txt")
	if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
		return err
	}
	if _, err := t.tmux("load-buffer", "-b", "e2e", f); err != nil {
		return fmt.Errorf("harness: paste: %w", err)
	}
	if _, err := t.tmux("paste-buffer", "-d", "-p", "-b", "e2e", "-t", tmuxSession); err != nil {
		return fmt.Errorf("harness: paste: %w", err)
	}
	return nil
}

// Resize implements Terminal.
func (t *TmuxTerminal) Resize(cols, rows int) error {
	if _, err := t.tmux("resize-window", "-t", tmuxSession, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)); err != nil {
		return fmt.Errorf("harness: resize: %w", err)
	}
	t.mu.Lock()
	t.cols, t.rows = cols, rows
	t.mu.Unlock()
	return nil
}

func (t *TmuxTerminal) size() (int, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cols, t.rows
}

// Screen implements Terminal (capture-pane -p).
func (t *TmuxTerminal) Screen() Screen {
	cols, rows := t.size()
	out, err := t.tmux("capture-pane", "-p", "-t", tmuxSession)
	if err != nil {
		return Screen{Cols: cols, Rows: rows, Lines: padLines(nil, rows)}
	}
	return Screen{Cols: cols, Rows: rows, Lines: padLines(strings.Split(strings.TrimSuffix(out, "\n"), "\n"), rows)}
}

// ScreenANSI implements Terminal (capture-pane -e -N -p). -N keeps the
// cells at the end of a row: without it tmux drops the ones a program
// erased with a background colour (EL), so a band across the row would
// read as ending with its text.
func (t *TmuxTerminal) ScreenANSI() string {
	out, err := t.tmux("capture-pane", "-e", "-N", "-p", "-t", tmuxSession)
	if err != nil {
		return ""
	}
	return out
}

func (t *TmuxTerminal) exitStatus() (int, bool) {
	b, err := os.ReadFile(t.file("exit"))
	if err != nil {
		return -1, false
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return -1, true
	}
	return code, true
}

func (t *TmuxTerminal) hasExited() bool {
	_, ok := t.exitStatus()
	return ok
}

// WaitFor implements Terminal.
func (t *TmuxTerminal) WaitFor(cond any, timeout time.Duration) (Screen, error) {
	return waitFor(t.Screen, t.hasExited, cond, timeout, tmuxPoll)
}

// WaitStable implements Terminal.
func (t *TmuxTerminal) WaitStable(quiet, timeout time.Duration) Screen {
	return waitStable(t.Screen, quiet, timeout, tmuxPoll)
}

func (t *TmuxTerminal) display(format string) []string {
	out, err := t.tmux("display-message", "-p", "-t", tmuxSession, format)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(out, "\n"), "\t")
}

// Cursor implements Terminal.
func (t *TmuxTerminal) Cursor() Cursor {
	f := t.display("#{cursor_x}\t#{cursor_y}\t#{cursor_flag}")
	if len(f) != 3 {
		return Cursor{}
	}
	x, _ := strconv.Atoi(f[0])
	y, _ := strconv.Atoi(f[1])
	return Cursor{X: x, Y: y, Visible: f[2] == "1"}
}

func (t *TmuxTerminal) track() *modeTracker {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := os.Open(t.file("out.log"))
	if err != nil {
		return t.tracker
	}
	defer f.Close()
	if _, err := f.Seek(t.logOff, 0); err != nil {
		return t.tracker
	}
	buf := make([]byte, 64*1024)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			t.tracker.Feed(buf[:n])
			t.logOff += int64(n)
		}
		if err != nil {
			return t.tracker
		}
	}
}

// Modes implements Terminal. Alt screen, cursor and mouse come from
// tmux's own view of the pane; bracketed paste, kitty keyboard and
// modifyOtherKeys from the program's output (tmux has no formats for
// them); Cooked from the pane's tty.
func (t *TmuxTerminal) Modes() Modes {
	m := t.track().modes()
	f := t.display("#{alternate_on}\t#{cursor_flag}\t#{mouse_any_flag}\t#{mouse_sgr_flag}\t#{pane_tty}")
	if len(f) == 5 {
		m.AltScreen = f[0] == "1"
		m.CursorVisible = f[1] == "1"
		m.Mouse = f[2] == "1"
		m.MouseSGR = f[3] == "1"
		m.Cooked, _ = cookedPath(f[4])
	}
	return m
}

// Title implements Terminal (the pane title; tmux initialises it to the
// host name until the program sets one).
func (t *TmuxTerminal) Title() string {
	f := t.display("#{pane_title}")
	if len(f) != 1 {
		return ""
	}
	return f[0]
}

// Output implements Terminal (the pipe-pane log).
func (t *TmuxTerminal) Output() []byte {
	b, _ := os.ReadFile(t.file("out.log"))
	return b
}

// programPID finds the program: the child of the pane's wrapper shell.
func (t *TmuxTerminal) programPID() (int, error) {
	f := t.display("#{pane_pid}")
	if len(f) != 1 {
		return 0, errors.New("harness: tmux pane not found")
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%s/task/%s/children", f[0], f[0])); err == nil {
		if kids := strings.Fields(string(b)); len(kids) > 0 {
			return strconv.Atoi(kids[0])
		}
	}
	out, err := exec.Command("pgrep", "-P", f[0]).Output()
	if err != nil {
		return 0, fmt.Errorf("harness: program not running in pane (pid %s)", f[0])
	}
	kids := strings.Fields(string(out))
	if len(kids) == 0 {
		return 0, fmt.Errorf("harness: program not running in pane (pid %s)", f[0])
	}
	return strconv.Atoi(kids[0])
}

// Signal implements Terminal.
func (t *TmuxTerminal) Signal(sig syscall.Signal) error {
	if t.hasExited() {
		return errors.New("harness: program already exited")
	}
	pid, err := t.programPID()
	if err != nil {
		return err
	}
	return syscall.Kill(pid, sig)
}

// WaitExit implements Terminal. The exit code is the shell's `$?`: a
// program killed by signal N reports 128+N here (the pty backend
// reports -1).
func (t *TmuxTerminal) WaitExit(timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	for {
		if code, ok := t.exitStatus(); ok {
			t.exitCode = code
			return code, nil
		}
		if time.Now().After(deadline) {
			return -1, fmt.Errorf("program did not exit within %v", timeout)
		}
		time.Sleep(tmuxPoll)
	}
}

// Close implements Terminal: stop the program, kill the private server
// and remove its state directory.
func (t *TmuxTerminal) Close() int {
	if !t.started {
		return -1
	}
	t.closeOnce.Do(func() {
		if !t.hasExited() {
			if t.Signal(syscall.SIGTERM) == nil {
				_, _ = t.WaitExit(2 * time.Second)
			}
		}
		if code, ok := t.exitStatus(); ok {
			t.exitCode = code
		}
		_, _ = t.tmux("kill-server")
		_ = os.RemoveAll(t.dir)
	})
	return t.exitCode
}
