// Package mcptest is a tiny MCP server for tests: newline-delimited
// JSON-RPC over a reader/writer (stdio) and a streamable HTTP handler.
//
// To use it as a real stdio child process, call MaybeServeStdio from
// TestMain: when the environment variable SXH_MCP_TEST_SERVER is set
// the test binary turns into the server and exits when stdin closes.
// Configure a server with Command() / Env().
package mcptest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
)

// EnvVar switches a test binary into server mode (see MaybeServeStdio).
const EnvVar = "SXH_MCP_TEST_SERVER"

// MaybeServeStdio serves MCP on stdin/stdout and exits when the
// environment asks for it; otherwise it returns immediately.
func MaybeServeStdio() {
	if os.Getenv(EnvVar) == "" {
		return
	}
	s := NewServer()
	_ = s.Serve(os.Stdin, os.Stdout)
	os.Exit(0)
}

// Command returns the command and environment that run the current
// test binary as the stdio server.
func Command() (command string, env map[string]string) {
	return os.Args[0], map[string]string{EnvVar: "1"}
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Server is the test server. It offers:
//
//   - tools: echo {text} (returns "echo: <text>"), add {a, b}, fail
//     (isError result), crash (the stdio process exits), and, after the
//     add_tool tool was called, "extra" (a tools/list_changed
//     notification is sent);
//   - prompts: greet {who} ("Say hello to <who>.");
//   - resources: test://hello ("hello from the test server").
type Server struct {
	mu       sync.Mutex
	extra    bool
	Calls    []string // method names received, in order
	notify   func(method string)
	OnCrash  func()
	Paginate bool // tools/list returns one tool per page
}

// NewServer creates a server.
func NewServer() *Server { return &Server{OnCrash: func() { os.Exit(3) }} }

func (s *Server) tools() []map[string]any {
	obj := func(props string, required ...string) json.RawMessage {
		req, _ := json.Marshal(required)
		return json.RawMessage(`{"type":"object","properties":` + props + `,"required":` + string(req) + `}`)
	}
	list := []map[string]any{
		{"name": "echo", "description": "Echo the text back.", "inputSchema": obj(`{"text":{"type":"string"}}`, "text")},
		{"name": "add", "description": "Add two numbers.", "inputSchema": obj(`{"a":{"type":"number"},"b":{"type":"number"}}`, "a", "b")},
		{"name": "fail", "description": "Always fails.", "inputSchema": obj(`{}`)},
		{"name": "crash", "description": "Exit the server process.", "inputSchema": obj(`{}`)},
		{"name": "add_tool", "description": "Add the extra tool and notify.", "inputSchema": obj(`{}`)},
	}
	if s.extra {
		list = append(list, map[string]any{"name": "extra", "description": "Added at runtime.", "inputSchema": obj(`{}`)})
	}
	return list
}

func text(s string) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": s}}}
}

// handle processes one request and returns the response (nil for a
// notification).
func (s *Server) handle(req request) *response {
	s.mu.Lock()
	s.Calls = append(s.Calls, req.Method)
	s.mu.Unlock()
	if len(req.ID) == 0 {
		return nil
	}
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": true},
				"prompts":   map[string]any{},
				"resources": map[string]any{},
			},
			"serverInfo": map[string]any{"name": "sxh-mcptest", "version": "1.0.0"},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		s.mu.Lock()
		list := s.tools()
		s.mu.Unlock()
		if s.Paginate {
			var p struct {
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(req.Params, &p)
			i := 0
			_, _ = fmt.Sscanf(p.Cursor, "%d", &i)
			res := map[string]any{"tools": list[i : i+1]}
			if i+1 < len(list) {
				res["nextCursor"] = fmt.Sprint(i + 1)
			}
			resp.Result = res
		} else {
			resp.Result = map[string]any{"tools": list}
		}
	case "tools/call":
		var p struct {
			Name      string `json:"name"`
			Arguments struct {
				Text string  `json:"text"`
				A    float64 `json:"a"`
				B    float64 `json:"b"`
			} `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		switch p.Name {
		case "echo":
			resp.Result = text("echo: " + p.Arguments.Text)
		case "add":
			resp.Result = text(fmt.Sprint(p.Arguments.A + p.Arguments.B))
		case "fail":
			r := text("the fail tool always fails")
			r["isError"] = true
			resp.Result = r
		case "crash":
			s.OnCrash()
			resp.Result = text("crashed")
		case "add_tool":
			s.mu.Lock()
			s.extra = true
			n := s.notify
			s.mu.Unlock()
			if n != nil {
				n("notifications/tools/list_changed")
			}
			resp.Result = text("added")
		case "extra":
			resp.Result = text("extra ok")
		default:
			resp.Error = &rpcError{Code: -32602, Message: "unknown tool: " + p.Name}
		}
	case "prompts/list":
		resp.Result = map[string]any{"prompts": []map[string]any{{
			"name": "greet", "description": "Greet someone.",
			"arguments": []map[string]any{{"name": "who", "description": "Who to greet", "required": true}},
		}}}
	case "prompts/get":
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.Name != "greet" {
			resp.Error = &rpcError{Code: -32602, Message: "unknown prompt: " + p.Name}
			break
		}
		resp.Result = map[string]any{
			"description": "Greet someone.",
			"messages": []map[string]any{{
				"role":    "user",
				"content": map[string]any{"type": "text", "text": "Say hello to " + p.Arguments["who"] + "."},
			}},
		}
	case "resources/list":
		resp.Result = map[string]any{"resources": []map[string]any{{
			"uri": "test://hello", "name": "hello", "description": "A greeting.", "mimeType": "text/plain",
		}}}
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.URI != "test://hello" {
			resp.Error = &rpcError{Code: -32002, Message: "resource not found: " + p.URI}
			break
		}
		resp.Result = map[string]any{"contents": []map[string]any{{
			"uri": p.URI, "mimeType": "text/plain", "text": "hello from the test server",
		}}}
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp
}

// Serve speaks newline-delimited JSON-RPC until r ends.
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	var wmu sync.Mutex
	write := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		wmu.Lock()
		defer wmu.Unlock()
		_, _ = w.Write(append(b, '\n'))
	}
	s.mu.Lock()
	s.notify = func(method string) { write(map[string]any{"jsonrpc": "2.0", "method": method}) }
	s.mu.Unlock()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if resp := s.handle(req); resp != nil {
			write(resp)
		}
	}
	return sc.Err()
}

// HTTPHandler serves the same server over streamable HTTP. Responses
// to tools/call are sent as an SSE stream, everything else as JSON, so
// both response forms are exercised. A session id is issued on
// initialize and required afterwards.
func (s *Server) HTTPHandler() http.Handler {
	const session = "test-session-1"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		case http.MethodDelete:
			w.WriteHeader(http.StatusOK)
			return
		case http.MethodPost:
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		var req request
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if req.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != session {
			http.Error(w, "missing session", http.StatusBadRequest)
			return
		}
		resp := s.handle(req)
		if resp == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		b, _ := json.Marshal(resp)
		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", session)
		}
		if req.Method == "tools/call" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	})
}
