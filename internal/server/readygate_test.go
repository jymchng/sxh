package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
)

// gateModule is a module whose Recover (Ready phase) blocks until
// release is closed, then returns fail.
type gateModule struct {
	entered chan struct{}
	release chan struct{}
	fail    error
}

func (*gateModule) Name() string                     { return "test_ready_gate" }
func (*gateModule) Init(*application.Services) error { return nil }
func (m *gateModule) Recover(context.Context) error {
	close(m.entered)
	<-m.release
	return m.fail
}
func (*gateModule) Close(context.Context) error { return nil }

// heldDaemon is a daemon in its Bind phase: application.Open done, the
// server held, the control socket listening, Start running with the
// module's Recover blocked.
type heldDaemon struct {
	app       *application.Services
	srv       *Server
	sock      string
	dir       string
	mod       *gateModule
	startErr  chan error
	releaseFn func()
}

func newHeldDaemon(t *testing.T, fail error) *heldDaemon {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	noTitle := false
	cfg.Agents.AutoName = &noTitle
	cfg.Workspace.RequireTrust = false
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "test.db")
	cfg.Socket.Path = filepath.Join(dir, "test.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	mod := &gateModule{entered: make(chan struct{}), release: make(chan struct{}), fail: fail}
	app, err := application.Open(context.Background(), &cfg, observability.NewNopLogger(), application.Options{Modules: []application.Module{mod}})
	if err != nil {
		t.Fatalf("application.Open: %v", err)
	}
	srv := New(app, &cfg)
	srv.HoldUntilReady()
	ut := NewUnixTransport(srv, cfg.Socket.Path)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	d := &heldDaemon{app: app, srv: srv, sock: cfg.Socket.Path, dir: dir, mod: mod, startErr: make(chan error, 1)}
	released := false
	t.Cleanup(func() {
		if !released {
			close(mod.release)
		}
		_ = ut.Stop(context.Background())
		srv.Close()
		_ = app.Close(context.Background())
	})
	go func() { d.startErr <- app.Start(context.Background()) }()
	<-mod.entered
	d.releaseFn = func() { released = true; close(mod.release) }
	return d
}

// releaseFn lets Recover return (set by newHeldDaemon).
func (d *heldDaemon) release() { d.releaseFn() }

type rawConn struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
}

func (d *heldDaemon) dial(t *testing.T) *rawConn {
	t.Helper()
	c, err := net.Dial("unix", d.sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return &rawConn{t: t, c: c, r: bufio.NewReader(c)}
}

func (rc *rawConn) send(id int, method string, params any) {
	rc.t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if _, err := rc.c.Write(append(raw, '\n')); err != nil {
		rc.t.Fatal(err)
	}
}

type rpcAnswer struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data"`
	} `json:"error"`
}

func (rc *rawConn) read() rpcAnswer {
	rc.t.Helper()
	_ = rc.c.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		line, err := rc.r.ReadBytes('\n')
		if err != nil {
			rc.t.Fatalf("no answer: %v", err)
		}
		var a rpcAnswer
		if json.Unmarshal(line, &a) == nil && a.ID != 0 {
			return a
		}
	}
}

func (rc *rawConn) call(id int, method string, params any) rpcAnswer {
	rc.t.Helper()
	rc.send(id, method, params)
	return rc.read()
}

