package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/version"
)

// raw is what a handler produced before its output is read: an exit
// code (0 success, 2 blocking error, other non-blocking), its stdout
// (the JSON or plain answer) and stderr.
type raw struct {
	exitCode int
	stdout   string
	stderr   string
	// failure describes a handler that could not run or answer (start
	// error, timeout, cancellation, HTTP error): exitCode is -1.
	failure   string
	timedOut  bool
	cancelled bool
	// plainIsJSON: the answer is already a hook JSON document (prompt and
	// agent hooks).
	plainIsJSON bool
	// mcpFailure classes an mcp_tool hook's failure (mcpFail*): the
	// text of a block made by onFailure names the class, not the
	// server's words.
	mcpFailure string
	// label names the hook in a failure's text in place of its
	// command or URL (an SDK host's callback: "callback").
	label string
}

// hookEnv is the environment of a command hook, as Claude Code 2.1.341
// builds it: the daemon's, without the OpenTelemetry variables (OTEL_*
// and CLAUDE_CODE_OTEL_DIAG_STDERR), plus the session's
// (envx.SessionEnv with PlaceHook: CLAUDECODE, CLAUDE_CODE_SESSION_ID,
// CLAUDE_CODE_ENTRYPOINT, AI_AGENT, CLAUDE_CODE_CHILD_SESSION,
// CLAUDE_CODE_SESSION_ATTENDED, CLAUDE_PID, CLAUDE_EFFORT when the event
// carries effort, the project directory, ...) and the plugin's (or
// skill's) root; every Claude Code name comes with its SXH_ alias.
func (r *Runner) hookEnv(h Hook, dir string, payload Payload, n int) []string {
	var env []string
	for _, kv := range envx.Environ() { // without credentials under CLAUDE_CODE_SUBPROCESS_ENV_SCRUB
		if strings.HasPrefix(kv, "OTEL_") || strings.HasPrefix(kv, "CLAUDE_CODE_OTEL_") {
			continue
		}
		// The effort is the turn's, never one the daemon was started
		// with (Claude Code sets CLAUDE_EFFORT itself, and only when
		// the event has an effort).
		if strings.HasPrefix(kv, "CLAUDE_EFFORT=") || strings.HasPrefix(kv, "SXH_EFFORT=") {
			continue
		}
		env = append(env, kv)
	}
	pair := func(name, v string) { env = append(env, envx.Pair(name, v)...) }
	vars := envx.SessionVars{SessionID: payload.SessionID, ProjectDir: dir, PID: os.Getpid(), Version: version.Version}
	if payload.mainSession != "" {
		vars.SessionID = payload.mainSession
	} else if r != nil && r.MainSession != nil && payload.SessionID != "" {
		if main := r.MainSession(payload.SessionID); main != "" {
			vars.SessionID = main
		}
	}
	if r != nil && r.Attended != nil && r.Attended(payload.SessionID) {
		vars.Attended = true
	}
	if r != nil && r.Entrypoint != nil {
		vars.Entrypoint = r.Entrypoint(payload.SessionID)
	}
	if vars.Entrypoint == "" {
		vars.Entrypoint = envx.EntrypointSDKCLI
		if vars.Attended {
			vars.Entrypoint = envx.EntrypointCLI
		}
	}
	if payload.Effort != nil && payload.Effort.Level != "" {
		vars.Effort = payload.Effort.Level
	}
	env = append(env, envx.SessionEnv(envx.PlaceHook, vars)...)
	env = append(env, "SXH_HOOK_EVENT="+h.Event)
	if root := h.root(); root != "" {
		pair("CLAUDE_PLUGIN_ROOT", root)
	}
	env = append(env, optionEnv(h)...)
	if r != nil {
		env = append(env, r.Env...)
		if r.EnvFile != nil && payload.SessionID != "" && h.Shell != "powershell" {
			if f := r.EnvFile(payload.SessionID, h.Event, n); f != "" {
				pair("CLAUDE_ENV_FILE", f)
			}
		}
	}
	return env
}

// root is the directory ${CLAUDE_PLUGIN_ROOT} names for a hook: its
// plugin's, or its skill's.
func (h Hook) root() string {
	if h.PluginRoot != "" {
		return h.PluginRoot
	}
	return h.SkillRoot
}

// substPaths replaces the path placeholders of an exec-form argument.
func substPaths(s string, h Hook, dir string) string {
	for _, name := range []string{"CLAUDE_PROJECT_DIR", "SXH_PROJECT_DIR"} {
		s = strings.ReplaceAll(s, "${"+name+"}", dir)
	}
	if root := h.root(); root != "" {
		for _, name := range []string{"CLAUDE_PLUGIN_ROOT", "SXH_PLUGIN_ROOT"} {
			s = strings.ReplaceAll(s, "${"+name+"}", root)
		}
	}
	return s
}

