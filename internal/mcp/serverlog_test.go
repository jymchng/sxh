package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

func TestServerLogPathAsClaudeCode(t *testing.T) {
	start := time.Date(2026, 12, 9, 16, 54, 56, 604e6, time.UTC)
	got := serverLogPath("/h/.sxh/cache", "/tmp/my proj", "plugin:hello:echoer", start)
	want := "/h/.sxh/cache/-tmp-my-proj/mcp-logs-plugin-hello-echoer/2026-12-09T16-54-56-604Z.jsonl"
	if got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
}

func readLog(t *testing.T, path string) []map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]string
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("line %q: %v", l, err)
		}
		if m["timestamp"] == "" || m["cwd"] == "" {
			t.Fatalf("line without timestamp or cwd: %q", l)
		}
		out = append(out, m)
	}
	return out
}

func logHas(lines []map[string]string, kind, prefix string) bool {
	for _, m := range lines {
		if strings.HasPrefix(m[kind], prefix) {
			return true
		}
	}
	return false
}

func TestPoolWritesServerLog(t *testing.T) {
	root := t.TempDir()
	p := NewPool(PoolOptions{LogDir: root, BackoffBase: time.Hour, BackoffMax: time.Hour})
	defer p.Close()
	ws := t.TempDir()
	cmd, env := mcptest.Command()
	env[mcptest.EnvVar] += ",stderr"
	p.Register(ws, ServerConfig{Name: "logged", Scope: ScopeUser, MCPServer: config.MCPServer{Command: cmd, Env: env}})
	if st, _ := p.State(ws, "logged"); st.LogPath != "" {
		t.Fatalf("log path before the first connection: %q", st.LogPath)
	}
	st, err := p.Ensure(ctxT(t), ws, "logged")
	if err != nil {
		t.Fatal(err)
	}
	if dir := filepath.Join(root, logSlug(ws), "mcp-logs-logged"); filepath.Dir(st.LogPath) != dir || !strings.HasSuffix(st.LogPath, ".jsonl") {
		t.Fatalf("log path = %q, want a .jsonl in %q", st.LogPath, dir)
	}
	if _, err := p.CallTool(ctxT(t), ws, "logged", "crash", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("crash: %v", err)
	}
	waitFor(t, "the drop and the stderr line in the log", func() bool {
		b, _ := os.ReadFile(st.LogPath)
		return strings.Contains(string(b), "Connection closed") && strings.Contains(string(b), "Server stderr")
	})
	lines := readLog(t, st.LogPath)
	for _, want := range [][2]string{
		{"debug", "Starting connection with timeout of 30000ms"},
		{"debug", "Successfully connected (transport: stdio) in "},
		{"debug", `Connection established with capabilities: {"hasTools":true,"hasPrompts":true`},
		{"debug", "Server stderr: mcptest: ready on stdio"},
		{"error", "Connection closed: "},
	} {
		if !logHas(lines, want[0], want[1]) {
			t.Errorf("log lacks %s %q: %v", want[0], want[1], lines)
		}
	}
	if lines[0]["cwd"] != ws {
		t.Errorf("cwd = %q, want %q", lines[0]["cwd"], ws)
	}
}

func TestPoolLogsFailedStart(t *testing.T) {
	root := t.TempDir()
	p := NewPool(PoolOptions{LogDir: root, BackoffBase: time.Hour, BackoffMax: time.Hour})
	defer p.Close()
	ws := t.TempDir()
	p.Register(ws, ServerConfig{Name: "bad", MCPServer: config.MCPServer{Command: "/nonexistent/sxh-mcp-server"}})
	st, err := p.Ensure(ctxT(t), ws, "bad")
	if err == nil || st.LogPath == "" {
		t.Fatalf("failed start: %+v, %v", st, err)
	}
	lines := readLog(t, st.LogPath)
	if !logHas(lines, "debug", "Connection failed after ") || !logHas(lines, "error", "Connection failed: ") {
		t.Fatalf("log = %v", lines)
	}
}