// waitHeld waits until n requests are held by the gate.
func (d *heldDaemon) waitHeld(t *testing.T, n int32) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for d.srv.ready.Load().held.Load() != n {
		if time.Now().After(deadline) {
			t.Fatalf("held requests: %d, want %d", d.srv.ready.Load().held.Load(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

// PERF-BOOT-11: while the Ready phase runs (a module's Recover is
// blocked), the socket answers runtime.health ("starting"),
// runtime.capabilities (the same answer as after Ready, two_phase_boot
// advertised) and settings.get for a workspace; a request that needs the
// recovered state waits, and is served once Ready is done.
func TestReadyGateServesStartupMethodsAndHoldsTheRest(t *testing.T) {
	d := newHeldDaemon(t, nil)
	c := d.dial(t)

	h := c.call(1, "runtime.health", map[string]any{})
	var health map[string]any
	if h.Error != nil || json.Unmarshal(h.Result, &health) != nil || health["status"] != "starting" {
		t.Fatalf("health during Ready: %s %+v", h.Result, h.Error)
	}
	capsBefore := c.call(2, "runtime.capabilities", map[string]any{})
	if capsBefore.Error != nil || !strings.Contains(string(capsBefore.Result), `"`+FeatureTwoPhaseBoot+`"`) {
		t.Fatalf("capabilities during Ready: %s %+v", capsBefore.Result, capsBefore.Error)
	}
	if a := c.call(3, "settings.get", map[string]any{"workspace_path": d.dir}); a.Error != nil {
		t.Fatalf("settings.get during Ready: %+v", a.Error)
	}

	// Gated: held on its own connection while the first one is served.
	held := d.dial(t)
	held.send(10, "session.list", map[string]any{})
	held2 := d.dial(t)
	held2.send(11, "settings.get", map[string]any{"session_id": "ses_none"})
	d.waitHeld(t, 2)
	if a := c.call(4, "runtime.health", map[string]any{}); a.Error != nil {
		t.Fatalf("health with held requests: %+v", a.Error)
	}

	d.release()
	if err := <-d.startErr; err != nil {
		t.Fatalf("Start: %v", err)
	}
	d.srv.Ready()
	if a := held.read(); a.ID != 10 || a.Error != nil {
		t.Fatalf("held session.list: %+v", a.Error)
	}
	if a := held2.read(); a.ID != 11 || a.Error == nil || strings.Contains(fmt.Sprint(a.Error.Data), "start-up") {
		t.Fatalf("held settings.get of an unknown session: want its own error, got %+v", a.Error)
	}
	h = c.call(5, "runtime.health", map[string]any{})
	if json.Unmarshal(h.Result, &health) != nil || health["status"] != "ok" {
		t.Fatalf("health after Ready: %s", h.Result)
	}
	capsAfter := c.call(6, "runtime.capabilities", map[string]any{})
	var before, after map[string]any
	_ = json.Unmarshal(capsBefore.Result, &before)
	_ = json.Unmarshal(capsAfter.Result, &after)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("capabilities changed at Ready:\nbefore %s\nafter  %s", capsBefore.Result, capsAfter.Result)
	}
}

// PERF-BOOT-11: a failed Ready phase answers the held requests, and every
// later one, with the start-up failure as the daemon reports it.
func TestReadyGateReportsTheStartFailure(t *testing.T) {
	d := newHeldDaemon(t, errors.New("boom"))
	held := d.dial(t)
	held.send(1, "session.list", map[string]any{})
	d.waitHeld(t, 1)
	d.release()
	err := <-d.startErr
	if err == nil || !strings.Contains(err.Error(), "modules: recover test_ready_gate: boom") {
		t.Fatalf("Start: %v", err)
	}
	why := fmt.Sprintf("daemon: %v", err)
	d.srv.ReadyFailed(why)
	want := "sxh-daemon exited during start-up: " + why
	if a := held.read(); a.Error == nil || a.Error.Data != want {
		t.Fatalf("held request: %+v, want %q", a.Error, want)
	}
	if a := held.call(2, "turn.list", map[string]any{"session_id": "x"}); a.Error == nil || a.Error.Data != want {
		t.Fatalf("later request: %+v", a.Error)
	}
}

// PERF-BOOT-11: a daemon stopped during its Ready phase (a signal)
// answers the held requests, and every later one, as any request during
// a stop: "daemon is shutting down", not a start-up failure.
func TestReadyGateStoppedDuringStart(t *testing.T) {
	d := newHeldDaemon(t, nil)
	held := d.dial(t)
	held.send(1, "session.list", map[string]any{})
	d.waitHeld(t, 1)
	d.app.Shutdown()
	d.srv.StoppedStarting()
	const want = "daemon is shutting down"
	if a := held.read(); a.ID != 1 || a.Error == nil || a.Error.Data != want {
		t.Fatalf("held request: %+v, want %q", a.Error, want)
	}
	if a := held.call(2, "turn.list", map[string]any{"session_id": "x"}); a.Error == nil || a.Error.Data != want {
		t.Fatalf("later request: %+v", a.Error)
	}
}

// The wait for Ready does not count against the request's own limit;
// a cancelled request still stops.
func TestExtendDeadline(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), time.Minute)
	dl, _ := parent.Deadline()
	ctx, release := extendDeadline(parent, time.Hour)
	defer release()
	if got, _ := ctx.Deadline(); !got.Equal(dl.Add(time.Hour)) {
		t.Fatalf("deadline %v, want %v", got, dl.Add(time.Hour))
	}
	cancel()
	<-ctx.Done()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("err %v", ctx.Err())
	}
}

// A server never held serves every request at once.
func TestStartupMethods(t *testing.T) {
	for _, c := range []struct {
		method, params string
		want           bool
	}{
		{"runtime.health", `{}`, true},
		{"runtime.capabilities", `{}`, true},
		{"runtime.auth", `{"token":"x"}`, true},
		{"settings.get", `{"workspace_path":"/w"}`, true},
		{"settings.get", ``, true},
		{"settings.get", `{"session_id":"ses_1"}`, false},
		{"session.list", `{}`, false},
		{"session.create", `{}`, false},
		{"runtime.shutdown", `{}`, false},
	} {
		if got := startupMethod(c.method, json.RawMessage(c.params)); got != c.want {
			t.Errorf("%s %s: %v", c.method, c.params, got)
		}
	}
}
