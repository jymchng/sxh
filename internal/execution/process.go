package execution

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Result reports the outcome of one process run.
type Result struct {
	ExitCode int
	Stdout   []byte
	Stderr   []byte
	Duration time.Duration
	TimedOut bool
	Killed   bool // terminated by the supervisor (grace period elapsed)
	// Signal is the number of the signal that ended the process (0 when
	// it exited on its own). ExitCode is then -1; a caller that reports
	// the shell convention uses 128+Signal.
	Signal int
}

// Options configures one process run.
type Options struct {
	Dir string
	// Env entries are appended to the parent (daemon) environment; a
	// later entry overrides an earlier one with the same key. Set
	// ReplaceEnv to run with exactly Env instead.
	Env        []string
	ReplaceEnv bool
	Timeout    time.Duration
	// MaxOutputBytes caps the buffered Result per stream; excess output is
	// truncated (OnOutput still sees everything).
	MaxOutputBytes int64
	// Grace is the time between SIGTERM and SIGKILL when the timeout or
	// the caller's context ends the run (default DefaultGrace).
	Grace time.Duration
	// MergeOutput sends the child's stdout and stderr down one pipe, so
	// the output keeps the order the child wrote it in (Claude Code's
	// Bash tool writes both to one file). Result.Stdout then holds all
	// of it, Result.Stderr nothing, and OnOutput sees only "stdout".
	MergeOutput bool
	// OnOutput, when set, receives output chunks as the child writes them
	// ("stdout" or "stderr"), in addition to the buffered Result. It is
	// called from the process's copy goroutines and must not block for
	// long; p must not be retained.
	OnOutput func(stream string, p []byte)
}

// DefaultGrace is the time between SIGTERM and SIGKILL when a run is
// stopped: Claude Code 2.1.337's 1.5 seconds for a Bash command.
const DefaultGrace = 1500 * time.Millisecond

// TimeoutExitCode is the exit code of a run stopped at its timeout, as
// Claude Code 2.1.337 reports it whatever the command did with the
// SIGTERM: 143.
const TimeoutExitCode = 143

// Run executes name with args under opts. When the timeout or the
// caller's context ends the run, the process group gets SIGTERM and,
// after the grace period, SIGKILL.
func Run(ctx context.Context, name string, args []string, opts Options) (Result, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 60 * time.Second
	}
	if opts.Grace <= 0 {
		opts.Grace = DefaultGrace
	}
	if opts.MaxOutputBytes <= 0 {
		opts.MaxOutputBytes = 1 << 20
	}
	start := time.Now()

	// Timeout enforcement lives here, not in the child.
	cctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	// No exec.CommandContext: its cancellation would SIGKILL the leader
	// at once, with no SIGTERM first.
	cmd := exec.Command(name, args...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	// B8: the child inherits the daemon environment (HOME, PATH, ...)
	// plus opts.Env; exec.Cmd keeps the last value of duplicate keys.
	if opts.ReplaceEnv {
		cmd.Env = append([]string{}, opts.Env...)
	} else {
		cmd.Env = append(os.Environ(), opts.Env...)
	}
	// Own process group so descendants can be terminated as a tree.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var stdout, stderr limitedBuffer
	stdout.limit = opts.MaxOutputBytes
	stderr.limit = opts.MaxOutputBytes
	// The output is taken up to the moment the run is stopped: what the
	// command writes once it got SIGTERM is not part of the result (nor
	// of OnOutput), as in Claude Code 2.1.337, whose result is made when
	// the stop begins.
	g := &outputGate{}
	outW := io.Writer(&stdout)
	errW := io.Writer(&stderr)
	if opts.OnOutput != nil {
		outW = io.MultiWriter(&stdout, streamWriter{name: "stdout", fn: opts.OnOutput})
		errW = io.MultiWriter(&stderr, streamWriter{name: "stderr", fn: opts.OnOutput})
	}
	if opts.MergeOutput {
		// One writer for both: exec.Cmd gives the child one pipe.
		w := &gatedWriter{g: g, w: outW}
		cmd.Stdout, cmd.Stderr = w, w
	} else {
		cmd.Stdout, cmd.Stderr = &gatedWriter{g: g, w: outW}, &gatedWriter{g: g, w: errW}
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("execution: start %s: %w", name, err)
	}

	// kill releases the watcher; when the deadline fires the watcher
	// terminates the whole process group explicitly (never relying on the
	// context to propagate to grandchildren): SIGTERM, then SIGKILL to
	// what is left of the group after the grace period.
	kill := make(chan struct{})
	go func() {
		select {
		case <-cctx.Done():
			g.stop()
			TerminateGroup(cmd.Process.Pid, opts.Grace)
		case <-kill:
		}
	}()

	waitErr := cmd.Wait()
	close(kill)

	res := Result{
		Stdout:   stdout.data(),
		Stderr:   stderr.data(),
		Duration: time.Since(start),
	}
	if exitErr, ok := waitErr.(*exec.ExitError); ok {
		res.ExitCode = exitErr.ExitCode()
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			res.Signal = int(ws.Signal())
		}
		waitErr = nil // a nonzero exit is a result, not a transport error
	} else if waitErr != nil {
		res.ExitCode = -1
	}
	if ctx.Err() != nil {
		// The caller cancelled: surface the cancellation as an error.
		return res, ctx.Err()
	}
	if cctx.Err() != nil {
		// Our own timeout fired and the process tree was killed.
		res.TimedOut = true
		res.Killed = true
		waitErr = nil
	}
	return res, waitErr
}

// RunShell runs a shell one-liner.
func RunShell(ctx context.Context, script string, opts Options) (Result, error) {
	return Run(ctx, "/bin/sh", []string{"-c", script}, opts)
}

// outputGate stops the capture of a run's output when the run is
// stopped.
type outputGate struct {
	mu      sync.Mutex
	stopped bool
}

func (g *outputGate) stop() {
	g.mu.Lock()
	g.stopped = true
	g.mu.Unlock()
}

// gatedWriter writes to w until its gate is stopped, then drops the
// output (the child is not blocked).
type gatedWriter struct {
	g *outputGate
	w io.Writer
}

func (w *gatedWriter) Write(p []byte) (int, error) {
	w.g.mu.Lock()
	defer w.g.mu.Unlock()
	if !w.g.stopped {
		_, _ = w.w.Write(p)
	}
	return len(p), nil
}

// limitedBuffer caps accumulated output; excess bytes are dropped.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int64
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	room := l.limit - int64(l.buf.Len())
	if room <= 0 {
		return len(p), nil // swallow silently; truncation is visible in size
	}
	if int64(len(p)) > room {
		l.buf.Write(p[:room])
		return len(p), nil
	}
	l.buf.Write(p)
	return len(p), nil
}

func (l *limitedBuffer) data() []byte { return l.buf.Bytes() }

// streamWriter forwards child output to Options.OnOutput.
type streamWriter struct {
	name string
	fn   func(stream string, p []byte)
}

func (w streamWriter) Write(p []byte) (int, error) {
	w.fn(w.name, p)
	return len(p), nil
}

var _ io.Writer = (*limitedBuffer)(nil)
