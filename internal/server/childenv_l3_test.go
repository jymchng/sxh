package server_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// ENV-02: the model's shell commands get the variables Claude Code
// 2.1.341 sets for its Bash tool, each with its SXH_ name: the session,
// CLAUDECODE, the entrypoint, AI_AGENT (..._agent), the daemon's pid,
// the executable, GIT_EDITOR=true and the constants; not
// CLAUDE_PROJECT_DIR or CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS.
func TestBashChildEnv(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS", "")
	e := startE1(t, nil)
	names := []string{
		"CLAUDE_CODE_SESSION_ID", "SXH_SESSION_ID", "CLAUDECODE", "SXHCODE",
		"CLAUDE_CODE_ENTRYPOINT", "SXH_ENTRYPOINT", "AI_AGENT", "SXH_VERSION",
		"CLAUDE_CODE_CHILD_SESSION", "SXH_CHILD_SESSION", "CLAUDE_CODE_SESSION_ATTENDED", "SXH_SESSION_ATTENDED",
		"CLAUDE_PID", "SXH_PID", "CLAUDE_CODE_EXECPATH", "SXH_EXECPATH", "GIT_EDITOR",
		"COREPACK_ENABLE_AUTO_PIN", "NoDefaultCurrentDirectoryInExePath",
		"CLAUDE_PROJECT_DIR", "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS",
	}
	var cmd strings.Builder
	for _, n := range names {
		cmd.WriteString(`printf '%s=%s\n' ` + n + ` "$` + n + `"; `)
	}
	out := e.run(cmd.String())
	got := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			got[k] = v
		}
	}
	pid := strconv.Itoa(os.Getpid())
	want := map[string]string{
		"CLAUDE_CODE_SESSION_ID": e.sid, "SXH_SESSION_ID": e.sid, "CLAUDECODE": "1", "SXHCODE": "1",
		"CLAUDE_CODE_ENTRYPOINT": "cli", "SXH_ENTRYPOINT": "cli",
		"AI_AGENT":    "sxh_" + strings.ReplaceAll(version.Version, ".", "-") + "_agent",
		"SXH_VERSION": version.Version,
		// A session created without -p is driven by a person.
		"CLAUDE_CODE_CHILD_SESSION": "1", "SXH_CHILD_SESSION": "1",
		"CLAUDE_CODE_SESSION_ATTENDED": "1", "SXH_SESSION_ATTENDED": "1",
		"CLAUDE_PID": pid, "SXH_PID": pid, "GIT_EDITOR": "true",
		"COREPACK_ENABLE_AUTO_PIN": "0", "NoDefaultCurrentDirectoryInExePath": "1",
		"CLAUDE_PROJECT_DIR": "", "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS": "",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if got["CLAUDE_CODE_EXECPATH"] == "" || got["CLAUDE_CODE_EXECPATH"] != got["SXH_EXECPATH"] {
		t.Errorf("CLAUDE_CODE_EXECPATH = %q, SXH_EXECPATH = %q", got["CLAUDE_CODE_EXECPATH"], got["SXH_EXECPATH"])
	}
}

// ENV-04: session.child_env gives a client the statusLine's variables
// (the terminal UI runs the command); the place decides the set.
func TestSessionChildEnvRoute(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	sl, err := e.c.SessionChildEnv(ctx, e.sid, client.ChildEnvStatusLine)
	if err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(os.Getpid())
	want := map[string]string{
		"CLAUDE_CODE_SESSION_ID": e.sid, "SXH_SESSION_ID": e.sid, "CLAUDECODE": "1", "SXHCODE": "1",
		"CLAUDE_CODE_ENTRYPOINT": "cli", "AI_AGENT": "sxh_" + strings.ReplaceAll(version.Version, ".", "-") + "_harness",
		"SXH_VERSION": version.Version, "CLAUDE_CODE_CHILD_SESSION": "1", "CLAUDE_CODE_SESSION_ATTENDED": "1",
		"CLAUDE_PID": pid, "SXH_PID": pid, "CLAUDE_PROJECT_DIR": e.ws, "SXH_PROJECT_DIR": e.ws,
		"COREPACK_ENABLE_AUTO_PIN": "0", "NoDefaultCurrentDirectoryInExePath": "1",
	}
	for k, v := range want {
		if sl.Env[k] != v {
			t.Errorf("statusline %s = %q, want %q", k, sl.Env[k], v)
		}
	}
	for _, k := range []string{"GIT_EDITOR", "CLAUDE_CODE_EXECPATH", "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS"} {
		if v, ok := sl.Env[k]; ok {
			t.Errorf("statusline has %s=%q", k, v)
		}
	}
	mcp, err := e.c.SessionChildEnv(ctx, e.sid, client.ChildEnvMCP)
	if err != nil {
		t.Fatal(err)
	}
	if mcp.Env["CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS"] != e.sid || mcp.Env["CLAUDE_PID"] != "" || mcp.Env["CLAUDE_CODE_CHILD_SESSION"] != "" {
		t.Errorf("mcp env = %v", mcp.Env)
	}
	if _, err := e.c.SessionChildEnv(ctx, e.sid, "nowhere"); err == nil {
		t.Error("an unknown place is accepted")
	}
	if _, err := e.c.SessionChildEnv(ctx, "no-such-session", client.ChildEnvBash); err == nil {
		t.Error("an unknown session is accepted")
	}
	caps, err := e.c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !caps.HasMethod("session.child_env") || !caps.Has("session_child_env") {
		t.Error("session.child_env is not advertised")
	}
}