// shellPath is the shell of a command hook: Claude Code spawns it with
// Node's shell option, /bin/sh -c on POSIX; "powershell" runs pwsh.
func (r *Runner) shellPath(h Hook) (string, error) {
	if r != nil && r.Shell != "" {
		return r.Shell, nil
	}
	if h.Shell == "powershell" {
		for _, n := range []string{"pwsh", "powershell"} {
			if p, err := exec.LookPath(n); err == nil {
				return p, nil
			}
		}
		return "", fmt.Errorf("Hook %q has shell: 'powershell' but no PowerShell executable (pwsh or powershell) was found on PATH. Install PowerShell, or remove \"shell\": \"powershell\" to use bash.", h.Command)
	}
	return "/bin/sh", nil
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// runCommand runs a command hook with input on stdin.
func (r *Runner) runCommand(ctx context.Context, h Hook, dir string, payload Payload, input []byte, n int) raw {
	out := raw{exitCode: -1}
	if why := h.optionRefusal(); why != "" {
		out.exitCode, out.stderr = 1, "Failed to run: "+why
		return out
	}
	var cmd *exec.Cmd
	if len(h.Args) > 0 {
		// Exec form: no shell; the command is resolved as an executable
		// and the path placeholders are substituted in each element.
		args := make([]string, len(h.Args))
		for i, a := range h.Args {
			args[i] = substOptions(substPaths(a, h, dir), h)
		}
		cmd = exec.Command(substOptions(substPaths(h.Command, h, dir), h), args...)
	} else {
		shell, err := r.shellPath(h)
		if err != nil {
			out.failure = err.Error()
			return out
		}
		command := h.Command
		if h.Shell == "powershell" && (r == nil || r.Shell == "") {
			command = strings.ReplaceAll(command, "${CLAUDE_PROJECT_DIR}", "${env:CLAUDE_PROJECT_DIR}")
			cmd = exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", command+"; exit $LASTEXITCODE")
		} else {
			if prefix := strings.TrimSpace(envx.Get("CLAUDE_CODE_SHELL_PREFIX")); prefix != "" {
				command = prefix + " " + shellQuote(command)
			}
			cmd = exec.Command(shell, "-c", command)
		}
	}
	cmd.Dir = dir
	cmd.Env = r.hookEnv(h, dir, payload, n)
	cmd.Stdin = bytes.NewReader(append(input, '\n'))
	stdout := &capBuffer{max: maxOutput}
	stderr := &capBuffer{max: maxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if said := asyncSaidOf(ctx); said != nil {
		cmd.Stdout = &asyncWatch{w: stdout, said: said}
	}
	// Own process group so a timeout kills the whole tree; WaitDelay
	// stops Wait from hanging on pipes inherited by grandchildren. It is
	// also how long Wait lets the output copiers drain after the hook
	// exits, so it must not be short: under load a 500ms window lost the
	// stderr reason of an exit-2 block.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second

	if err := cmd.Start(); err != nil {
		out.failure = "hook could not start: " + err.Error()
		return out
	}
	grp := execution.GroupOf(cmd.Process.Pid)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		// A hook that has just exited is not killed after the fact, and
		// a reused group id is left alone (execution.Group).
		select {
		case waitErr = <-done:
		default:
			_ = grp.Signal(syscall.SIGKILL)
			waitErr = <-done
		}
	}
	out.stdout, out.stderr = stdout.buf.String(), stderr.buf.String()
	if ctx.Err() != nil {
		out.timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		out.cancelled = !out.timedOut
		return out
	}
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) && ee.ExitCode() >= 0 {
			out.exitCode = ee.ExitCode()
		} else {
			out.failure = "hook failed: " + waitErr.Error()
		}
		return out
	}
	out.exitCode = 0
	return out
}

// typeTimeout is the default bound of a handler type: 30 s for prompt
// hooks, 60 s for agent hooks, else the event's default.
func typeTimeout(h Hook) time.Duration {
	switch h.TypeOf() {
	case config.HookPrompt:
		return 30 * time.Second
	case config.HookAgent:
		return 60 * time.Second
	}
	return 0
}

func describeTimeout(d time.Duration) string { return fmt.Sprintf("hook timed out after %s", d) }

// asyncSaidKey carries, for a command hook, what run is told when the
// hook says that it goes on in the background.
type asyncSaidKey struct{}

// asyncSaid is closed (once) when a command hook's first line of output
// is a JSON object with "async": true.
type asyncSaid struct {
	once sync.Once
	ch   chan struct{}
}

func asyncSaidOf(ctx context.Context) *asyncSaid {
	s, _ := ctx.Value(asyncSaidKey{}).(*asyncSaid)
	return s
}

// asyncWatch passes a hook's stdout on and looks at its first line.
type asyncWatch struct {
	w     io.Writer
	said  *asyncSaid
	first []byte
	done  bool
}

func (a *asyncWatch) Write(p []byte) (int, error) {
	if !a.done {
		a.first = append(a.first, p...)
		if i := bytes.IndexByte(a.first, '\n'); i >= 0 || len(a.first) > 4096 {
			a.done = true
			if i >= 0 && asyncAnswer(a.first[:i]) {
				a.said.once.Do(func() { close(a.said.ch) })
			}
			a.first = nil
		}
	}
	return a.w.Write(p)
}

// asyncAnswer reports whether line is a hook's {"async": true}.
func asyncAnswer(line []byte) bool {
	var doc struct {
		Async bool `json:"async"`
	}
	line = bytes.TrimSpace(line)
	return len(line) > 0 && line[0] == '{' && json.Unmarshal(line, &doc) == nil && doc.Async
}

// afterAsyncAnswer is a hook's output after its {"async": true} line:
// what it said once it was in the background.
func afterAsyncAnswer(stdout string) string {
	if i := strings.IndexByte(stdout, '\n'); i >= 0 && asyncAnswer([]byte(stdout[:i])) {
		return stdout[i+1:]
	}
	return stdout
}
