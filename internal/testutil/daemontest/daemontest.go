// Package daemontest runs a real sxh daemon inside a test: the full
// application (with every area linked through internal/modules/all),
// the protocol server and a Unix socket transport, on a fresh data
// directory. Use it for end-to-end tests of protocol features.
//
//	d := daemontest.Start(t, daemontest.Options{})
//	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
//	c := d.Client(t)
//	...
//	d.Restart(t) // same database and socket, fresh process state
//
// The data directory is created with os.MkdirTemp("", "sxh") so the
// socket path stays well below the Unix socket path limit (t.TempDir
// paths can be too long on macOS).
package daemontest

import (
	"context"
	"fmt"
	"github.com/sxh-io/sxh/internal/credstore"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	_ "github.com/sxh-io/sxh/internal/modules/all" // every registered area, as in sxh-daemon
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/pkg/client"
)

// Options configures a test daemon.
type Options struct {
	// Configure mutates the configuration before every (re)start.
	Configure func(*config.Config)
	// Modules builds extra modules for every (re)start (modules keep
	// state, so each start needs fresh instances).
	Modules func() []application.Module
	// NoRegisteredModules runs the bare core without the areas
	// registered through internal/modules/all.
	NoRegisteredModules bool
	// HTTP also starts the HTTP/WebSocket transport on 127.0.0.1:0.
	HTTP bool
	// StallTimeout overrides the per-connection stall timeout.
	StallTimeout time.Duration
	// ShutdownTimeout bounds Stop (default 10s).
	ShutdownTimeout time.Duration
	// SessionSockets serves one socket per open session (feature
	// session_sockets) in <Dir>/rt/s, with the registry in
	// <Dir>/sessions; SessionSocketOptions tunes them.
	SessionSockets       bool
	SessionSocketOptions server.SessionSocketOptions
	// KeyStore opens the store of `sxh auth set` keys. Default: a
	// credentials file in Dir, so a test daemon never reads the
	// machine's Keychain or secret service.
	KeyStore func() *credstore.Store
}

// Daemon is a running test daemon.
type Daemon struct {
	// Dir is the data directory; Socket the Unix socket path.
	Dir    string
	Socket string
	// Config is the effective configuration of the current run.
	Config *config.Config
	// App and Server are the current run's services and protocol server
	// (replaced by Restart).
	App    *application.Services
	Server *server.Server

	opts    Options
	unix    *server.UnixTransport
	socks   *server.SessionSockets
	http    *server.HTTPTransport
	running bool
	clients atomic.Int64
	// inherited sockets of the next start (Handover).
	inheritCtl  net.Listener
	inheritSess []server.InheritedSocket
}

// Start runs a daemon for the duration of the test (stopped in
// t.Cleanup).
func Start(t testing.TB, opts Options) *Daemon {
	t.Helper()
	dir, err := os.MkdirTemp("", "sxh")
	if err != nil {
		t.Fatalf("daemontest: data dir: %v", err)
	}
	d := &Daemon{Dir: dir, Socket: filepath.Join(dir, "sxh.sock"), opts: opts}
	t.Cleanup(func() {
		d.Stop()
		_ = os.RemoveAll(dir)
	})
	d.start(t)
	return d
}

func (d *Daemon) start(t testing.TB) {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = d.Dir
	cfg.DerivePaths()
	cfg.Socket.Path = d.Socket
	cfg.HTTP.Enabled = d.opts.HTTP
	cfg.HTTP.Listen = "127.0.0.1:0"
	cfg.Log.Level = "error"
	// Scripted fake models call tools directly: built-in deferral
	// (TOOL-55) is off unless a test turns it on.
	noDefer := false
	cfg.Tools.DeferBuiltins = &noDefer
	// Tests create sessions in temporary directories nobody trusted:
	// the trust gate (on by default, TOOL-82) is off unless a test turns
	// it on.
	cfg.Workspace.RequireTrust = false
	// Generated session names cost a model call per listed session,
	// which a scripted fake model would answer with its next step: off
	// unless a test turns it on.
	noName := false
	cfg.Agents.AutoName = &noName
	// The model-written state.json detail of a background session
	// (OWN-036) is a model call at each turn end, for the same reason
	// off unless a test turns it on.
	noDetail := false
	cfg.Agents.JobStateDetail = &noDetail
	// Scripted fake subagents end with their report as plain text:
	// SubagentHandback (interactive sessions) is off unless a test turns
	// it on.
	cfg.Agents.DisableSubagentHandback = true
	if d.opts.Configure != nil {
		d.opts.Configure(&cfg)
	}
	var mods []application.Module
	if d.opts.Modules != nil {
		mods = d.opts.Modules()
	}
	keys := d.opts.KeyStore
	if keys == nil {
		path := filepath.Join(d.Dir, credstore.FileName)
		meta := filepath.Join(d.Dir, credstore.MetaName)
		keys = func() *credstore.Store {
			return &credstore.Store{Primary: credstore.NewFile(path), Meta: credstore.NewMeta(meta)}
		}
	}
	app, err := application.NewWithOptions(context.Background(), &cfg, observability.NewNopLogger(), application.Options{
		Modules: mods, NoRegisteredModules: d.opts.NoRegisteredModules, KeyStore: keys,
	})
	if err != nil {
		t.Fatalf("daemontest: start: %v", err)
	}
	srv := server.New(app, &cfg)
	if d.opts.StallTimeout > 0 {
		srv.SetStallTimeout(d.opts.StallTimeout)
	}
	// Session sockets come first, as in sxh-daemon: a client attaching as
	// soon as the control socket answers (one whose connection waited in
	// an inherited listener, for instance) is offered its session socket,
	// and no request reads the server while they are being enabled.
	var socks *server.SessionSockets
	defer func() { server.CloseInherited(d.inheritSess); d.inheritSess = nil }()
	if d.opts.SessionSockets {
		o := d.opts.SessionSocketOptions
		if o.RuntimeDir == "" {
			o.RuntimeDir = filepath.Join(d.Dir, "rt")
		}
		if o.RegistryDir == "" {
			o.RegistryDir = filepath.Join(d.Dir, "sessions")
		}
		if o.Resolve.DataDir == "" {
			o.Resolve.DataDir = d.Dir
		}
		o.Inherited, d.inheritSess = d.inheritSess, nil // served (or closed) by EnableSessionSockets
		socks, err = srv.EnableSessionSockets(o)
		if err != nil {
			if d.inheritCtl != nil {
				_ = d.inheritCtl.Close()
				d.inheritCtl = nil
			}
			_ = app.Close(context.Background())
			t.Fatalf("daemontest: session sockets: %v", err)
		}
	}
	ut := server.NewUnixTransport(srv, d.Socket)
	if d.inheritCtl != nil {
		err = ut.StartListener(d.inheritCtl)
	} else {
		err = ut.Start()
	}
	d.inheritCtl = nil
	if err != nil {
		if socks != nil {
			socks.Stop()
		}
		_ = app.Close(context.Background())
		t.Fatalf("daemontest: unix transport: %v", err)
	}
	d.Config, d.App, d.Server, d.unix, d.http = &cfg, app, srv, ut, nil
	d.socks = socks
	if d.opts.HTTP {
		ht, err := server.NewHTTPTransport(srv, cfg.HTTP.Listen)
		if err == nil {
			err = ht.Start()
		}
		if err != nil {
			d.Stop()
			t.Fatalf("daemontest: http transport: %v", err)
		}
		d.http = ht
	}
	d.running = true
}

