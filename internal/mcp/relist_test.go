package mcp

import (
	"bufio"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

// TestPoolRelistsWithoutListChangedCapability (Claude Code 2.1.346,
// probed): a server that did not declare tools.listChanged but sends
// notifications/tools/list_changed has its tools listed again, without
// a reconnect. (2.1.341 ignored the notification; nothing is polled.)
func TestPoolRelistsWithoutListChangedCapability(t *testing.T) {
	p := NewPool(PoolOptions{})
	defer p.Close()
	ws := t.TempDir()
	cfg := stdioConfig("test")
	cfg.Env[mcptest.EnvVar] += ",nolistchanged"
	p.Register(ws, cfg)
	if _, err := p.CallTool(ctxT(t), ws, "test", "add_tool", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "tool list refresh", func() bool {
		st, _ := p.State(ws, "test")
		return len(st.Tools) == 6
	})
	if st, _ := p.State(ws, "test"); st.Restarts != 0 {
		t.Fatalf("the server was reconnected: %+v", st)
	}
}

// TestMessageCap: one server message is at most 16 MiB (Claude Code
// 2.1.346), with Claude Code's text for a stdio server that writes more
// without a line end.
func TestMessageCap(t *testing.T) {
	if maxMessageBytes != 16<<20 {
		t.Fatalf("cap = %d", maxMessageBytes)
	}
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", 300)+"\n"), 16)
	if _, err := readLine(r, 100, errStdoutOverflow); err == nil || !strings.HasPrefix(err.Error(), "wrote >16MB to stdout without a JSON-RPC message boundary.") {
		t.Fatalf("err = %v", err)
	}
}
