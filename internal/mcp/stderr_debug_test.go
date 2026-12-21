package mcp

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

// Claude Code 2.1.353 writes what a connected local server prints on
// its standard error to the debug log, one line each (2.1.352 wrote
// nothing; captures/cc-2.1.353/mcp-stderr-debug). The pool hands every
// line to OnStderr, with or without a server log.
func TestPoolReportsServerStderr(t *testing.T) {
	var mu sync.Mutex
	var got [][3]string
	ws := t.TempDir()
	p := NewPool(PoolOptions{BackoffBase: time.Hour, BackoffMax: time.Hour, OnStderr: func(workspace, server, line string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, [3]string{workspace, server, line})
	}})
	defer p.Close()
	cmd, env := mcptest.Command()
	env[mcptest.EnvVar] += ",stderr"
	p.Register(ws, ServerConfig{Name: "noisy", Scope: ScopeUser, MCPServer: config.MCPServer{Command: cmd, Env: env}})
	if _, err := p.Ensure(ctxT(t), ws, "noisy"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stderr line", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) > 0
	})
	mu.Lock()
	defer mu.Unlock()
	if got[0][0] != ws || got[0][1] != "noisy" || got[0][2] != "mcptest: ready on stdio" {
		t.Fatalf("OnStderr got %q", got)
	}
	if line := DebugStderrLine(got[0][1], got[0][2]); line != `MCP server "noisy" Server stderr: mcptest: ready on stdio` {
		t.Fatalf("debug line %q", line)
	}
}

// A last line without its line end is not lost when the server ends
// (2.1.353 logged `probe-stderr: partial` at the server's stop).
func TestLineWriterFlush(t *testing.T) {
	var got []string
	w := &lineWriter{line: func(s string) { got = append(got, s) }}
	_, _ = w.Write([]byte("one\r\n\n  \ntwo  with  spaces\npart"))
	_, _ = w.Write([]byte("ial"))
	w.flush()
	w.flush()
	if want := []string{"one", "two  with  spaces", "partial"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lines %q, want %q", got, want)
	}
}
