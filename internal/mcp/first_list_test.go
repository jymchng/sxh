package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// firstListServer is a streamable-HTTP MCP server whose first
// tools/list misbehaves in the given mode; later lists answer alpha and
// beta (the first, when it answers, alpha only).
type firstListServer struct {
	mode  string
	mu    sync.Mutex
	lists int
	notes []string // notifications received
}

func (f *firstListServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal(body, &m)
	answer := func(result string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, m.ID, result)
	}
	tool := func(names ...string) string {
		s := ""
		for i, n := range names {
			if i > 0 {
				s += ","
			}
			s += fmt.Sprintf(`{"name":%q,"description":"d","inputSchema":{"type":"object"}}`, n)
		}
		return `{"tools":[` + s + `]}`
	}
	switch m.Method {
	case "initialize":
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{"listChanged":true}},"serverInfo":{"name":"first","version":"1"}}`))
	case "tools/list":
		f.mu.Lock()
		f.lists++
		n := f.lists
		f.mu.Unlock()
		if n > 1 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, answer(tool("alpha", "beta")))
			return
		}
		switch f.mode {
		case "changed":
			// list_changed on the answer's own stream, before the answer.
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
			_, _ = io.WriteString(w, "event: message\ndata: "+answer(tool("alpha"))+"\n\n")
		case "json-cut":
			full := answer(tool("alpha"))
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", fmt.Sprint(len(full)))
			_, _ = io.WriteString(w, full[:len(full)/2])
			w.(http.Flusher).Flush()
			if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = c.Close()
			}
		case "sse-cut":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":")
		case "sse-empty":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
		}
	default:
		if len(m.ID) == 0 {
			f.mu.Lock()
			f.notes = append(f.notes, m.Method+" "+string(m.Params))
			f.mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}`, m.ID))
	}
}

// Claude Code 2.1.351 (D347-16; docs/cc-parity/captures/cc-2.1.351/
// mcp-first-list): the first request of a session has the server's
// tools although (changed) a list_changed came while the first list was
// loading: the list is asked again and the newer one kept; (json-cut)
// the first answer broke in transport: asked again after 250 ms;
// (sse-cut, sse-empty) the answer's event stream ended without the
// answer: asked again once, the first request cancelled.
func TestPoolFirstToolsListAsClaudeCode(t *testing.T) {
	oldT, oldC := toolsTransportDelays, toolsCutOffDelay
	toolsTransportDelays, toolsCutOffDelay = []time.Duration{time.Millisecond, time.Millisecond}, time.Millisecond
	defer func() { toolsTransportDelays, toolsCutOffDelay = oldT, oldC }()
	for _, c := range []struct {
		mode, log string
		tools     int
	}{
		{"changed", "Refreshing tools for a tools/list_changed notification received while the first list was loading", 2},
		{"json-cut", "retrying in 1ms", 2},
		{"sse-cut", "tools/list was cut off; asking again", 2},
		{"sse-empty", "tools/list was cut off; asking again", 2},
	} {
		t.Run(c.mode, func(t *testing.T) {
			f := &firstListServer{mode: c.mode}
			hs := httptest.NewServer(f)
			defer hs.Close()
			p := NewPool(PoolOptions{LogDir: t.TempDir(), BackoffBase: time.Hour, BackoffMax: time.Hour, StartupTimeout: 10 * time.Second})
			defer p.Close()
			ws := t.TempDir()
			p.Register(ws, ServerConfig{Name: "first", Scope: ScopeUser, MCPServer: config.MCPServer{URL: hs.URL + "/mcp"}})
			st, err := p.Ensure(ctxT(t), ws, "first")
			if err != nil {
				t.Fatal(err)
			}
			if st.Status != StatusConnected || len(st.Tools) != c.tools {
				t.Fatalf("state = %s, tools %v", st.Status, st.Tools)
			}
			found := false
			for _, l := range readLog(t, st.LogPath) {
				b, _ := json.Marshal(l)
				found = found || contains(string(b), c.log)
			}
			if !found {
				t.Errorf("log lacks %q: %v", c.log, readLog(t, st.LogPath))
			}
			if c.log == "tools/list was cut off; asking again" {
				deadline := time.Now().Add(5 * time.Second)
				for {
					f.mu.Lock()
					notes := append([]string(nil), f.notes...)
					f.mu.Unlock()
					ok := false
					for _, n := range notes {
						ok = ok || contains(n, "notifications/cancelled") && contains(n, "AbortError: The operation was aborted.")
					}
					if ok {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("the first request was not cancelled: %v", notes)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
		})
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
