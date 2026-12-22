package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// forgetful is a streamable HTTP server with sessions it can forget.
// Its tool "t" answers with the call's "n"; before and after let a test
// act on a call.
type forgetful struct {
	mu     sync.Mutex
	next   int
	live   map[string]bool
	refuse bool // initialize answers 503
	dials  atomic.Int32
	calls  atomic.Int32
	// onCall runs before the answer of call number i (from 1); a false
	// result cuts the connection without an answer.
	onCall func(i int, n string) bool
}

func (f *forgetful) forget() {
	f.mu.Lock()
	f.live = map[string]bool{}
	f.mu.Unlock()
}

func (f *forgetful) setRefuse(v bool) {
	f.mu.Lock()
	f.refuse = v
	f.mu.Unlock()
}

func (f *forgetful) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method, body := postMethod(r)
	if method == "" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Params struct {
			Arguments struct {
				N string `json:"n"`
			} `json:"arguments"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &req)
	answer := func(result string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	}
	sid := r.Header.Get("Mcp-Session-Id")
	f.mu.Lock()
	live, refuse := f.live[sid], f.refuse
	if method == "initialize" && !refuse {
		f.next++
		sid = fmt.Sprint("s", f.next)
		if f.live == nil {
			f.live = map[string]bool{}
		}
		f.live[sid] = true
	}
	f.mu.Unlock()
	switch {
	case method == "initialize":
		f.dials.Add(1)
		if refuse {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Mcp-Session-Id", sid)
		answer(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"f","version":"1"}}`)
	case !live:
		http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32001,"message":"Session not found"},"id":null}`, http.StatusNotFound)
	case len(req.ID) == 0:
		w.WriteHeader(http.StatusAccepted)
	case method == "tools/list":
		answer(`{"tools":[{"name":"t","inputSchema":{"type":"object"}}]}`)
	case method == "tools/call":
		i := int(f.calls.Add(1))
		if f.onCall != nil && !f.onCall(i, req.Params.Arguments.N) {
			panic(http.ErrAbortHandler)
		}
		answer(fmt.Sprintf(`{"content":[{"type":"text","text":"got %s"}]}`, req.Params.Arguments.N))
	default:
		answer(`{}`)
	}
}

// forgetfulPool is a pool whose backoff never ends within a test.
func forgetfulPool(t *testing.T, f *forgetful) *Pool {
	t.Helper()
	hs := httptest.NewServer(f)
	t.Cleanup(hs.Close)
	p := NewPool(PoolOptions{BackoffBase: time.Hour, BackoffMax: time.Hour})
	t.Cleanup(p.Close)
	p.Register("/ws", ServerConfig{Name: "f", Scope: ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}})
	return p
}

func argN(n string) json.RawMessage { return json.RawMessage(`{"n":"` + n + `"}`) }

type poolCall func(ctx context.Context, workspace, server, tool string, args json.RawMessage) (CallResult, error)

// OWN-105 (D354-69, D354-128): a server that forgot the session is
// connected again at once and the call it refused made again, for a
// hook's call and for the model's.
func TestCallAfterForgottenSession(t *testing.T) {
	f := &forgetful{}
	p := forgetfulPool(t, f)
	for name, call := range map[string]poolCall{
		"hook": p.CallHook, "tool": p.CallTool,
		"model": func(ctx context.Context, ws, srv, tool string, args json.RawMessage) (CallResult, error) {
			return p.Call(ctx, CallSpec{Workspace: ws, Server: srv, Tool: tool, Arguments: args})
		},
	} {
		for i := range 3 {
			before := f.calls.Load()
			res, err := call(ctxT(t), "/ws", "f", "t", argN(fmt.Sprint(i)))
			if err != nil || ContentText(res.Content) != fmt.Sprint("got ", i) {
				t.Fatalf("%s call %d = %q, %v", name, i, ContentText(res.Content), err)
			}
			if n := f.calls.Load() - before; n != 1 {
				t.Fatalf("%s call %d reached the server %d times", name, i, n)
			}
			f.forget()
		}
	}
}

// Every hook call that waited on the connection is made again when the
// session is forgotten, even the one the server was running; a model's
// call that may have run is not (Claude Code 2.1.354).
func TestForgottenSessionUnderRunningCall(t *testing.T) {
	for _, hook := range []bool{true, false} {
		arrived := make(chan struct{}, 4)
		f := &forgetful{}
		f.onCall = func(i int, n string) bool {
			if i == 1 {
				arrived <- struct{}{}
				time.Sleep(500 * time.Millisecond)
			}
			return true
		}
		p := forgetfulPool(t, f)
		call := poolCall(p.CallHook)
		if !hook {
			call = func(ctx context.Context, ws, srv, tool string, args json.RawMessage) (CallResult, error) {
				return p.Call(ctx, CallSpec{Workspace: ws, Server: srv, Tool: tool, Arguments: args})
			}
		}
		type out struct {
			res CallResult
			err error
		}
		slow := make(chan out, 1)
		go func() {
			res, err := call(ctxT(t), "/ws", "f", "t", argN("slow"))
			slow <- out{res, err}
		}()
		<-arrived
		f.forget()
		if res, err := call(ctxT(t), "/ws", "f", "t", argN("quick")); err != nil || ContentText(res.Content) != "got quick" {
			t.Fatalf("hook %v: refused call = %q, %v", hook, ContentText(res.Content), err)
		}
		o := <-slow
		if hook {
			if o.err != nil || ContentText(o.res.Content) != "got slow" || f.calls.Load() != 3 {
				t.Fatalf("running hook call = %q, %v (%d calls)", ContentText(o.res.Content), o.err, f.calls.Load())
			}
			continue
		}
		if !errors.Is(o.err, ErrSessionEnded) || errors.Is(o.err, ErrNotRun) || !errors.Is(o.err, ErrClosed) || f.calls.Load() != 2 {
			t.Fatalf("running model call = %v (%d calls)", o.err, f.calls.Load())
		}
	}
}

// A server that forgets every session is asked twice, not for ever.
func TestForgottenSessionRetriedOnce(t *testing.T) {
	f := &forgetful{}
	p := forgetfulPool(t, f)
	var tries atomic.Int32
	inner := f
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m, _ := postMethod(r); m == "tools/call" {
			tries.Add(1)
			http.Error(w, "Session not found", http.StatusNotFound)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	p.Register("/ws", ServerConfig{Name: "f", Scope: ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}})
	for name, call := range map[string]poolCall{"hook": p.CallHook, "tool": p.CallTool} {
		tries.Store(0)
		_, err := call(ctxT(t), "/ws", "f", "t", nil)
		if !errors.Is(err, ErrSessionEnded) || !errors.Is(err, ErrNotRun) || tries.Load() != 2 {
			t.Fatalf("%s: %v after %d tries, want the session error after 2", name, err, tries.Load())
		}
	}
}

// A call cut off without an answer is not repeated: it may have run.
func TestCutOffCallNotRepeated(t *testing.T) {
	f := &forgetful{onCall: func(i int, _ string) bool { return i != 1 }}
	p := forgetfulPool(t, f)
	_, err := p.CallHook(ctxT(t), "/ws", "f", "t", argN("a"))
	if err == nil || f.calls.Load() != 1 || !strings.HasPrefix(CallErrorText(err), "ECONNRESET: ") {
		t.Fatalf("cut call = %v (%q), %d calls", err, CallErrorText(err), f.calls.Load())
	}
	if res, err := p.CallHook(ctxT(t), "/ws", "f", "t", argN("b")); err != nil || ContentText(res.Content) != "got b" {
		t.Fatalf("next call = %q, %v", ContentText(res.Content), err)
	}
}

// A stdio server that exits during a hook's call is not called again
// for that hook, and is started at once for the next one.
func TestHookStartsExitedStdioServer(t *testing.T) {
	p := NewPool(PoolOptions{BackoffBase: time.Hour, BackoffMax: time.Hour})
	defer p.Close()
	ws := t.TempDir()
	p.Register(ws, stdioConfig("test"))
	for i := range 2 {
		if _, err := p.CallHook(ctxT(t), ws, "test", "crash", nil); !errors.Is(err, ErrClosed) || CallErrorText(err) != "Connection closed" {
			t.Fatalf("crash %d = %v, want ErrClosed", i, err)
		}
		res, err := p.CallHook(ctxT(t), ws, "test", "echo", json.RawMessage(`{"text":"again"}`))
		if err != nil || ContentText(res.Content) != "echo: again" {
			t.Fatalf("call after crash %d = %q, %v", i, ContentText(res.Content), err)
		}
	}
	// So is it for the model's next call.
	if _, err := p.CallTool(ctxT(t), ws, "test", "crash", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("crash = %v", err)
	}
	if res, err := p.CallTool(ctxT(t), ws, "test", "echo", json.RawMessage(`{"text":"tool"}`)); err != nil || ContentText(res.Content) != "echo: tool" {
		t.Fatalf("tool call after a crash = %q, %v", ContentText(res.Content), err)
	}
}

// A hook tries a server that could not be connected at every call; the
// model's calls and Ensure wait for the backoff. Hooks that wait
// together share one attempt.
func TestHookConnectsWithinBackoff(t *testing.T) {
	f := &forgetful{refuse: true}
	p := forgetfulPool(t, f)
	if _, err := p.CallHook(ctxT(t), "/ws", "f", "t", nil); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("call to a server that is down = %v", err)
	}
	dials := f.dials.Load()
	if _, err := p.CallTool(ctxT(t), "/ws", "f", "t", nil); !errors.Is(err, ErrNotConnected) || !errors.Is(err, ErrBackoff) || f.dials.Load() != dials {
		t.Fatalf("model's call within the backoff = %v (%d dials, want %d)", err, f.dials.Load(), dials)
	}
	f.setRefuse(false)
	if _, err := p.Ensure(ctxT(t), "/ws", "f"); !errors.Is(err, ErrBackoff) {
		t.Fatalf("Ensure within the backoff = %v", err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := fmt.Sprint(i)
			if res, err := p.CallHook(ctxT(t), "/ws", "f", "t", argN(n)); err != nil || ContentText(res.Content) != "got "+n {
				t.Errorf("hook %s = %q, %v", n, ContentText(res.Content), err)
			}
		}()
	}
	wg.Wait()
	if st, _ := p.State("/ws", "f"); st.Status != StatusConnected {
		t.Fatalf("state = %s", st.Status)
	}
}

// Hooks do not wait longer than hookRetryWait for a server that is
// failing, and the attempts do not pile up.
func TestHookWaitForFailingServerIsBounded(t *testing.T) {
	old := hookRetryWait
	hookRetryWait = 150 * time.Millisecond
	defer func() { hookRetryWait = old }()
	var hang atomic.Bool
	var dials atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m, _ := postMethod(r); m == "initialize" {
			dials.Add(1)
		}
		if hang.Load() {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		}
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer hs.Close()
	p := NewPool(PoolOptions{BackoffBase: time.Hour, BackoffMax: time.Hour, StartupTimeout: time.Second})
	defer p.Close()
	p.Register("/ws", ServerConfig{Name: "f", Scope: ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: hs.URL}})
	_, _ = p.CallHook(ctxT(t), "/ws", "f", "t", nil)
	hang.Store(true)
	dials.Store(0)
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			began := time.Now()
			if _, err := p.CallHook(ctxT(t), "/ws", "f", "t", nil); !errors.Is(err, ErrNotConnected) {
				t.Errorf("hook = %v", err)
			}
			if d := time.Since(began); d > 800*time.Millisecond {
				t.Errorf("a hook waited %s", d)
			}
		}()
	}
	wg.Wait()
	time.Sleep(1500 * time.Millisecond)
	if n := dials.Load(); n > 1 {
		t.Fatalf("%d connection attempts for hooks that waited together", n)
	}
}
