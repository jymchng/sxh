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

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/fsperm"
	"github.com/sxh-io/sxh/internal/lockfile"
	_ "github.com/sxh-io/sxh/internal/modules/all"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/plugins/plugincli"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/version"
)

func main() {
	// `sxh plugin …` runs here: validation reads plugins with the
	// daemon's extension loaders (see internal/plugins/plugincli).
	if len(os.Args) > 1 && os.Args[1] == "plugin" {
		os.Exit(plugincli.Run(os.Args[2:], os.Stdout, os.Stderr))
	}
	cfgPath := flag.String("config", "", "configuration file (JSON); default: $SXH_CONFIG, then $XDG_CONFIG_HOME/sxh/config.json")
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
		fatal("config: %v", err)
	}
	logger, err := observability.NewLogger(cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		fatal("logger: %v", err)
	}
	if *logLevel != "" {
		if logger, err = observability.NewLogger(*logLevel, cfg.Log.Format); err != nil {
			fatal("logger: %v", err)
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
		fatal("runtime directory: %v", err)
	}
	defer runtimedir.Cleanup(cfg)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// B17: single instance per database. The lock is taken before the
	// application starts, because startup recovery interrupts every turn
	// that was running — a second daemon must never do that to a live one.
	if err := fsperm.MkdirAll(filepath.Dir(cfg.Database.Path)); err != nil {
		fatal("data dir: %v", err)
	}
	lock, err := lockfile.Acquire(cfg.Database.Path + ".lock")
	if err != nil {
		if errors.Is(err, lockfile.ErrLocked) {
			fatal("another sxh-daemon is already running on %s (%v)", cfg.Database.Path, err)
		}
		fatal("lock: %v", err)
	}
	defer func() { _ = lock.Release() }()

	app, err := application.New(ctx, cfg, logger)
	if err != nil {
		fatal("daemon: %v", err)
	}

	srv := server.New(app, cfg)
	unixT := server.NewUnixTransport(srv, cfg.Socket.Path)
	if err := unixT.Start(); err != nil {
		app.Close(context.Background())
		fatal("unix transport: %v", err)
	}
	// The pid file sits beside the socket (config.PIDPath), whose folder
	// now exists, so `sxh daemon stop` with the same -config/-socket
	// finds this daemon and no other.
	pidPath := config.PIDPath(cfg.Socket.Path)
	if err := os.WriteFile(pidPath, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		_ = unixT.Stop(context.Background())
		app.Close(context.Background())
		fatal("pid file: %v", err)
	}
	logger.Info("sxh daemon listening", "socket", cfg.Socket.Path)
	// One socket per open session beside the control socket (feature
	// session_sockets; docs/cc-parity/session-sockets.md).
	var sessSocks *server.SessionSockets
	if !cfg.Socket.NoSessionSockets {
		sessSocks, err = srv.EnableSessionSockets(server.SessionSocketOptions{
			RuntimeDir:  filepath.Dir(cfg.Socket.Path),
			Resolve:     runtimedir.Options{DataDir: cfg.DataDir},
			RegistryDir: filepath.Join(cfg.DataDir, "sessions"),
		})
		if err != nil {
			logger.Warn("session sockets are off: "+err.Error(), "next", "every client uses the control socket")
		} else {
			logger.Info("session sockets enabled", "dir", sessSocks.Dir())
		}
	}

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
			fatal("http transport: %v", err)
		}
		logger.Info("http transport listening", "addr", httpT.Addr(), "token_file", httpT.TokenFile())
	}

	logger.Info("sxh daemon started", "version", version.String(), "pid", os.Getpid(),
		"config", config.ResolvePath(*cfgPath), "provider", cfg.Providers.Default)
	if cfg.Unconfigured() {
		logger.Warn(config.UnconfiguredMessage())
	}

	// Stop on SIGINT/SIGTERM or on runtime.shutdown (B17: the RPC used to
	// only flag the daemon, which then kept running).
	select {
	case <-ctx.Done():
		logger.Info("shutting down", "reason", "signal")
	case <-app.ShutdownRequested():
		logger.Info("shutting down", "reason", "runtime.shutdown")
	}

	srv.Close()
	shCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout.D())
	defer cancel()
	if httpT != nil {
		_ = httpT.Stop(shCtx)
	}
	_ = unixT.Stop(shCtx)
	if sessSocks != nil {
		sessSocks.Stop()
	}
	if err := app.Close(shCtx); err != nil {
		logger.Warn("shutdown reported an error", "err", err)
	}
	removeOwnPID(pidPath)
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
