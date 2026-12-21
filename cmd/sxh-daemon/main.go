package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/sxh-io/sxh/internal/autofixpr"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/devprof"
	"github.com/sxh-io/sxh/internal/envx"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/fsperm"
	"github.com/sxh-io/sxh/internal/lockfile"
	"github.com/sxh-io/sxh/internal/mcp/mcpcli"
	_ "github.com/sxh-io/sxh/internal/modules/all"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/plugins/plugincli"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/procwrap"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/settings/configcli"
	"github.com/sxh-io/sxh/internal/version"
)

func main() {
	envx.ApplyTmpDir()
	// SXH_CPUPROFILE and SXH_TRACE (docs/troubleshooting.md): profiles of
	// the daemon's whole run, written when it stops.
	devprof.Start(os.Stderr)
	defer devprof.Stop()
	// A key stored with `sxh auth set` selects its provider when none
	// is configured (config.LoadRuntime).
	config.StoredKey = credstore.Probe
	// The process shim: this binary supervising one shell command so it
	// outlives the daemon (internal/procs/shim.go).
	if procs.IsShim(os.Args) {
		os.Exit(procs.RunShim(os.Args[2:]))
	}
	// The /autofix-pr watcher (internal/autofixpr) runs here: a process
	// of the autofix agent's session, read by its monitor.
	if len(os.Args) > 1 && os.Args[1] == autofixpr.Command {
		os.Exit(autofixpr.Main(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `sxh plugin …` runs here: validation reads plugins with the
	// daemon's extension loaders (see internal/plugins/plugincli).
	if len(os.Args) > 1 && os.Args[1] == "plugin" {
		os.Exit(plugincli.Run(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `sxh config …` runs here: it reads and writes the settings files
	// with the settings package (internal/settings/configcli).
	if len(os.Args) > 1 && os.Args[1] == "config" {
		os.Exit(configcli.Run(os.Args[2:], configcli.DefaultEnv()))
	}
	// `sxh doctor` validates the settings files here (doctor.go).
	if len(os.Args) > 1 && os.Args[1] == doctorSettingsCommand {
		os.Exit(doctorSettings(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `sxh install` and `sxh update` read the updater settings here
	// (updater.go).
	if len(os.Args) > 1 && os.Args[1] == updaterSettingsCommand {
		os.Exit(updaterSettings(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `sxh mcp …` runs here too: it reads the settings files and serves
	// the built-in tools (internal/mcp/mcpcli).
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(mcpcli.Run(os.Args[2:], mcpcli.DefaultEnv()))
	}
	cfgPath := flag.String("settings", "", "extra settings: a settings JSON file or a JSON object (default: $"+config.EnvSettings+"); ~/.sxh/settings.json and the managed settings are read in any case")
	flag.Func("config", "removed: config.json is no longer read (use -settings with a settings file)", func(string) error {
		return errors.New(config.FormerFlagMessage)
	})
	dbPath := flag.String("db", "", "override database path")
	socketPath := flag.String("socket", "", "override unix socket path")
	httpListen := flag.String("http", "", "override HTTP listen address")
	logLevel := flag.String("log-level", "", "override log level")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.Full())
		return
	}
	// The client that started this daemon waits on this pipe (ready.go).
	ready := takeReadyPipe()

	// A daemon started by its predecessor's restart inherits the
	// listening sockets (internal/server/handover.go).
	inh, err := server.InheritFromEnv()
	if err != nil {
		fatal("%v", err)
	}
	if inh != nil {
		defer inh.Close()
	}
	failed := func(format string, args ...any) {
		inh.Report("failed: " + fmt.Sprintf(format, args...))
		fatal(format, args...)
	}

	// Network variables in the settings files' "env" objects (Claude
	// Code's ~/.claude/settings.json included) become the daemon's own
	// environment before the configuration reads it, as Claude Code
	// applies its settings' env at start-up (docs/cc-parity/networking.md).
	envApplied, envWarnings := netx.ApplySettingsEnv(settings.EnvSources(), os.Setenv)

	// Automatic restarts (autorestart.go): what this daemon was started
	// for, and the daemon-level keys and files as they are before the
	// configuration is read from them.
	restartTarget := takeRestartTarget()
	autoOn := !autoRestartOff()
	var startKeys map[string]string
	var startSig string
	if autoOn {
		startKeys, _ = daemonKeyValues(*cfgPath)
	}

	cfg, err := config.LoadRuntime(*cfgPath, func(c *config.Config) {
		if *dbPath != "" {
			c.Database.Path = *dbPath
		}
		if *socketPath != "" {
			c.Socket.Path = *socketPath
		}
		if *httpListen != "" {
			c.HTTP.Listen = *httpListen
		}
	})
	if err != nil {
		failed("config: %v", err)
	}
	if autoOn {
		startSig = sourcesSignature(*cfgPath, cfg.Unconfigured())
	}
	// The binary this daemon runs: runtime.health reports it (build_id),
	// so that clients restart a daemon whose binary was replaced.
	exe, _ := version.Executable()
	exeID := ""
	if exe != "" {
		exeID, _ = version.FileID(exe)
	}
	application.SetDaemonBuild(application.DaemonBuild{ID: version.BuildID(exeID), Executable: exe, AutoRestart: autoOn})
	logger, err := observability.NewLogger(cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		failed("logger: %v", err)
	}
	if *logLevel != "" {
		if logger, err = observability.NewLogger(*logLevel, cfg.Log.Format); err != nil {
			failed("logger: %v", err)
		}
	}
	// /debug copies a session's records to its debug log.
	logger = observability.WithSessionDebug(logger)
	// The corporate launcher (processWrapper, CLAUDE_CODE_PROCESS_WRAPPER):
	// the setting goes into the environment unless the variable is set,
	// so the processes this daemon starts of itself inherit it.
	procwrap.Materialize(cfg.ProcessWrapper)
	if st := procwrap.Current(); st.Warning() != "" {
		logger.Error(st.Warning())
	} else if st.Record != "" {
		logger.Info("process wrapper", "launcher", st.Record)
	}
	for _, a := range envApplied {
		logger.Info("network variable from settings env", "name", a.Name, "source", a.Source)
	}
	for _, w := range envWarnings {
		logger.Warn(w)
	}
	// The socket goes in a verified runtime directory (ARCH-12, ARCH-13).
	if err := runtimedir.ForDaemon(cfg, logger); err != nil {
		failed("runtime directory: %v", err)
	}
	handedOver := false
	defer func() {
		if !handedOver {
			runtimedir.Cleanup(cfg)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// Every stop is bounded, in every phase (stopguard.go): from the
	// signal on, or from the start of a stop for another reason below.
	guard := newStopGuard(logger, cfg.ShutdownTimeout.D(), config.PIDPath(cfg.Socket.Path))
	go func() {
		<-ctx.Done()
		guard.begin("signal")
	}()

	// The start has two phases (PERF-BOOT-11, application.Open and
	// Start): Bind (lock, database, migrations, the modules' seams, then
	// the sockets) and Ready (recovery, the modules' Recover, resumed
	// turns, the queue drain), which runs once the sockets answer. Until
	// Ready is done the server answers runtime.health ("starting"),
	// runtime.capabilities and runtime.auth and holds every other
	// request (internal/server/readygate.go).

	// B17: single instance per database. The lock is taken before the
	// application starts, because startup recovery interrupts every turn
	// that was running — a second daemon must never do that to a live one.
	if err := fsperm.MkdirAll(filepath.Dir(cfg.Database.Path)); err != nil {
		failed("data dir: %v", err)
	}
	var lock *lockfile.Lock
	if inh != nil {
		// The predecessor stops once told this daemon is armed, and
		// releases the database lock when it exits.
		logger.Info("taking over from the previous daemon", "pid", inh.FromPID)
		inh.Report("armed")
		lock, err = acquireWhenFree(ctx, cfg.Database.Path+".lock", cfg.ShutdownTimeout.D()+time.Minute)
	} else {
		lock, err = lockfile.Acquire(cfg.Database.Path + ".lock")
	}
	if err != nil {
		if errors.Is(err, lockfile.ErrLocked) {
			failed("another sxh-daemon is already running on %s (%v)", cfg.Database.Path, err)
		}
		failed("lock: %v", err)
	}
	defer func() { _ = lock.Release() }()

	// Background shells run under this binary as their shim, so they
	// survive a restart or crash of the daemon (ARCH-19).
	if exe, err := os.Executable(); err == nil {
		application.UseProcessShim(exe)
	} else {
		logger.Warn("background shells end with the daemon: cannot find its binary", "err", err)
	}
	app, err := application.Open(ctx, cfg, logger, application.Options{})
	if err != nil {
		failed("daemon: %v", err)
	}
	// runtime.keys and runtime.restart read the settings files as the
	// next daemon will, so a provider added since the start can get its
	// key from `sxh daemon restart`.
	app.SetConfigReloader(func() (*config.Config, error) { return config.LoadRuntime(*cfgPath, nil) })
	if inh != nil {
		app.SetCarriedKeyEnv(inh.CarriedEnv)
		// Before Start and Recover, so resumed turns have their sessions'
		// keys. The values are never logged.
		if err := app.ImportSessionKeys(inh.TakeSessionKeys()); err != nil {
			logger.Warn("session keys from the previous daemon", "err", err)
		}
	}

	srv := server.New(app, cfg)
	srv.HoldUntilReady()
	// SIGHUP and runtime.restart restart the daemon in place, keeping
	// its sockets (restart.go). The handler is set before the sockets
	// answer, so runtime.capabilities advertises it from the first
	// answer; runtime.restart itself waits for the Ready phase.
	restarts := make(chan restartRequest, 1)
	srv.SetRestartHandler(func(drain time.Duration, env map[string]string) error {
		select {
		case restarts <- restartRequest{drain: drain, env: env}:
			return nil
		default:
			return errors.New("a restart is already under way")
		}
	})
	// One socket per open session beside the control socket (feature
	// session_sockets; docs/cc-parity/session-sockets.md). They are
	// enabled first, so a client attaching as soon as the control socket
	// answers is offered its session socket (taken over or bound again).
	var sessSocks *server.SessionSockets
	if !cfg.Socket.NoSessionSockets {
		sessSocks, err = srv.EnableSessionSockets(server.SessionSocketOptions{
			RuntimeDir:  filepath.Dir(cfg.Socket.Path),
			Resolve:     runtimedir.Options{DataDir: cfg.DataDir},
			RegistryDir: filepath.Join(cfg.DataDir, "sessions"),
			Inherited:   inh.Sessions(),
		})
		if err != nil {
			logger.Warn("session sockets are off: "+err.Error(), "next", "every client uses the control socket")
		} else {
			logger.Info("session sockets enabled", "dir", sessSocks.Dir())
		}
	}

	// The HTTP transport starts before the control socket: a client
	// (`sxh daemon start`, the TUI) takes the daemon as started as soon
	// as the control socket answers, so everything that can still make
	// the start fail comes first. With the socket first, a daemon whose
	// HTTP port was taken was reported as started and then exited.
	var httpT *server.HTTPTransport
	stopHTTP := func() {
		if httpT != nil {
			_ = httpT.Stop(context.Background())
		}
	}
	if cfg.HTTP.Enabled {
		// The transport refuses to start when the listen address and the
		// authentication settings do not fit (see docs/protocol/transport.md).
		t, err := server.NewHTTPTransport(srv, cfg.HTTP.Listen)
		if err == nil {
			err = t.Start()
		}
		if err != nil {
			if sessSocks != nil {
				sessSocks.Stop()
			}
			app.Close(context.Background())
			failed("http transport: %v", err)
		}
		httpT = t
		logger.Info("http transport listening", "addr", httpT.Addr(), "token_file", httpT.TokenFile())
	}

	unixT := server.NewUnixTransport(srv, cfg.Socket.Path)
	if ln := inh.Control(cfg.Socket.Path); ln != nil {
		err = unixT.StartListener(ln)
	} else {
		err = unixT.Start()
	}
	if err != nil {
		stopHTTP()
		if sessSocks != nil {
			sessSocks.Stop()
		}
		app.Close(context.Background())
		failed("unix transport: %v", err)
	}
	// The pid file sits beside the socket (config.PIDPath); it is
	// written once the Ready phase is done, as before the two phases:
	// a pid file names a daemon that has recovered.
	pidPath := config.PIDPath(cfg.Socket.Path)
	logger.Info("sxh daemon listening", "socket", cfg.Socket.Path)
	// The client that started this daemon learns that the socket
	// answers (readyBound), then that the start is done (signalReady,
	// after the Ready phase) or failed (the pipe closes unwritten).
	signalBound(ready)
	readyErr := make(chan error, 1)
	go func() { readyErr <- app.Start(ctx) }()
	// startFailed reports a failed Ready phase as a failed start was
	// always reported (the same message and exit status), after the
	// held requests were answered with it and the sockets closed.
	startFailed := func(err error) {
		guard.begin("failed start")
		why := err.Error()
		srv.ReadyFailed(why)
		shCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout.D())
		defer cancel()
		if sessSocks != nil {
			sessSocks.Stop()
		}
		// Gracefully: the held requests get the failure before their
		// connections close. The socket file goes too.
		_ = unixT.Handoff(shCtx)
		removeOwnSocket(cfg.Socket.Path)
		srv.Close()
		stopHTTP()
		_ = app.Close(shCtx)
		removeOwnPID(pidPath)
		runtimedir.Cleanup(cfg)
		failed("%s", why)
	}
	// SXH_PPROF_SOCKET (off by default): the daemon's profiles on a Unix
	// socket only its user can open.
	if path := devprof.PprofSocket(); path != "" {
		if err := devprof.Serve(path); err != nil {
			logger.Warn("profiling socket not served", "err", err)
		} else {
			logger.Info("profiling socket", "path", path)
		}
	}

	// stoppedStarting stops a daemon told to stop during the Ready phase
	// (SIGINT or SIGTERM: Start's context is the signal's) as any stop:
	// the same log and exit status 0, the held requests answered with
	// the stop's "daemon is shutting down" before their connections
	// close. runtime.shutdown and `sxh daemon stop` are requests the
	// Ready phase holds: they stop the daemon once it is done.
	stoppedStarting := func() {
		guard.begin("signal")
		logger.Info("shutting down", "reason", "signal")
		app.Shutdown()
		srv.StoppedStarting()
		shCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout.D())
		defer cancel()
		if sessSocks != nil {
			sessSocks.Stop()
		}
		_ = unixT.Handoff(shCtx)
		removeOwnSocket(cfg.Socket.Path)
		srv.Close()
		if httpT != nil {
			_ = httpT.Stop(shCtx)
		}
		if err := app.Close(shCtx); err != nil {
			logger.Warn("shutdown reported an error", "err", err)
		}
		removeOwnPID(pidPath)
		logger.Info("sxh daemon stopped")
	}

	// The Ready phase. A stop during it cancels it (a stop, not a
	// failed start: application.ErrStartStopped).
	if err := <-readyErr; err != nil {
		if errors.Is(err, application.ErrStartStopped) {
			stoppedStarting()
			return
		}
		startFailed(fmt.Errorf("daemon: %w", err))
	}
	// The socket's folder exists, so `sxh daemon stop` with the same
	// -config/-socket finds this daemon and no other.
	if err := os.WriteFile(pidPath, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		startFailed(fmt.Errorf("pid file: %w", err))
	}
	srv.Ready()
	signalReady(ready)

	logger.Info("sxh daemon started", "version", version.String(), "pid", os.Getpid(),
		"config", config.ResolvePath(*cfgPath), "provider", cfg.Providers.Default)
	if inh != nil {
		inh.Report("ready")
		inh.Close() // closes inherited sockets nobody serves
	}
	if cfg.Unconfigured() {
		logger.Warn(config.UnconfiguredMessage())
	}

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	r := &restarter{app: app, log: logger, cfg: cfg, unix: unixT, socks: sessSocks}

	// The daemon restarts itself when its own settings or its binary
	// change (autorestart.go; SXH_DAEMON_AUTO_RESTART=0 turns it off).
	var auto *autoRestarter
	autoCtx, autoStop := context.WithCancel(ctx)
	defer autoStop()
	if autoOn {
		auto = newAutoRestarter(logger, app, cfg, *cfgPath, func(req restartRequest) bool {
			select {
			case restarts <- req:
				return true
			default:
				return false
			}
		})
		auto.startedFor = restartTarget
		auto.start(startKeys, startSig, exe)
		go auto.run(autoCtx)
	}

	// Stop on SIGINT/SIGTERM or on runtime.shutdown (B17: the RPC used to
	// only flag the daemon, which then kept running).
	// The stop is bounded (guard) from before its first log line.
wait:
	for {
		var req restartRequest
		select {
		case <-ctx.Done():
			guard.begin("signal")
			logger.Info("shutting down", "reason", "signal")
			break wait
		case <-app.ShutdownRequested():
			guard.begin("runtime.shutdown")
			logger.Info("shutting down", "reason", "runtime.shutdown")
			break wait
		case <-hup:
			// SIGHUP has no caller: the new daemon keeps this one's
			// environment.
			req = restartRequest{drain: server.DefaultRestartDrain}
		case req = <-restarts:
		}
		if err := r.handOver(ctx, req); err != nil {
			logger.Error("restart failed; this daemon keeps serving", "err", err)
			if auto != nil && req.target != "" {
				auto.restartFailed(ctx, req.target, err)
			}
			continue
		}
		autoStop()
		handedOver = true
		guard.begin("restart")
		// Running turns are suspended for the successor, which resumes
		// them, and background shells are left running for it to adopt
		// (ARCH-18, ARCH-19).
		app.PrepareHandover()
		break wait
	}

	shCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout.D())
	defer cancel()
	if handedOver {
		// The successor serves the sockets now: close every connection
		// gracefully (clients reconnect to the same paths) and keep the
		// socket, key and registry files.
		_ = unixT.Handoff(shCtx)
		sessSocks.Handoff(shCtx)
		srv.Close()
		if httpT != nil {
			_ = httpT.Stop(shCtx)
		}
	} else {
		srv.Close()
		if httpT != nil {
			_ = httpT.Stop(shCtx)
		}
		_ = unixT.Stop(shCtx)
		if sessSocks != nil {
			sessSocks.Stop()
		}
	}
	if err := app.Close(shCtx); err != nil {
		logger.Warn("shutdown reported an error", "err", err)
	}
	removeOwnPID(pidPath)
	if handedOver {
		logger.Info("sxh daemon handed over", "successor", r.successor)
		return
	}
	logger.Info("sxh daemon stopped")
}

// removeOwnPID deletes the pid file when it still names this process
// (a daemon started on the same socket after this one stopped listening
// may have replaced it).
func removeOwnPID(path string) {
	raw, err := os.ReadFile(path)
	if err == nil && strings.TrimSpace(string(raw)) == strconv.Itoa(os.Getpid()) {
		_ = os.Remove(path)
	}
}

// readyBound is written to the readiness pipe when the sockets answer
// during a two-phase start (PERF-BOOT-11); signalReady's byte follows
// once the Ready phase is done. A client that reads one byte only (an
// older sxh) takes the daemon as started at the first; a newer one
// (internal/tui/daemonlink/autostart.go) waits for the second, so a
// start that fails during the Ready phase is reported as before.
const readyBound = 'b'

// signalBound writes readyBound and keeps the pipe open.
func signalBound(f *os.File) {
	if f != nil {
		_, _ = f.Write([]byte{readyBound})
	}
}

// removeOwnSocket deletes the control socket's file after a failed
// start (the database lock is still held: no other daemon serves it).
func removeOwnSocket(path string) {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(path)
	}
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "sxh-daemon: "+format+"\n", args...)
	devprof.Stop()
	os.Exit(1)
}
