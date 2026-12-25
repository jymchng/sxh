// Package idetest is a fake editor for tests: an MCP server over
// WebSocket and over HTTP+SSE that speaks the tools and notifications
// of Claude Code's editor extensions (getDiagnostics, openDiff,
// close_tab, closeAllDiffTabs, executeCode, openFile; selection_changed,
// at_mentioned, ide_connected), with a lock file in a folder the test
// chooses. It never touches a real editor or the real home.
package idetest

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// AuthHeader carries the lock file's token (internal/ide.AuthHeader).
const AuthHeader = "X-Claude-Code-Ide-Authorization"

// Token is the token of every fake editor's lock file.
const Token = "test-ide-token"

// Call is one tools/call the editor received.
type Call struct {
	Name string
	Args map[string]any
}

// Diff is an openDiff call waiting for the person's answer.
type Diff struct {
	OldPath, NewPath, Contents, Tab string
	answer                          chan []map[string]any
	once                            sync.Once
}

func text(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

func (d *Diff) reply(c ...map[string]any) { d.once.Do(func() { d.answer <- c }) }

// Save answers FILE_SAVED with the text the person left in the editor.
func (d *Diff) Save(contents string) { d.reply(text("FILE_SAVED"), text(contents)) }

// Close answers TAB_CLOSED (the tab was closed: accepted as proposed).
func (d *Diff) Close() { d.reply(text("TAB_CLOSED")) }

// Reject answers DIFF_REJECTED.
func (d *Diff) Reject() { d.reply(text("DIFF_REJECTED")) }

// Editor is the fake editor.
type Editor struct {
	// Name is the server name of initialize ("" = "Fake Editor").
	Name string
	// Hang names tools that are never answered.
	Hang map[string]bool
	// Delay is how long getDiagnostics takes to answer.
	Delay time.Duration
	// OnCall, when set, sees each tools/call before it is answered.
	OnCall func(Call)
	// Diffs receives each openDiff call.
	Diffs chan *Diff

	srv *httptest.Server

	mu       sync.Mutex
	diags    map[string][]map[string]any // uri -> diagnostics
	order    []string
	calls    []Call
	notes    []Call // notifications received
	send     func([]byte) bool
	closeAll []func()
	rawDiag  string // a raw answer of getDiagnostics, when set
	sseOut   chan []byte
}

// New starts a fake editor.
func New(t testing.TB) *Editor {
	e := &Editor{Hang: map[string]bool{}, Diffs: make(chan *Diff, 16), diags: map[string][]map[string]any{}}
	e.srv = httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(e.srv.Close)
	return e
}

// Port is the editor's port.
func (e *Editor) Port() int {
	_, p, _ := net.SplitHostPort(e.srv.Listener.Addr().String())
	n, _ := strconv.Atoi(p)
	return n
}

// WSURL and SSEURL are the addresses of the two transports.
func (e *Editor) WSURL() string  { return "ws://127.0.0.1:" + strconv.Itoa(e.Port()) }
func (e *Editor) SSEURL() string { return "http://127.0.0.1:" + strconv.Itoa(e.Port()) + "/sse" }

// Server is the MCP server entry of the editor ("ws" or "sse").
func (e *Editor) Server(transport string) map[string]any {
	url := e.WSURL()
	if transport == "sse" {
		url = e.SSEURL()
	}
	return map[string]any{"type": transport, "url": url, "headers": map[string]string{AuthHeader: Token}}
}

// WriteLock writes the editor's lock file, <port>.lock, in dir (an ide/
// folder of the test's own).
func (e *Editor) WriteLock(t testing.TB, dir, transport, ideName string, folders ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "workspaceFolders": folders, "ideName": ideName, "transport": transport, "authToken": Token})
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(e.Port())+".lock"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// SetDiagnostics sets the problems of a file (uri as the editor reports
// it: "file://<path>" or "_claude_fs_right:<path>").
func (e *Editor) SetDiagnostics(uri string, diags ...map[string]any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.diags[uri]; !ok {
		e.order = append(e.order, uri)
	}
	e.diags[uri] = diags
}

// SetRawDiagnostics makes getDiagnostics answer this text as it is.
func (e *Editor) SetRawDiagnostics(text string) {
	e.mu.Lock()
	e.rawDiag = text
	e.mu.Unlock()
}

// Diagnostic builds a problem.
func Diagnostic(severity, message string, line, character int, code, source string) map[string]any {
	d := map[string]any{"message": message, "severity": severity,
		"range": map[string]any{"start": map[string]int{"line": line, "character": character}, "end": map[string]int{"line": line, "character": character + 1}}}
	if code != "" {
		d["code"] = code
	}
	if source != "" {
		d["source"] = source
	}
	return d
}

// Calls are the tools/call requests received so far.
func (e *Editor) Calls() []Call {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Call(nil), e.calls...)
}

