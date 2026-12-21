package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/lockfile"
	"github.com/sxh-io/sxh/internal/procwrap"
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

// restartRequest is one restart: runtime.restart's drain and the
// credential variables its caller sent (none for SIGHUP).
type restartRequest struct {
	drain time.Duration
	env   map[string]string
	// reason and target describe an automatic restart (autorestart.go):
	// target goes to the successor as envRestartTarget.
	reason, target string
}

// armWait bounds how long the successor may take to load its
// configuration and report that it is ready to take over.
const armWait = 30 * time.Second

// handOver waits (up to drain) for running turns to finish, then starts
// the successor and waits until it is armed. nil means this daemon must
// now stop serving and exit; an error means the restart did not happen
// and this daemon keeps serving.
//
// env sets credential variables for the successor (runtime.restart's
// env, filtered by the server); every other variable is this daemon's.
// Their names, never their values, are logged and passed on in the
// handover manifest.
func (r *restarter) handOver(ctx context.Context, req restartRequest) error {
	drain, env := req.drain, req.env
	bin, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot find this daemon's binary: %w", err)
	}
	// The successor starts under the corporate launcher when one is
	// configured; a launcher that cannot be used refuses the restart and
	// this daemon keeps serving.
	argv, err := successorArgv(bin, os.Args[1:])
	if err != nil {
		return err
	}
	carried := r.app.CarriedKeyEnv()
	for n := range env {
		carried = append(carried, n)
	}
	slices.Sort(carried)
	carried = slices.Compact(carried)
	r.log.Info("restart requested", "binary", bin, "drain", drain.String(), "carried_env", envNames(env), "reason", req.reason)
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
	succEnv := server.MergeEnv(os.Environ(), env)
	if req.target != "" {
		// Not a credential: not in CarriedEnv. The successor removes it
		// from its environment at start (takeRestartTarget).
		succEnv = append(succEnv, envRestartTarget+"="+req.target)
	}
	succ, err := server.StartSuccessor(server.SuccessorSpec{
		Binary: argv[0], Args: argv[1:], Env: succEnv, CarriedEnv: carried,
		// The sessions' launching-shell keys, taken after waitIdle; they go
		// over the successor's manifest pipe only, never env, args or disk.
		SessionKeys: r.app.ExportSessionKeys(),
		Stdout:      os.Stdout, Stderr: os.Stderr,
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

// envNames lists the names of env, sorted (for the log).
func envNames(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for n := range env {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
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

// successorArgv is the command line of the daemon that takes over: this
// daemon's own, under the corporate launcher when one is configured
// (processWrapper, CLAUDE_CODE_PROCESS_WRAPPER; owner decision OWN-040).
func successorArgv(bin string, args []string) ([]string, error) {
	return procwrap.Wrap(append([]string{bin}, args...), procwrap.ForRestart)
}
