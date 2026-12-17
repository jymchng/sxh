package main

import (
	"log/slog"
	"os"
	"os/signal"
	"runtime/pprof"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/devprof"
)

// stopGrace is how long past shutdown_timeout a stop may take before
// the daemon ends it (stopGuard): the steps of a stop share that budget,
// and a few run after it (the database closes last). `sxh daemon stop`
// waits shutdown_timeout + 10 s for the process to end.
const stopGrace = 5 * time.Second

// stopGuard bounds a stop under way: SIGINT or SIGTERM, runtime.shutdown,
// a handover to the next daemon, a failed start. The graceful sequence
// is bounded by shutdown_timeout (doc.go), but a step that does not
// honour its deadline would otherwise keep the daemon running for good,
// and the signal that began the stop has been taken by then, so a
// second SIGTERM did nothing either. Once a stop has begun, the daemon
// exits, with status 1 and the log "shutdown did not finish" (its
// goroutines' stacks included), when shutdown_timeout + stopGrace pass,
// or at once on a second SIGINT or SIGTERM.
type stopGuard struct {
	log     *slog.Logger
	limit   time.Duration
	pidPath string
	once    sync.Once
	// exit ends the process (os.Exit; tests replace it).
	exit func(code int)
}

func newStopGuard(log *slog.Logger, shutdownTimeout time.Duration, pidPath string) *stopGuard {
	return &stopGuard{log: log, limit: shutdownTimeout + stopGrace, pidPath: pidPath, exit: os.Exit}
}

// begin starts bounding the stop (once; later calls do nothing).
func (g *stopGuard) begin(why string) {
	g.once.Do(func() {
		// Registered now, so the signal that began the stop is not
		// taken for a second one.
		again := make(chan os.Signal, 1)
		signal.Notify(again, syscall.SIGINT, syscall.SIGTERM)
		go func() {
			timer := time.NewTimer(g.limit)
			defer timer.Stop()
			cause := ""
			select {
			case s := <-again:
				cause = "second signal: " + s.String()
			case <-timer.C:
				cause = "timeout"
			}
			g.force(why, cause)
		}()
	})
}

// force ends a stop that did not finish.
func (g *stopGuard) force(why, cause string) {
	var stacks strings.Builder
	_ = pprof.Lookup("goroutine").WriteTo(&stacks, 1)
	g.log.Error("shutdown did not finish; exiting", "reason", why, "cause", cause,
		"limit", g.limit.String(), "goroutines", stacks.String())
	removeOwnPID(g.pidPath)
	devprof.Stop()
	g.exit(1)
}
