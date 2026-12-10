package extmodule_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/version"
)

// ENV-03, ENV-05: each session runs its own stdio MCP server process,
// started with the session's variables as Claude Code 2.1.341 sets them
// for MCP servers (and not the Bash-only or hook-only ones); the process
// stops when the session is archived.
func TestMCPStdioServerPerSessionEnv(t *testing.T) {
	// Not parallel: the variables a server must not get are cleared
	// from this process's environment (the test may run in a session).
	for _, n := range []string{"CLAUDE_CODE_CHILD_SESSION", "CLAUDE_PID", "GIT_EDITOR", "CLAUDE_CODE_EXECPATH"} {
		t.Setenv(n, "")
	}
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"test": mcpServerConfig()}
		c.MCP.Blocking = true
		allowMCP(c)
	}})
	names := []string{
		"CLAUDE_CODE_SESSION_ID", "SXH_SESSION_ID", "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS", "SXH_LAUNCHED_BY_SESSION_IDS",
		"CLAUDECODE", "SXHCODE", "CLAUDE_CODE_ENTRYPOINT", "AI_AGENT", "SXH_VERSION", "CLAUDE_PROJECT_DIR",
		"COREPACK_ENABLE_AUTO_PIN", "NoDefaultCurrentDirectoryInExePath",
		"CLAUDE_CODE_CHILD_SESSION", "CLAUDE_PID", "GIT_EDITOR", "CLAUDE_CODE_EXECPATH", "$pid",
	}
	probe := func(sid string) map[string]string {
		t.Helper()
		var steps []fake.Step
		for _, n := range names {
			text := "$env:" + n
			if n == "$pid" {
				text = n
			}
			args, _ := json.Marshal(map[string]string{"text": "[" + n + "]" + text})
			steps = append(steps, fake.ToolCallStep{CallID: "c" + n, Tool: "mcp__test__echo", Args: args})
		}
		e.d.Fake().SetSteps(append(steps, fake.TextStep{Chunks: []string{"done"}})...)
		if tr := e.run(e.c, sid, "probe"); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
		}
		reqs := e.d.Fake().Requests()
		txt := reqText(reqs[len(reqs)-1])
		got := map[string]string{}
		for _, n := range names {
			// The echo is "[name]" followed by the value.
			i := strings.LastIndex(txt, "echo: ["+n+"]") // the latest probe
			if i < 0 {
				t.Fatalf("no echo of %s in %s", n, txt)
			}
			rest := txt[i+len("echo: ["+n+"]"):]
			if j := strings.IndexAny(rest, "\"\\"); j >= 0 {
				rest = rest[:j]
			}
			got[n] = rest
		}
		return got
	}
	a := e.session(e.c, "admin")
	b := e.session(e.c, "admin")
	ga, gb := probe(a), probe(b)
	ver := strings.ReplaceAll(version.Version, ".", "-")
	for sid, got := range map[string]map[string]string{a: ga, b: gb} {
		want := map[string]string{
			"CLAUDE_CODE_SESSION_ID": sid, "SXH_SESSION_ID": sid,
			"CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS": sid, "SXH_LAUNCHED_BY_SESSION_IDS": sid,
			"CLAUDECODE": "1", "SXHCODE": "1", "CLAUDE_CODE_ENTRYPOINT": "cli",
			"AI_AGENT": "sxh_" + ver + "_harness", "SXH_VERSION": version.Version, "CLAUDE_PROJECT_DIR": e.ws,
			"COREPACK_ENABLE_AUTO_PIN": "0", "NoDefaultCurrentDirectoryInExePath": "1",
			// Not in an MCP server's environment.
			"CLAUDE_CODE_CHILD_SESSION": "", "CLAUDE_PID": "", "GIT_EDITOR": "", "CLAUDE_CODE_EXECPATH": "",
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("session %s: %s = %q, want %q", sid, k, got[k], v)
			}
		}
	}
	if ga["$pid"] == "" || ga["$pid"] == gb["$pid"] {
		t.Fatalf("the two sessions share one server process (pid %q and %q)", ga["$pid"], gb["$pid"])
	}

	// Archiving a session stops its process, not the other's.
	pidA, _ := strconv.Atoi(ga["$pid"])
	pidB, _ := strconv.Atoi(gb["$pid"])
	if _, err := e.c.SessionArchive(context.Background(), a, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for syscall.Kill(pidA, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(pidA, 0) == nil {
		t.Fatalf("session a's server (pid %d) still runs after the archive", pidA)
	}
	if err := syscall.Kill(pidB, 0); err != nil {
		t.Fatalf("session b's server (pid %d) stopped with a's archive: %v", pidB, err)
	}

	// ENV-08: the last client detaching from an idle session stops its
	// processes (Claude Code's end with its terminal); the next use starts
	// them again with the same session variables.
	if err := e.c.Detach(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for syscall.Kill(pidB, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(pidB, 0) == nil {
		t.Fatalf("session b's server (pid %d) still runs after its last client detached", pidB)
	}
	if _, err := e.c.SessionAttach(context.Background(), b, "admin"); err != nil {
		t.Fatal(err)
	}
	again := probe(b)
	if again["$pid"] == gb["$pid"] || again["CLAUDE_CODE_SESSION_ID"] != b || again["CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS"] != b {
		t.Fatalf("after a new attach: pid %s (was %s), session %q", again["$pid"], gb["$pid"], again["CLAUDE_CODE_SESSION_ID"])
	}

	// ENV-08: a client whose connection drops (a crash, a killed
	// terminal) counts as detaching. While another client stays
	// attached the process keeps running; when the last one's
	// connection drops without session.detach, it stops.
	pidB2, _ := strconv.Atoi(again["$pid"])
	other := e.d.Client(t)
	if _, err := other.SessionAttach(context.Background(), b, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second) // past the reconnect grace
	if err := syscall.Kill(pidB2, 0); err != nil {
		t.Fatalf("session b's server (pid %d) stopped while a client was still attached: %v", pidB2, err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(15 * time.Second)
	for syscall.Kill(pidB2, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(pidB2, 0) == nil {
		t.Fatalf("session b's server (pid %d) still runs after its last client's connection dropped", pidB2)
	}
}
