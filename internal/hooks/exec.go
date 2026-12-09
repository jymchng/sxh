package hooks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/config"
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
}

// hookEnv is the environment of a command hook: the daemon's, without
// the OpenTelemetry exporter variables (Claude Code drops OTEL_*), plus
// the project directory, the plugin's directories, the effort and the
// runner's additions.
func (r *Runner) hookEnv(h Hook, dir string, payload Payload, n int) []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "OTEL_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"SXH_PROJECT_DIR="+dir,
		"CLAUDE_PROJECT_DIR="+dir,
		"SXH_HOOK_EVENT="+h.Event,
		"SXH_SESSION_ID="+payload.SessionID,
	)
	if h.PluginRoot != "" {
		env = append(env, "SXH_PLUGIN_ROOT="+h.PluginRoot, "CLAUDE_PLUGIN_ROOT="+h.PluginRoot)
	}
	if h.PluginData != "" {
		env = append(env, "SXH_PLUGIN_DATA="+h.PluginData, "CLAUDE_PLUGIN_DATA="+h.PluginData)
	}
	if payload.Effort != nil && payload.Effort.Level != "" {
		env = append(env, "SXH_EFFORT="+payload.Effort.Level, "CLAUDE_EFFORT="+payload.Effort.Level)
	}
	if r != nil {
		env = append(env, r.Env...)
		if r.EnvFile != nil && payload.SessionID != "" {
			if f := r.EnvFile(payload.SessionID, h.Event, n); f != "" {
				env = append(env, "SXH_ENV_FILE="+f, "CLAUDE_ENV_FILE="+f)
			}
		}
	}
	return env
}

// shellPath is the shell of a command hook: "bash" uses the user's
// $SHELL when it is a POSIX shell (bash, zsh, sh), else bash, else sh.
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
		return "", errors.New("shell \"powershell\" is not available (pwsh not found)")
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		switch base := sh[strings.LastIndex(sh, "/")+1:]; base {
		case "bash", "zsh", "sh":
			if _, err := os.Stat(sh); err == nil {
				return sh, nil
			}
		}
	}
	if p, err := exec.LookPath("bash"); err == nil {
		return p, nil
	}
	return "sh", nil
}

// runCommand runs a command hook with input on stdin.
func (r *Runner) runCommand(ctx context.Context, h Hook, dir string, payload Payload, input []byte, n int) raw {
	out := raw{exitCode: -1}
	var cmd *exec.Cmd
	if len(h.Args) > 0 {
		// Exec form: no shell; the command is resolved as an executable.
		cmd = exec.Command(h.Command, h.Args...)
	} else {
		shell, err := r.shellPath(h)
		if err != nil {
			out.failure = err.Error()
			return out
		}
		if h.Shell == "powershell" && (r == nil || r.Shell == "") {
			cmd = exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", h.Command)
		} else {
			cmd = exec.Command(shell, "-c", h.Command)
		}
	}
	cmd.Dir = dir
	cmd.Env = r.hookEnv(h, dir, payload, n)
	cmd.Stdin = bytes.NewReader(input)
	stdout := &capBuffer{max: maxOutput}
	stderr := &capBuffer{max: maxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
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
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		waitErr = <-done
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
