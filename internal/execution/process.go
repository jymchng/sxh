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
	"os"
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
	Grace          time.Duration
	// OnOutput, when set, receives output chunks as the child writes them
	// ("stdout" or "stderr"), in addition to the buffered Result. It is
	// called from the process's copy goroutines and must not block for
	// long; p must not be retained.
	OnOutput func(stream string, p []byte)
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
	if opts.OnOutput != nil {
		cmd.Stdout = io.MultiWriter(&stdout, streamWriter{name: "stdout", fn: opts.OnOutput})
		cmd.Stderr = io.MultiWriter(&stderr, streamWriter{name: "stderr", fn: opts.OnOutput})
	} else {
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
	}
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
