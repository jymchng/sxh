package client

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/shellenv"
)

// Typed helpers for the shell area (docs/protocol/shell.md). Check the
// feature strings in runtime.capabilities first: shell_user,
// shell_snapshot, shell_cwd, shell_call_timeout, shell_description,
// shell_launch_env, shell_output_file.

// LaunchEnv picks, out of a process environment (os.Environ()), the
// variables a launcher passes at session creation: PATH, the virtualenv,
// conda, nvm, pyenv, Go, Java and Rust selectors, the locale and a few
// session services. Everything else stays with the client.
func LaunchEnv(environ []string) map[string]string { return shellenv.LaunchEnv(environ) }

// SessionCreateWithEnv creates a session whose shell commands see env on
// top of the daemon's environment. The connection needs the approver
// role (a local socket has it). The daemon stores the allow-listed
// variables and refuses loader and shell-startup variables such as
// LD_PRELOAD or BASH_ENV; pass LaunchEnv(os.Environ()).
func (c *Client) SessionCreateWithEnv(ctx context.Context, name, workspacePath, idempotencyKey string, env map[string]string) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "session.create", map[string]any{
		"name": name, "workspace_path": workspacePath, "idempotency_key": idempotencyKey, "env": env,
	}, &out)
	return out, err
}

// SessionEnv is the result of session.env.set.
type SessionEnv struct {
	SessionID string            `json:"session_id"`
	Env       map[string]string `json:"env"`
	// Ignored lists the names that are not on the allow-list.
	Ignored []string `json:"ignored"`
}

// SessionEnvSet replaces the session's launch environment (approver). An
// empty env clears it.
func (c *Client) SessionEnvSet(ctx context.Context, sessionID string, env map[string]string) (*SessionEnv, error) {
	if env == nil {
		env = map[string]string{}
	}
	var out SessionEnv
	if err := c.Do(ctx, "session.env.set", map[string]any{"session_id": sessionID, "env": env}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionKeys is the result of session.keys.set: the variables kept and
// those ignored, names only.
type SessionKeys struct {
	SessionID string   `json:"session_id"`
	Keys      []string `json:"keys"`
	Ignored   []string `json:"ignored"`
}

// SessionKeysSet replaces the provider key variables of the shell that
// started or resumed the session (approver, feature session_keys;
// docs/protocol/keys.md). The daemon keeps them in memory for that
// session's model requests only; an empty keys drops them. A client
// running inside a session's shell is refused.
func (c *Client) SessionKeysSet(ctx context.Context, sessionID string, keys map[string]string) (*SessionKeys, error) {
	if keys == nil {
		keys = map[string]string{}
	}
	var out SessionKeys
	if err := c.Do(ctx, "session.keys.set", map[string]any{"session_id": sessionID, "keys": keys}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Places of SessionChildEnv.
const (
	ChildEnvBash       = "bash"
	ChildEnvHook       = "hook"
	ChildEnvMCP        = "mcp"
	ChildEnvStatusLine = "statusline"
)

// SessionChildEnv is the result of session.child_env.
type SessionChildEnv struct {
	SessionID string `json:"session_id"`
	Place     string `json:"place"`
	// Env holds the variables the session gives a child process at
	// Place (CLAUDE_CODE_SESSION_ID, CLAUDECODE, CLAUDE_CODE_ENTRYPOINT,
	// AI_AGENT, CLAUDE_PID, ... with their SXH_ names), as Claude Code
	// sets them there.
	Env map[string]string `json:"env"`
}

// SessionChildEnv returns the variables the session gives the child
// processes it starts at place (ChildEnvBash, ChildEnvHook, ChildEnvMCP
// or ChildEnvStatusLine): a client that runs a command for the session,
// such as the statusLine command, sets them (feature
// "session_child_env").
func (c *Client) SessionChildEnv(ctx context.Context, sessionID, place string) (*SessionChildEnv, error) {
	var out SessionChildEnv
	if err := c.Do(ctx, "session.child_env", map[string]any{"session_id": sessionID, "place": place}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionCwd is the result of session.cwd.set.
type SessionCwd struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	Primary   string `json:"primary"`
	Changed   bool   `json:"changed"`
}

// SessionCwdSet moves the working directory of the session's shell
// commands (controller). path is absolute or relative to the current
// directory and must lie inside the session's roots.
func (c *Client) SessionCwdSet(ctx context.Context, sessionID, path string) (*SessionCwd, error) {
	var out SessionCwd
	if err := c.Do(ctx, "session.cwd.set", map[string]any{"session_id": sessionID, "path": path}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ShellSnapshot describes the shell snapshot. State is one of disabled,
// unsupported, pending, capturing, ready or failed.
type ShellSnapshot struct {
	State      string     `json:"state"`
	Path       string     `json:"path,omitempty"`
	Mode       string     `json:"mode,omitempty"`
	CapturedAt *time.Time `json:"captured_at,omitempty"`
	DurationMS int64      `json:"duration_ms,omitempty"`
	Error      string     `json:"error,omitempty"`
	Functions  int        `json:"functions"`
	Aliases    int        `json:"aliases"`
	Exports    int        `json:"exports"`
	Refreshing bool       `json:"refreshing,omitempty"`
}

// ShellStatus is the result of shell.status and shell.snapshot.refresh.
type ShellStatus struct {
	Shell struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"shell"`
	Snapshot         ShellSnapshot `json:"snapshot"`
	DefaultTimeoutMS int64         `json:"default_timeout_ms"`
	MaxTimeoutMS     int64         `json:"max_timeout_ms"`
	OutputLimit      int           `json:"output_limit"`
	EnvAllow         []string      `json:"env_allow"`
	// KeyEnv names the provider key variables session.keys.set takes
	// (feature session_keys).
	KeyEnv []string `json:"key_env,omitempty"`
	// Session fields (shell.status with a session id).
	SessionID string            `json:"session_id,omitempty"`
	Cwd       string            `json:"cwd,omitempty"`
	Primary   string            `json:"primary,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

// ShellStatus reports the shell, its snapshot and the limits; with a
// session id also that session's working directory and environment.
func (c *Client) ShellStatus(ctx context.Context, sessionID string) (*ShellStatus, error) {
	params := map[string]any{}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	var out ShellStatus
	if err := c.Do(ctx, "shell.status", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ShellSnapshotRefresh captures the shell snapshot again (controller
// transport) and returns the new status.
func (c *Client) ShellSnapshotRefresh(ctx context.Context) (*ShellStatus, error) {
	var out ShellStatus
	if err := c.Do(ctx, "shell.snapshot.refresh", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
