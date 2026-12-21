package daemonlink

import (
	"context"
	"fmt"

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
//
// It then sends the provider key variables of environ that shell.status
// names (key_env) with session.keys.set (OWN-100): the session's model
// requests use this shell's keys, as a new Claude Code uses its shell's.
// A failure there is a *KeysError; the launch environment was sent.
func ApplyLaunchEnv(ctx context.Context, link Link, caps Capabilities, sid string, environ []string) (sent bool, err error) {
	if sid == "" || !caps.Features["shell_launch_env"] || !caps.HasMethod("session.env.set") {
		return false, nil
	}
	var st struct {
		EnvAllow []string `json:"env_allow"`
		KeyEnv   []string `json:"key_env"`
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
	if params, ok := SessionKeysParams(caps, sid, environ, st.KeyEnv); ok {
		if err := link.Call(ctx, "session.keys.set", params, nil); err != nil {
			return true, &KeysError{Err: err}
		}
		if c, ok := link.(*Client); ok {
			c.rememberKeys(sid, params["keys"].(map[string]string))
		}
	}
	return true, nil
}

// SessionKeysParams are the params of the session.keys.set a launch
// sends for sid (ok false when it sends none: an older daemon, or a
// client that runs inside a session's environment). keys may be empty:
// the session then drops the keys an earlier shell gave it.
func SessionKeysParams(caps Capabilities, sid string, environ, keyEnv []string) (map[string]any, bool) {
	if sid == "" || !caps.Features["session_keys"] || !caps.HasMethod("session.keys.set") || shellenv.InsideSessionEnv(environ) {
		return nil, false
	}
	return map[string]any{"session_id": sid, "keys": shellenv.KeyEnvFor(environ, keyEnv)}, true
}

// KeysError is ApplyLaunchEnv's error when the daemon refused this
// shell's key variables (the session then uses the daemon's keys).
type KeysError struct{ Err error }

func (e *KeysError) Error() string {
	return fmt.Sprintf("this shell's API keys are not used for the session: %v", e.Err)
}

func (e *KeysError) Unwrap() error { return e.Err }

// ApplySessionKeys sends this shell's provider key variables to session
// sid alone (session.keys.set), for a session the TUI resumes with
// /resume: as in Claude Code, a resumed conversation uses the keys of
// the terminal it is resumed in, and for a print-mode resume before its
// API-key check. It attaches as approver with this link's client id (the
// caller must hold that role). Nothing is sent to an older daemon or
// from inside a session.
func ApplySessionKeys(ctx context.Context, link Link, caps Capabilities, sid string, environ []string) error {
	if _, ok := SessionKeysParams(caps, sid, environ, nil); !ok {
		return nil
	}
	var st struct {
		KeyEnv []string `json:"key_env"`
	}
	if err := link.Call(ctx, "shell.status", map[string]any{}, &st); err != nil {
		return &KeysError{Err: err}
	}
	if err := link.Call(ctx, "session.attach", map[string]any{
		"session_id": sid, "client_id": link.ClientID(), "role": string(RoleApprover),
	}, nil); err != nil {
		return &KeysError{Err: err}
	}
	params, _ := SessionKeysParams(caps, sid, environ, st.KeyEnv)
	if err := link.Call(ctx, "session.keys.set", params, nil); err != nil {
		return &KeysError{Err: err}
	}
	if c, ok := link.(*Client); ok {
		c.rememberKeys(sid, params["keys"].(map[string]string))
	}
	return nil
}
