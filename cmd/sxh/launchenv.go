package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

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
// it in the session's shell commands. The provider key variables of the
// shell go with it (session.keys.set, OWN-100): the session's model
// requests use them, in memory only. --no-shell-env leaves the session's
// environment and keys as they were.

// applyLaunchEnv sends environ's allow-listed variables to session sid.
// It needs the approver role (a PATH chosen by a weaker client would
// change what approved commands run), so --role observer or controller
// sends nothing. Failures are warnings: the session still starts.
func applyLaunchEnv(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, o *options, environ []string, warn io.Writer) {
	if o.noShellEnv || o.role != string(daemonlink.RoleApprover) || sid == "" {
		return
	}
	if _, err := daemonlink.ApplyLaunchEnv(ctx, link, caps, sid, environ); err != nil {
		var ke *daemonlink.KeysError
		if errors.As(err, &ke) {
			fmt.Fprintln(warn, "sxh: warning:", err)
			return
		}
		fmt.Fprintln(warn, "sxh: warning: the session's commands do not get this shell's environment:", err)
	}
}

// launchEnviron is the environment the TUI passes to the sessions it
// creates itself (the hub's dispatch and new-session actions, /clear):
// nil when this run sends none (--no-shell-env, or a role below approver).
func launchEnviron(o *options) []string {
	if o.noShellEnv || o.role != string(daemonlink.RoleApprover) {
		return nil
	}
	return os.Environ()
}
