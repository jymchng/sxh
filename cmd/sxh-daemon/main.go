package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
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
	_ "github.com/sxh-io/sxh/internal/modules/all"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/plugins/plugincli"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/version"
)

func main() {
	// The process shim: this binary supervising one shell command so it
	// outlives the daemon (internal/procs/shim.go).
	if procs.IsShim(os.Args) {
		os.Exit(procs.RunShim(os.Args[2:]))
	}
	// `sxh plugin …` runs here: validation reads plugins with the
	// daemon's extension loaders (see internal/plugins/plugincli).
	if len(os.Args) > 1 && os.Args[1] == "plugin" {
		os.Exit(plugincli.Run(os.Args[2:], os.Stdout, os.Stderr))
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

	// The files of versions before the ~/.sxh directory move into it
	// before anything reads them (internal/sxhhome/migrate.go).
	userMove, userMoveErr := sxhhome.AutoMigrateUser()
	var held *sxhhome.ErrSourceBuild
	if errors.As(userMoveErr, &held) {
		// A source build moves nothing on its own, and does not start
		// beside the files it left (sxhhome.Build).
		failed("%v", userMoveErr)
	}

	// Network variables in the settings files' "env" objects (Claude
	// Code's ~/.claude/settings.json included) become the daemon's own
	// environment before the configuration reads it, as Claude Code
	// applies its settings' env at start-up (docs/cc-parity/networking.md).
	envApplied, envWarnings := netx.ApplySettingsEnv(settings.EnvSources(), os.Setenv)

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
	logger, err := observability.NewLogger(cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		failed("logger: %v", err)
	}
	if *logLevel != "" {
		if logger, err = observability.NewLogger(*logLevel, cfg.Log.Format); err != nil {
			failed("logger: %v", err)
		}
	}
	for _, line := range userMove.Lines() {
		logger.Info("sxh home: " + line)
	}
	if userMoveErr != nil {
		logger.Warn("sxh home: moving the files of earlier versions: " + userMoveErr.Error())
	}
	// The data directory of earlier versions moves too, unless this
	// daemon was given its own paths. A daemon of an earlier version
	// that still runs on it is stopped first: its sessions are in the
	// database and continue here.
	if inh == nil && cfg.Database.Path == filepath.Join(cfg.DataDir, "sxh.db") {
		if err := migrateDataDir(cfg, logger); err != nil {
			failed("%v", err)
		}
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
	app, err := application.New(ctx, cfg, logger)
	if err != nil {
		failed("daemon: %v", err)
	}

	srv := server.New(app, cfg)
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

	unixT := server.NewUnixTransport(srv, cfg.Socket.Path)
	if ln := inh.Control(cfg.Socket.Path); ln != nil {
		err = unixT.StartListener(ln)
	} else {
		err = unixT.Start()
	}
	if err != nil {
		if sessSocks != nil {
			sessSocks.Stop()
		}
		app.Close(context.Background())
		failed("unix transport: %v", err)
	}
	// The pid file sits beside the socket (config.PIDPath), whose folder
	// now exists, so `sxh daemon stop` with the same -config/-socket
	// finds this daemon and no other.
	pidPath := config.PIDPath(cfg.Socket.Path)
	if err := os.WriteFile(pidPath, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		_ = unixT.Stop(context.Background())
		app.Close(context.Background())
		failed("pid file: %v", err)
	}
	logger.Info("sxh daemon listening", "socket", cfg.Socket.Path)

	var httpT *server.HTTPTransport
	if cfg.HTTP.Enabled {
		// The transport refuses to start when the listen address and the
		// authentication settings do not fit (see docs/protocol/transport.md).
		httpT, err = server.NewHTTPTransport(srv, cfg.HTTP.Listen)
		if err == nil {
			err = httpT.Start()
		}
		if err != nil {
			_ = unixT.Stop(context.Background())
			_ = os.Remove(pidPath)
			app.Close(context.Background())
			failed("http transport: %v", err)
		}
		logger.Info("http transport listening", "addr", httpT.Addr(), "token_file", httpT.TokenFile())
	}

	logger.Info("sxh daemon started", "version", version.String(), "pid", os.Getpid(),
		"config", config.ResolvePath(*cfgPath), "provider", cfg.Providers.Default)
	if inh != nil {
		inh.Report("ready")
		inh.Close() // closes inherited sockets nobody serves
	}
	if cfg.Unconfigured() {
		logger.Warn(config.UnconfiguredMessage())
	}

	// SIGHUP and runtime.restart restart the daemon in place, keeping
	// its sockets (restart.go).
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	restarts := make(chan time.Duration, 1)
	srv.SetRestartHandler(func(drain time.Duration) error {
		select {
		case restarts <- drain:
			return nil
		default:
			return errors.New("a restart is already under way")
		}
	})
	r := &restarter{app: app, log: logger, cfg: cfg, unix: unixT, socks: sessSocks}

	// Stop on SIGINT/SIGTERM or on runtime.shutdown (B17: the RPC used to
	// only flag the daemon, which then kept running).
wait:
	for {
		var drain time.Duration
		select {
		case <-ctx.Done():
			logger.Info("shutting down", "reason", "signal")
			break wait
		case <-app.ShutdownRequested():
			logger.Info("shutting down", "reason", "runtime.shutdown")
			break wait
		case <-hup:
			drain = server.DefaultRestartDrain
		case drain = <-restarts:
		}
		if err := r.handOver(ctx, drain); err != nil {
			logger.Error("restart failed; this daemon keeps serving", "err", err)
			continue
		}
		handedOver = true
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

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "sxh-daemon: "+format+"\n", args...)
	os.Exit(1)
}

// migrateDataDir moves the data directory of versions before ~/.sxh
// (~/.local/share/sxh) into the data directory, when that is the
// default one. A daemon of an earlier version still running on the old
// directory is asked to stop (SIGTERM, a graceful shutdown) and waited
// for; when it does not stop, starting fails and nothing is moved.
func migrateDataDir(cfg *config.Config, logger interface {
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
}) error {
	deadline := time.Now().Add(cfg.ShutdownTimeout.D() + 15*time.Second)
	signalled := false
	for {
		rep, err := sxhhome.AutoMigrateData(cfg.DataDir)
		for _, line := range rep.Lines() {
			logger.Info("sxh home: " + line)
		}
		var running *sxhhome.ErrLegacyDaemon
		if !errors.As(err, &running) {
			var held *sxhhome.ErrSourceBuild
			if errors.As(err, &held) {
				return err
			}
			if err != nil {
				return fmt.Errorf("moving %s into %s: %w", sxhhome.DefaultLegacy().DataDir, cfg.DataDir, err)
			}
			return nil
		}
		if running.PID <= 0 || running.PID == os.Getpid() || time.Now().After(deadline) {
			return fmt.Errorf("%w: stop it, then start sxh again (its data moves into %s)", err, cfg.DataDir)
		}
		if !signalled {
			logger.Warn("stopping the sxh-daemon of an earlier version so its data can move", "pid", running.PID, "dir", running.Dir)
			if p, perr := os.FindProcess(running.PID); perr == nil {
				_ = p.Signal(syscall.SIGTERM)
			}
			signalled = true
		}
		time.Sleep(200 * time.Millisecond)
	}
}
