package main

import (
	"context"
	"fmt"
	"io"

	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// The launch environment (SHELL-1, docs/protocol/shell.md "Launch
// environment"). Claude Code's Bash tool inherits the environment of the
// shell that started it: inside an activated virtualenv, python is that
// virtualenv's. sxh-daemon may have been started elsewhere, so the
// launcher passes the allow-listed part of its own environment (PATH,
// VIRTUAL_ENV, CONDA_PREFIX, NVM_BIN, LANG, ...) to the session it starts
// or resumes, with session.env.set. The daemon vets it again, stores it in
// the session (shell.env, values redacted in session records) and exports
// it in the session's shell commands. --no-shell-env leaves the session's
// environment as it was.

// applyLaunchEnv sends environ's allow-listed variables to session sid.
// It needs the approver role (a PATH chosen by a weaker client would
// change what approved commands run), so --role observer or controller
// sends nothing. Failures are warnings: the session still starts.
func applyLaunchEnv(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, o *options, environ []string, warn io.Writer) {
	if o.noShellEnv || o.role != string(daemonlink.RoleApprover) || sid == "" {
		return
	}
	if !caps.Features["shell_launch_env"] || !caps.HasMethod("session.env.set") {
		return // an older daemon: its commands see its own environment
	}
	// The daemon's allow-list (tools.shell_env_allow extends the
	// built-in one); without it the built-in list.
	var st struct {
		EnvAllow []string `json:"env_allow"`
	}
	var allow []string
	if err := link.Call(ctx, "shell.status", map[string]any{}, &st); err == nil && st.EnvAllow != nil {
		allow = st.EnvAllow
	}
	env := shellenv.LaunchEnvFor(environ, allow)
	// session.env.set needs an approver attachment; the caller's own
	// attach later replaces it with the run's role.
	err := link.Call(ctx, "session.attach", map[string]any{
		"session_id": sid, "client_id": link.ClientID(), "role": string(daemonlink.RoleApprover),
	}, nil)
	if err == nil {
		err = link.Call(ctx, "session.env.set", map[string]any{"session_id": sid, "env": env}, nil)
	}
	if err != nil {
		fmt.Fprintln(warn, "sxh: warning: the session's commands do not get this shell's environment:", err)
	}
}
