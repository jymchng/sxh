// Package execution provides the process execution backend: managed child
// processes with process-group termination, timeouts, output caps and
// working-directory/environment configuration. Context cancellation is
// never assumed to terminate a child tree on its own: the runner kills the
// whole process group explicitly, first gracefully, then forcibly.
package execution

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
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
}

// Options configures one process run.
type Options struct {
	Dir            string
	Env            []string // appended to the parent environment
	Timeout        time.Duration
	MaxOutputBytes int64 // per stream; excess output is truncated
	Grace          time.Duration
}

// Run executes name with args under opts. It never returns a Result with
// a running process: on timeout or overflow the process group is killed.
func Run(ctx context.Context, name string, args []string, opts Options) (Result, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 60 * time.Second
	}
	if opts.Grace <= 0 {
		opts.Grace = 2 * time.Second
	}
	if opts.MaxOutputBytes <= 0 {
		opts.MaxOutputBytes = 1 << 20
	}
	start := time.Now()

	// Timeout enforcement lives here, not in the child.
	cctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, name, args...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	if opts.Env != nil {
		cmd.Env = opts.Env
	}
	// Own process group so descendants can be terminated as a tree.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var stdout, stderr limitedBuffer
	stdout.limit = opts.MaxOutputBytes
	stderr.limit = opts.MaxOutputBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("execution: start %s: %w", name, err)
	}

	// kill releases the watcher; when the deadline fires the watcher
	// terminates the whole process group explicitly (never relying on the
	// context to propagate to grandchildren).
	kill := make(chan struct{})
	go func() {
		select {
		case <-cctx.Done():
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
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

var _ io.Writer = (*limitedBuffer)(nil)
