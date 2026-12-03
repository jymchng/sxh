package daemonlink

import (
	"context"

	"github.com/sxh-io/sxh/internal/shellenv"
)

// ApplyLaunchEnv sends the allow-listed part of environ to session sid as
// its launch environment (SHELL-1, docs/protocol/shell.md "Launch
// environment"): the daemon's allow-list from shell.status (the built-in
// one when that fails), then session.attach as approver with this link's
// client id and session.env.set. The caller must hold the approver role;
// a later attach replaces the approver attachment with the caller's role.
// sent is false, with no error, when the daemon does not support launch
// environments (an older daemon: its commands see its own environment).
func ApplyLaunchEnv(ctx context.Context, link Link, caps Capabilities, sid string, environ []string) (sent bool, err error) {
	if sid == "" || !caps.Features["shell_launch_env"] || !caps.HasMethod("session.env.set") {
		return false, nil
	}
	var st struct {
		EnvAllow []string `json:"env_allow"`
	}
	var allow []string
	if err := link.Call(ctx, "shell.status", map[string]any{}, &st); err == nil && st.EnvAllow != nil {
		allow = st.EnvAllow
	}
	env := shellenv.LaunchEnvFor(environ, allow)
	if err := link.Call(ctx, "session.attach", map[string]any{
		"session_id": sid, "client_id": link.ClientID(), "role": string(RoleApprover),
	}, nil); err != nil {
		return false, err
	}
	if err := link.Call(ctx, "session.env.set", map[string]any{"session_id": sid, "env": env}, nil); err != nil {
		return false, err
	}
	return true, nil
}