// CallsOf are the calls of one tool.
func (e *Editor) CallsOf(name string) []Call {
	var out []Call
	for _, c := range e.Calls() {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

// Notifications are the notifications the client sent (ide_connected).
func (e *Editor) Notifications() []Call {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Call(nil), e.notes...)
}

// Notify sends a notification to the connected client; false when none
// is connected.
func (e *Editor) Notify(method string, params any) bool {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	e.mu.Lock()
	send := e.send
	e.mu.Unlock()
	return send != nil && send(b)
}

// Disconnect drops every connection.
func (e *Editor) Disconnect() {
	e.mu.Lock()
	fns := e.closeAll
	e.closeAll, e.send = nil, nil
	e.mu.Unlock()
	for _, f := range fns {
		f()
	}
}

type request struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

var tools = []struct{ name, desc, schema string }{
	{"openDiff", "Open a diff", `{"type":"object","properties":{"old_file_path":{"type":"string"},"new_file_path":{"type":"string"},"new_file_contents":{"type":"string"},"tab_name":{"type":"string"}}}`},
	{"getDiagnostics", "Get language diagnostics from the editor", `{"type":"object","properties":{"uri":{"type":"string"}}}`},
	{"close_tab", "Close a tab", `{"type":"object","properties":{"tab_name":{"type":"string"}}}`},
	{"closeAllDiffTabs", "Close all diff tabs", `{"type":"object","properties":{}}`},
	{"openFile", "Open a file", `{"type":"object","properties":{"filePath":{"type":"string"}}}`},
	{"executeCode", "Execute code in the notebook kernel", `{"type":"object","properties":{"code":{"type":"string"}},"required":["code"]}`},
}

// handle answers one message through reply (called once, maybe later).
func (e *Editor) handle(req request, reply func(any)) {
	if len(req.ID) == 0 {
		var p map[string]any
		_ = json.Unmarshal(req.Params, &p)
		e.mu.Lock()
		e.notes = append(e.notes, Call{Name: req.Method, Args: p})
		e.mu.Unlock()
		return
	}
	result := func(v any) { reply(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": v}) }
	switch req.Method {
	case "initialize":
		name := e.Name
		if name == "" {
			name = "Fake Editor"
		}
		result(map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": name, "version": "1.0.0"}})
	case "tools/list":
		var list []map[string]any
		for _, t := range tools {
			list = append(list, map[string]any{"name": t.name, "description": t.desc, "inputSchema": json.RawMessage(t.schema)})
		}
		result(map[string]any{"tools": list})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		e.mu.Lock()
		e.calls = append(e.calls, Call{Name: p.Name, Args: p.Arguments})
		hang := e.Hang[p.Name]
		e.mu.Unlock()
		// The answer is what the editor knows when the call arrives.
		diagnostics := ""
		if p.Name == "getDiagnostics" {
			uri, _ := p.Arguments["uri"].(string)
			diagnostics = e.diagnosticsText(uri)
		}
		if e.OnCall != nil {
			e.OnCall(Call{Name: p.Name, Args: p.Arguments})
		}
		if hang {
			return
		}
		content := func(c ...map[string]any) { result(map[string]any{"content": c}) }
		str := func(k string) string { s, _ := p.Arguments[k].(string); return s }
		switch p.Name {
		case "getDiagnostics":
			go func() {
				if e.Delay > 0 {
					time.Sleep(e.Delay)
				}
				content(text(diagnostics))
			}()
		case "openDiff":
			d := &Diff{OldPath: str("old_file_path"), NewPath: str("new_file_path"), Contents: str("new_file_contents"), Tab: str("tab_name"),
				answer: make(chan []map[string]any, 1)}
			e.Diffs <- d
			go func() { content(<-d.answer...) }()
		case "executeCode":
			content(text("executed: " + str("code")))
		default:
			content(text("OK"))
		}
	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			return
		}
		reply(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
	}
}

func (e *Editor) diagnosticsText(uri string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.rawDiag != "" {
		return e.rawDiag
	}
	list := []map[string]any{}
	for _, u := range e.order {
		if uri != "" && u != uri {
			continue
		}
		d := e.diags[u]
		if d == nil {
			d = []map[string]any{}
		}
		list = append(list, map[string]any{"uri": u, "diagnostics": d})
	}
	b, _ := json.Marshal(list)
	return string(b)
}

var upgrader = websocket.Upgrader{Subprotocols: []string{"mcp"}, CheckOrigin: func(*http.Request) bool { return true }}

func (e *Editor) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(AuthHeader) != Token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch {
	case websocket.IsWebSocketUpgrade(r):
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		var wmu sync.Mutex
		send := func(b []byte) bool {
			wmu.Lock()
			defer wmu.Unlock()
			return conn.WriteMessage(websocket.TextMessage, b) == nil
		}
		e.attach(send, func() { _ = conn.Close() })
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var req request
			if json.Unmarshal(msg, &req) == nil {
				e.handle(req, func(v any) { b, _ := json.Marshal(v); send(b) })
			}
		}
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/sse"):
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flush", http.StatusInternalServerError)
			return
		}
		ch := make(chan []byte, 256)
		done := make(chan struct{})
		var once sync.Once
		e.attach(func(b []byte) bool {
			select {
			case ch <- b:
				return true
			default:
				return false
			}
		}, func() { once.Do(func() { close(done) }) })
		e.mu.Lock()
		e.sseOut = ch
		e.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "event: endpoint\ndata: /messages\n\n")
		fl.Flush()
		for {
			select {
			case b := <-ch:
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
				fl.Flush()
			case <-done:
				// Drop the connection, as an editor that went away.
				if hj, ok := w.(http.Hijacker); ok {
					if c, _, err := hj.Hijack(); err == nil {
						_ = c.Close()
					}
				}
				return
			case <-r.Context().Done():
				return
			}
		}
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
		body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		var req request
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		e.mu.Lock()
		ch := e.sseOut
		e.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		e.handle(req, func(v any) {
			b, _ := json.Marshal(v)
			if ch != nil {
				ch <- b
			}
		})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (e *Editor) attach(send func([]byte) bool, drop func()) {
	e.mu.Lock()
	e.send = send
	e.closeAll = append(e.closeAll, drop)
	e.mu.Unlock()
}
