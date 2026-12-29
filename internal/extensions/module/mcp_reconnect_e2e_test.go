package extmodule_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// flakyMCP is an HTTP MCP server that answers 503 while it is down, and
// counts what it is asked.
type flakyMCP struct {
	down  atomic.Bool
	posts atomic.Int64
	inner http.Handler
}

func (f *flakyMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		f.posts.Add(1)
	}
	if f.down.Load() {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	f.inner.ServeHTTP(w, r)
}

func newFlakyMCP(t *testing.T) (*flakyMCP, string) {
	f := &flakyMCP{inner: mcptest.NewServer().HTTPHandler()}
	f.down.Store(true)
	hs := httptest.NewServer(f)
	t.Cleanup(hs.Close)
	return f, hs.URL + "/mcp"
}

// settle waits until the server is asked nothing more for a while (the
// pool's own retries are over or far apart).
func (f *flakyMCP) settle() int64 {
	n := f.posts.Load()
	for quiet := 0; quiet < 6; {
		time.Sleep(50 * time.Millisecond)
		if m := f.posts.Load(); m != n {
			n, quiet = m, 0
		} else {
			quiet++
		}
	}
	return n
}

// OWN-122: a remote MCP server that failed is connected again when the
// model calls one of its tools by name, with a wait after a try that
// failed, as Claude Code 2.1.358 does (live, captures
// cc-2.1.358/requests-round5/mcp-reconnect.txt): the call that finds
// the server up runs; a server the user disabled is never tried.
func TestFailedRemoteServerConnectsOnACall(t *testing.T) {
	defer extmodule.SetReconnectWaits(400*time.Millisecond, 400*time.Millisecond)()
	probe, probeURL := newFlakyMCP(t)
	off, offURL := newFlakyMCP(t)
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{
			"probe": {Type: "http", URL: probeURL},
			"off":   {Type: "http", URL: offURL, Disabled: true},
		}
		c.MCP.ToolSearch = "false"
		allowMCP(c)
	}})
	sid := e.session(e.c, "admin")
	results := func() []string {
		reqs := e.d.Fake().Requests()
		var out []string
		for _, m := range reqs[len(reqs)-1].Messages {
			for _, b := range m.Blocks {
				if tr, ok := b.(providers.ToolResultBlock); ok {
					out = append(out, tr.Content)
				}
			}
		}
		return out
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__probe__echo", Args: json.RawMessage(`{"text":"one"}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "mcp__probe__echo", Args: json.RawMessage(`{"text":"two"}`)},
		fake.ToolCallStep{CallID: "c3", Tool: "mcp__off__echo", Args: json.RawMessage(`{"text":"no"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	// The notice of the failed server says it can be connected to again.
	noticed := false
	for _, r := range e.d.Fake().Requests() {
		for _, m := range r.Messages {
			for _, blk := range m.Blocks {
				if x, ok := blk.(providers.TextBlock); ok && strings.Contains(x.Text, "are unavailable for now; calling one of a server's tools by name") && strings.Contains(x.Text, "\nprobe (503): ") {
					noticed = true
				}
			}
		}
	}
	if !noticed {
		t.Error("no notice that the failed remote server can be connected to again")
	}
	got := results()
	if len(got) != 3 {
		t.Fatalf("results %q", got)
	}
	if !strings.Contains(got[0], `Error: No such tool available: mcp__probe__echo. sxh tried to connect to MCP server "probe" again and could not. It can be tried again in 1 s.`) {
		t.Errorf("the call that tried: %q", got[0])
	}
	if !strings.Contains(got[1], `Error: No such tool available: mcp__probe__echo. MCP server "probe" did not connect when it was last tried, and is not tried again for 1 s.`) {
		t.Errorf("the call within the wait: %q", got[1])
	}
	if !strings.Contains(got[2], "Error: No such tool available: mcp__off__echo") || strings.Contains(got[2], "MCP server") {
		t.Errorf("the disabled server's call: %q", got[2])
	}
	if n := off.posts.Load(); n != 0 {
		t.Errorf("the disabled server was asked %d times", n)
	}

	// The server is up again: after the wait, the call connects and runs.
	probe.down.Store(false)
	before := probe.settle()
	time.Sleep(450 * time.Millisecond)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c4", Tool: "mcp__probe__echo", Args: json.RawMessage(`{"text":"three"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "again"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	got = results()
	if last := got[len(got)-1]; strings.Contains(last, "No such tool available") || !strings.Contains(last, "three") {
		t.Errorf("the call after the server came back: %q (the server was asked %d times before, %d now)", last, before, probe.posts.Load())
	}
}

// OWN-122: a ToolSearch whose query contains the name of a remote
// server that failed connects to it again: while it is down the model
// is told what became of the try (Claude Code's two reminders), and
// once it is up the search finds its tools. A query that does not name
// the server tries nothing.
func TestFailedRemoteServerConnectsOnASearch(t *testing.T) {
	defer extmodule.SetReconnectWaits(400*time.Millisecond, 400*time.Millisecond)()
	probe, probeURL := newFlakyMCP(t)
	// A second, healthy server: its tools are deferred, so ToolSearch
	// is offered.
	e := ext10Env(t, false, func(c *config.Config) {
		c.MCP.Servers["probe"] = config.MCPServer{Type: "http", URL: probeURL}
		c.MCP.ToolSearch = ""
	})
	sid := e.session(e.c, "admin")
	said := func() string {
		reqs := e.d.Fake().Requests()
		var b strings.Builder
		for _, m := range reqs[len(reqs)-1].Messages {
			for _, blk := range m.Blocks {
				switch x := blk.(type) {
				case providers.ToolResultBlock:
					b.WriteString(x.Content + "\n")
				case providers.TextBlock:
					if strings.Contains(x.Text, "MCP server") && !strings.Contains(x.Text, "The following MCP servers") {
						b.WriteString(x.Text + "\n")
					}
				}
			}
		}
		return b.String()
	}
	probe.settle()
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"zebra"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	if got := said(); !strings.Contains(got, "These configured MCP servers failed to connect: probe (503). A ToolSearch query that contains a server's name connects to it again, with waits between tries, so if the server is still starting, wait and search again. Treat this as a connection failure, not a missing capability.") ||
		strings.Contains(got, "tried to connect to MCP server") {
		t.Errorf("a search that does not name the server:\n%s", got)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c2", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"Probe tools"}`)},
		fake.ToolCallStep{CallID: "c3", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"probe"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "search"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	got := said()
	if !strings.Contains(got, `sxh tried to connect to MCP server "probe" again and could not. It can be tried again in 1 s.`) {
		t.Errorf("the search that tried:\n%s", got)
	}
	if !strings.Contains(got, `MCP server "probe" did not connect when it was last tried, and is not tried again for 1 s.`) {
		t.Errorf("the search within the wait:\n%s", got)
	}

	probe.down.Store(false)
	probe.settle()
	time.Sleep(450 * time.Millisecond)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c4", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"probe"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "again"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	if got := lastToolResult(e.d.Fake().Requests()[len(e.d.Fake().Requests())-1]); !strings.Contains(got, "mcp__probe__echo") {
		t.Errorf("the search after the server came back: %q", got)
	}
}