// Stop shuts the daemon down gracefully (as sxh-daemon does on SIGTERM). It is
// idempotent.
func (d *Daemon) Stop() {
	if !d.running {
		return
	}
	d.running = false
	timeout := d.opts.ShutdownTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	d.Server.Close()
	if d.http != nil {
		_ = d.http.Stop(ctx)
	}
	_ = d.unix.Stop(ctx)
	if d.socks != nil {
		d.socks.Stop()
	}
	_ = d.App.Close(ctx)
}

// Restart stops the daemon and starts a new one on the same data
// directory and socket (recovery runs as after a real restart). Clients
// of the previous run see their connection close; the fake provider is
// a new instance (script it again).
func (d *Daemon) Restart(t testing.TB) {
	t.Helper()
	d.Stop()
	d.start(t)
}

// Handover restarts the daemon in place the way a planned sxh-daemon
// restart does (internal/server/handover.go), within this process: the
// listening control and session sockets are handed to the next run, so
// their files never disappear and connection attempts made meanwhile
// wait instead of being refused. Clients see their connections close
// and reconnect to the same paths (session sockets keep their tokens).
func (d *Daemon) Handover(t testing.TB) {
	t.Helper()
	if !d.running {
		t.Fatal("daemontest: Handover of a stopped daemon")
	}
	toListener := func(f *os.File) net.Listener {
		defer f.Close()
		ln, err := net.FileListener(f)
		if err != nil {
			t.Fatalf("daemontest: handover: %v", err)
		}
		return ln
	}
	ctl, err := d.unix.ListenerFile()
	if err != nil {
		t.Fatalf("daemontest: handover: %v", err)
	}
	socks, err := d.socks.Freeze()
	if err != nil {
		t.Fatalf("daemontest: handover: %v", err)
	}
	d.inheritCtl = toListener(ctl)
	d.inheritSess = nil
	for _, h := range socks {
		d.inheritSess = append(d.inheritSess, server.InheritedSocket{SessionID: h.SessionID, Path: h.Path,
			Token: h.Token, StartedAt: h.StartedAt, Listener: toListener(h.File)})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d.running = false
	d.App.PrepareHandover() // running turns are suspended for the next run
	_ = d.unix.Handoff(ctx)
	d.socks.Handoff(ctx)
	d.Server.Close()
	if d.http != nil {
		_ = d.http.Stop(ctx)
	}
	_ = d.App.Close(ctx)
	d.start(t)
}

// Running reports whether the daemon is up.
func (d *Daemon) Running() bool { return d.running }

// Fake returns the current run's fake provider (the default provider of
// the test configuration).
func (d *Daemon) Fake() *fake.Fake {
	p, err := d.App.Providers().Get("fake")
	if err != nil {
		panic(fmt.Sprintf("daemontest: no fake provider: %v", err))
	}
	return p.(*fake.Fake)
}

// HTTPAddr is the HTTP transport address (Options.HTTP).
func (d *Daemon) HTTPAddr() string {
	if d.http == nil {
		return ""
	}
	return d.http.Addr()
}

// HTTPTokenFile is the file of the bearer token the HTTP transport
// generated ("" without Options.HTTP, with auth.tokens or with
// http.insecure_no_auth). Pass it as client.Options.TokenFile.
func (d *Daemon) HTTPTokenFile() string {
	if d.http == nil {
		return ""
	}
	return d.http.TokenFile()
}

// Client connects an SDK client over the Unix socket (closed in
// t.Cleanup). Without options it gets a unique client id.
func (d *Daemon) Client(t testing.TB, opts ...client.Options) *client.Client {
	t.Helper()
	var o client.Options
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.ClientID == "" {
		o.ClientID = fmt.Sprintf("test-client-%d", d.clients.Add(1))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := client.DialUnix(ctx, d.Socket, o)
	if err != nil {
		t.Fatalf("daemontest: dial: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
