// Command sxhd runs the sxh daemon: control plane, actors, workers and
// the public protocol transports. It shuts down gracefully on SIGINT and
// SIGTERM.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/version"
)

func main() {
	cfgPath := flag.String("config", "", "configuration file (JSON)")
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

	cfg, err := config.Load(*cfgPath, func(c *config.Config) {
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	app, err := application.New(ctx, cfg, logger)
	if err != nil {
		fatal("daemon: %v", err)
	}

	pidPath := filepath.Join(cfg.DataDir, "sxh.pid")
	if err := os.WriteFile(pidPath, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o644); err != nil {
		app.Close(context.Background())
		fatal("pid file: %v", err)
	}

	srv := server.New(app, cfg)
	unixT := server.NewUnixTransport(srv, cfg.Socket.Path)
	if err := unixT.Start(); err != nil {
		_ = os.Remove(pidPath)
		app.Close(context.Background())
		fatal("unix transport: %v", err)
	}
	logger.Info("sxh daemon listening", "socket", cfg.Socket.Path)

	var httpT *server.HTTPTransport
	if cfg.HTTP.Enabled {
		httpT = server.NewHTTPTransport(srv, cfg.HTTP.Listen)
		if err := httpT.Start(); err != nil {
			_ = unixT.Stop(context.Background())
			_ = os.Remove(pidPath)
			app.Close(context.Background())
			fatal("http transport: %v", err)
		}
		logger.Info("http transport listening", "addr", httpT.Addr())
	}

	logger.Info("sxh daemon started", "version", version.String(), "pid", os.Getpid())

	<-ctx.Done()
	logger.Info("shutting down")

	srv.Close()
	shCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout.D())
	defer cancel()
	if httpT != nil {
		_ = httpT.Stop(shCtx)
	}
	_ = unixT.Stop(shCtx)
	if err := app.Close(shCtx); err != nil {
		logger.Warn("shutdown reported an error", "err", err)
	}
	_ = os.Remove(pidPath)
	logger.Info("sxh daemon stopped")
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "sxhd: "+format+"\n", args...)
	os.Exit(1)
}
