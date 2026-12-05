package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/lockfile"
	"github.com/sxh-io/sxh/internal/server"
)

// restarter restarts the daemon in place (SIGHUP, runtime.restart,
// `sxh daemon restart`): it starts the next daemon process with every
// listening socket (internal/server/handover.go), so the control socket
// and the session sockets never disappear and no client is refused.
type restarter struct {
	app       *application.Services
	log       *slog.Logger
	cfg       *config.Config
	unix      *server.UnixTransport
	socks     *server.SessionSockets
	successor int
}

// armWait bounds how long the successor may take to load its
// configuration and report that it is ready to take over.
const armWait = 30 * time.Second

// handOver waits (up to drain) for running turns to finish, then starts
// the successor and waits until it is armed. nil means this daemon must
// now stop serving and exit; an error means the restart did not happen
// and this daemon keeps serving.
func (r *restarter) handOver(ctx context.Context, drain time.Duration) error {
	bin, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot find this daemon's binary: %w", err)
	}
	r.log.Info("restart requested", "binary", bin, "drain", drain.String())
	r.waitIdle(ctx, drain)
	ctl, err := r.unix.ListenerFile()
	if err != nil {
		return err
	}
	defer ctl.Close()
	socks, err := r.socks.Freeze()
	if err != nil {
		return err
	}
	defer func() {
		for _, h := range socks {
			_ = h.File.Close()
		}
	}()
	succ, err := server.StartSuccessor(server.SuccessorSpec{
		Binary: bin, Args: os.Args[1:], Env: os.Environ(),
		Stdout: os.Stdout, Stderr: os.Stderr,
		Control: ctl, ControlPath: r.unix.Path(), Sessions: socks,
	})
	if err != nil {
		r.socks.Thaw()
		return fmt.Errorf("start the new daemon: %w", err)
	}
	if err := succ.WaitArmed(ctx, armWait); err != nil {
		r.socks.Thaw()
		return err
	}
	r.successor = succ.PID()
	r.log.Info("handing over to the new daemon", "pid", succ.PID(), "session_sockets", len(socks))
	return nil
}

// waitIdle waits until no session runs a turn, or drain has passed: a
// turn still running when the daemon hands over is suspended and the
// successor resumes it from its transcript (ARCH-18).
func (r *restarter) waitIdle(ctx context.Context, drain time.Duration) {
	deadline := time.Now().Add(drain)
	for {
		qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		active, err := r.app.SessionList(qctx, []string{"ACTIVE"}, 1)
		cancel()
		if err != nil || len(active) == 0 {
			return
		}
		if !time.Now().Before(deadline) {
			r.log.Warn("restart: turns still running are suspended; the new daemon resumes them", "session_id", active[0].ID)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// acquireWhenFree takes the database lock, waiting up to limit for the
// predecessor to release it.
func acquireWhenFree(ctx context.Context, path string, limit time.Duration) (*lockfile.Lock, error) {
	deadline := time.Now().Add(limit)
	for {
		l, err := lockfile.Acquire(path)
		if err == nil || !errors.Is(err, lockfile.ErrLocked) || !time.Now().Before(deadline) {
			return l, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