func TestPoolWithoutLogDirKeepsNoLog(t *testing.T) {
	p := NewPool(PoolOptions{})
	defer p.Close()
	ws := t.TempDir()
	p.Register(ws, stdioConfig("plain"))
	st, err := p.Ensure(ctxT(t), ws, "plain")
	if err != nil || st.LogPath != "" {
		t.Fatalf("state = %+v, %v", st, err)
	}
}

func TestLineWriterSplitsLines(t *testing.T) {
	var got []string
	w := &lineWriter{line: func(s string) { got = append(got, s) }}
	_, _ = w.Write([]byte("one\r\ntw"))
	_, _ = w.Write([]byte("o\n\nthree"))
	if strings.Join(got, "|") != "one|two" {
		t.Fatalf("lines = %q", got)
	}
}

// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-bad-*):
// one invalid tool schema refuses the whole tools/list. The server stays
// connected with no tools, its prompts and resources load, and the log
// has three retries then the error.
func TestPoolInvalidToolsListAsClaudeCode(t *testing.T) {
	old := toolsRetryDelays
	toolsRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	defer func() { toolsRetryDelays = old }()
	root := t.TempDir()
	p := NewPool(PoolOptions{LogDir: root, BackoffBase: time.Hour, BackoffMax: time.Hour})
	defer p.Close()
	ws := t.TempDir()
	cmd, env := mcptest.Command()
	env[mcptest.BadSchemaEnv] = "null_required"
	p.Register(ws, ServerConfig{Name: "demo", Scope: ScopeUser, MCPServer: config.MCPServer{Command: cmd, Env: env}})
	st, err := p.Ensure(ctxT(t), ws, "demo")
	if err != nil {
		t.Fatal(err)
	}
	const msg = "Invalid result for tools/list: tools.2.inputSchema.required: Invalid input: expected array, received null"
	if st.Status != StatusConnected || st.ToolsError != msg || len(st.Tools) != 0 || len(st.Prompts) == 0 || len(st.Resources) == 0 {
		t.Fatalf("state = %s %q tools %d prompts %d resources %d", st.Status, st.ToolsError, len(st.Tools), len(st.Prompts), len(st.Resources))
	}
	lines := readLog(t, st.LogPath)
	for _, want := range [][2]string{
		{"debug", "tools/list failed (" + msg + "); retrying in 1ms"},
		{"error", "Failed to fetch tools: " + msg},
	} {
		if !logHas(lines, want[0], want[1]) {
			t.Errorf("log lacks %s %q: %v", want[0], want[1], lines)
		}
	}
}

// Claude Code 2.1.341 (live, cc-bad-string_property): a tool whose schema
// fails the JSON Schema check is left out; the others stay.
func TestPoolLeavesOutBadSchemaToolAsClaudeCode(t *testing.T) {
	root := t.TempDir()
	p := NewPool(PoolOptions{LogDir: root, BackoffBase: time.Hour, BackoffMax: time.Hour})
	defer p.Close()
	ws := t.TempDir()
	cmd, env := mcptest.Command()
	env[mcptest.BadSchemaEnv] = "string_property"
	p.Register(ws, ServerConfig{Name: "demo", Scope: ScopeUser, MCPServer: config.MCPServer{Command: cmd, Env: env}})
	st, err := p.Ensure(ctxT(t), ws, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if st.ToolsError != "" || len(st.Tools) != 4 || len(st.LeftOut) != 1 || st.LeftOut[0] != (LeftOutTool{Name: "fail", Reason: "schema/properties/x must be object,boolean"}) {
		t.Fatalf("tools %d left out %v error %q", len(st.Tools), st.LeftOut, st.ToolsError)
	}
	if !logHas(readLog(t, st.LogPath), "error", `Skipping tool "fail": its input schema would be rejected by the API (schema/properties/x must be object,boolean). Other tools from this server remain available.`) {
		t.Fatalf("log: %v", readLog(t, st.LogPath))
	}
}
