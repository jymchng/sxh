package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

// postMethod reads the JSON-RPC method and the body of a POST, leaving
// the request readable.
func postMethod(r *http.Request) (method string, body []byte) {
	if r.Method != http.MethodPost {
		return "", nil
	}
	body, _ = io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	var req struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal(body, &req)
	return req.Method, body
}

func hasTool(st State, name string) bool {
	for _, t := range st.Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// D353-42: an HTTP server that restarted and answers the old session
// with an error naming it ("Invalid session ID", status 400) is
// connected again, as after a 404 (Claude Code 2.1.353).
func TestPoolReconnectsAfterInvalidSessionID(t *testing.T) {
	srv := mcptest.NewServer()
	inner := srv.HTTPHandler()
	var restarted atomic.Bool
	var inits atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, _ := postMethod(r)
		switch {
		case method == "initialize":
			inits.Add(1)
			restarted.Store(false)
		case restarted.Load() && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32000,"message":"Invalid session ID"},"id":null}`))
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	p := NewPool(PoolOptions{BackoffBase: 10 * time.Millisecond})
	defer p.Close()
	p.Register("/ws", ServerConfig{Name: "r", Scope: ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}})
	if res, err := p.CallTool(ctxT(t), "/ws", "r", "echo", json.RawMessage(`{"text":"a"}`)); err != nil || ContentText(res.Content) != "echo: a" {
		t.Fatalf("first call = %q, %v", ContentText(res.Content), err)
	}
	restarted.Store(true)
	_, err := p.CallTool(ctxT(t), "/ws", "r", "echo", json.RawMessage(`{"text":"b"}`))
	if err == nil || !strings.Contains(err.Error(), "server ended the session (HTTP 400") || !strings.Contains(err.Error(), "Invalid session ID") {
		t.Fatalf("call on the old session = %v", err)
	}
	waitFor(t, "the reconnect", func() bool {
		st, _ := p.State("/ws", "r")
		return st.Status == StatusConnected && inits.Load() == 2
	})
	if res, err := p.CallTool(ctxT(t), "/ws", "r", "echo", json.RawMessage(`{"text":"c"}`)); err != nil || ContentText(res.Content) != "echo: c" {
		t.Fatalf("call after the reconnect = %q, %v", ContentText(res.Content), err)
	}
	// An error status that does not name the session is a plain error.
	for body, want := range map[string]bool{
		`{"error":{"message":"Invalid session ID"}}`: true, "Session not found": true, "Bad Request: No valid session ID provided": true,
		"Bad Request: Mcp-Session-Id header is required": false, "invalid params": false, "": false,
	} {
		if got := sessionGone(body); got != want {
			t.Errorf("sessionGone(%q) = %v, want %v", body, got, want)
		}
	}
}

// D353-43: a call in flight when the server refuses another request's
// credentials is not sent a second time, even when it may be retried
// and the server is connected again at once (Claude Code 2.1.353).
func TestCallNotResentAfterAnotherRequests401(t *testing.T) {
	srv := mcptest.NewServer()
	inner := srv.HTTPHandler()
	var slow atomic.Int32
	arrived := make(chan struct{}, 4)
	release := make(chan struct{})
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, body := postMethod(r)
		if method == "tools/call" {
			switch {
			case bytes.Contains(body, []byte(`"deny"`)):
				w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			case bytes.Contains(body, []byte(`"slow"`)):
				slow.Add(1)
				arrived <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
		}
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	defer close(release)
	var p *Pool
	var once sync.Once
	p = NewPool(PoolOptions{
		Tokens: &FileTokenStore{Path: filepath.Join(t.TempDir(), "mcp-oauth.json")},
		// The server is connected again as soon as it needs a sign-in
		// (a person signing in at once would do the same).
		OnChange: func(st State) {
			if st.Status == StatusNeedsAuth {
				once.Do(func() { _, _ = p.Restart(context.Background(), "/ws", "r") })
			}
		},
	})
	defer p.Close()
	p.Register("/ws", ServerConfig{Name: "r", Scope: ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}})
	if _, err := p.Ensure(ctxT(t), "/ws", "r"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := p.Call(ctxT(t), CallSpec{Workspace: "/ws", Server: "r", Tool: "echo", Arguments: json.RawMessage(`{"text":"slow"}`), Retry: true})
		done <- err
	}()
	<-arrived
	if _, err := p.CallTool(ctxT(t), "/ws", "r", "echo", json.RawMessage(`{"text":"deny"}`)); !IsAuthRequired(err) {
		t.Fatalf("the refused call = %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the call in flight succeeded on a closed connection")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call in flight did not end")
	}
	waitFor(t, "the reconnect", func() bool { st, _ := p.State("/ws", "r"); return st.Status == StatusConnected })
	if n := slow.Load(); n != 1 {
		t.Fatalf("the call in flight was sent %d times, want 1", n)
	}
}

// D353-46: a call that waits for a connection attempt of its server (a
// restart in progress) ends when its context does, as when the person
// presses Stop (Claude Code 2.1.353).
func TestCallWaitingForRestartEndsWithItsContext(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer hs.Close()
	defer close(release)
	p := NewPool(PoolOptions{StartupTimeout: 30 * time.Second})
	defer p.Close()
	p.Register("/ws", ServerConfig{Name: "r", Scope: ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}})
	bg, stopBG := context.WithCancel(context.Background())
	defer stopBG()
	go func() { _, _ = p.Ensure(bg, "/ws", "r") }()
	<-started
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.CallTool(ctx, "/ws", "r", "echo", json.RawMessage(`{"text":"a"}`))
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("call = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the call still waits for the connection attempt after its context ended")
	}
}

// D353-45: the answer to an earlier tools/list that arrives after a
// later one's does not replace the newer list (Claude Code 2.1.353:
// "new tools disappearing when an older tool list arrived late").
func TestLateOlderToolListIsDropped(t *testing.T) {
	srv := mcptest.NewServer()
	inner := srv.HTTPHandler()
	notes := make(chan string, 4)
	var lists atomic.Int32
	held := make(chan struct{}, 1)
	release := make(chan struct{})
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			// The notification stream.
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			f, _ := w.(http.Flusher)
			f.Flush()
			for {
				select {
				case n := <-notes:
					_, _ = fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":%q}\n\n", n)
					f.Flush()
				case <-r.Context().Done():
					return
				}
			}
		}
		if method, _ := postMethod(r); method == "tools/list" && lists.Add(1) == 2 {
			// The second list is made now (without the new tool) and
			// arrives late.
			rec := httptest.NewRecorder()
			inner.ServeHTTP(rec, r)
			held <- struct{}{}
			<-release
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	p := NewPool(PoolOptions{})
	defer p.Close()
	p.Register("/ws", ServerConfig{Name: "r", Scope: ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}})
	if st, err := p.Ensure(ctxT(t), "/ws", "r"); err != nil || hasTool(st, "extra") {
		t.Fatalf("connect: %+v, %v", st, err)
	}
	notes <- "notifications/tools/list_changed"
	<-held
	if _, err := p.CallTool(ctxT(t), "/ws", "r", "add_tool", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	notes <- "notifications/tools/list_changed"
	waitFor(t, "the new tool", func() bool { st, _ := p.State("/ws", "r"); return hasTool(st, "extra") })
	gen := p.Generation()
	close(release)
	// The late list is answered and handled; it changes nothing.
	time.Sleep(300 * time.Millisecond)
	if st, _ := p.State("/ws", "r"); !hasTool(st, "extra") {
		t.Fatalf("the late, older list replaced the newer one (generation %d -> %d): %d tools", gen, p.Generation(), len(st.Tools))
	}
}

// D353-45: a list_changed that comes after the first lists were read
// and before the server counts as connected (while its skills are
// listed) is not lost: the list is asked for again.
func TestListChangedBeforeConnectedIsReplayed(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Modern, srv.Skills = true, mcptest.DefaultSkills()
	inner := srv.HTTPHandler()
	var lists atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch method, _ := postMethod(r); method {
		case "tools/list":
			lists.Add(1)
		case "skills/list":
			// The lists are in; the server changes its tools now.
			// (The pauses let the listen stream open and the client
			// take the notification before the connection completes.)
			time.Sleep(200 * time.Millisecond)
			srv.Notify("notifications/tools/list_changed", nil)
			time.Sleep(200 * time.Millisecond)
		}
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	p := NewPool(PoolOptions{})
	defer p.Close()
	p.Register("/ws", ServerConfig{Name: "m", Scope: ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}})
	if st, err := p.Ensure(ctxT(t), "/ws", "m"); err != nil || len(st.Skills) != 1 {
		t.Fatalf("connect: %+v, %v", st, err)
	}
	waitFor(t, "the second tools/list", func() bool { return lists.Load() >= 2 })
}

// D353-01: the managed setting disableDirectMcpSkills (PoolOptions.
// SkillsOff) lists no skill of a server, shows none of a connected one
// and refuses to read one.
func TestPoolSkillsOff(t *testing.T) {
	var off atomic.Bool
	p := NewPool(PoolOptions{SkillsOff: func(string) bool { return off.Load() }})
	defer p.Close()
	ws := t.TempDir()
	p.Register(ws, modernStdioConfig("sk", true))
	st, err := p.Ensure(ctxT(t), ws, "sk")
	if err != nil || len(st.Skills) != 1 {
		t.Fatalf("state = %+v, %v", st, err)
	}
	entry := st.Skills[0]
	// Turned off while connected: at once.
	off.Store(true)
	if st, _ := p.State(ws, "sk"); len(st.Skills) != 0 {
		t.Fatalf("State still has skills: %+v", st.Skills)
	}
	for _, st := range p.States(ws) {
		if len(st.Skills) != 0 {
			t.Fatalf("States still has skills: %+v", st.Skills)
		}
	}
	if _, err := p.ReadSkill(ctxT(t), ws, "sk", entry); !errors.Is(err, ErrSkillsOff) {
		t.Fatalf("ReadSkill = %v, want ErrSkillsOff", err)
	}
	// A connection made while it is off lists none, so turning it on
	// shows them at the next connection only.
	if _, err := p.Restart(ctxT(t), ws, "sk"); err != nil {
		t.Fatal(err)
	}
	off.Store(false)
	if st, _ := p.State(ws, "sk"); len(st.Skills) != 0 {
		t.Fatalf("skills were listed while off: %+v", st.Skills)
	}
	if st, err := p.Restart(ctxT(t), ws, "sk"); err != nil || len(st.Skills) != 1 {
		t.Fatalf("after turning on: %+v, %v", st.Skills, err)
	}
}
