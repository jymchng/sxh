package execution

import (
	"context"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/envx"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// PTY is the terminal side of a process started by RunPTY: what a
// client types goes in with Write, a client's window size with Resize.
// Both are safe once the process ended (they report os.ErrClosed).
type PTY struct {
	mu     sync.Mutex
	f      *os.File
	closed bool
}

// Write sends input to the process's terminal.
func (p *PTY) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, os.ErrClosed
	}
	return p.f.Write(b)
}

// Resize sets the terminal size (the process gets SIGWINCH).
func (p *PTY) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("execution: invalid terminal size %dx%d", cols, rows)
	}
	return setWinsize(p.f, cols, rows)
}

func (p *PTY) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		_ = p.f.Close()
	}
}

// nonblocking returns the terminal's master f (which it closes) as a file
// that is read without blocking. pty.Open leaves it blocking, and a read
// that waits under the OutputReader's lock keeps Drain waiting for as long
// as any process stays on the terminal: the run did not end, and a ^C
// reached nobody, since the terminal had lost its session.
func nonblocking(f *os.File) (*os.File, error) {
	defer f.Close()
	fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), f.Name()), nil
}

// setWinsize sizes the terminal; not with f.Fd, which can make the file
// blocking.
func setWinsize(f *os.File, cols, rows int) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	if err := rc.Control(func(fd uintptr) {
		serr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(min(cols, 1000)), Row: uint16(min(rows, 1000))})
	}); err != nil {
		return err
	}
	return serr
}

// ErrNoPTY reports that no pseudo terminal could be opened: the command
// did not start, and the caller may run it without one.
var ErrNoPTY = errors.New("execution: no pseudo terminal")

// PTYOptions configures RunPTY.
type PTYOptions struct {
	Dir        string
	Env        []string // as Options.Env
	ReplaceEnv bool
	// Timeout kills the process group when it elapses (0: none).
	Timeout time.Duration
	// MaxOutputBytes caps the buffered Result.Stdout (default 1 MiB);
	// OnOutput still sees everything.
	MaxOutputBytes int64
	// Grace is the time between SIGTERM and SIGKILL when the run is
	// cancelled (default 2 s).
	Grace time.Duration
	// Cols and Rows size the terminal (default 200x50).
	Cols, Rows int
	// OnOutput receives the terminal output as the process writes it
	// (stdout and stderr are one stream on a terminal). It must not
	// block for long; p must not be retained.
	OnOutput func(p []byte)
	// OnStart is called once with the terminal when the process runs.
	OnStart func(*PTY)
}

// PTYResult is the outcome of RunPTY. Signal names the signal that ended
// the process ("INT"); ExitCode is then 128+signal.
type PTYResult struct {
	Result
	Signal string
}

// RunPTY runs name with args on a pseudo terminal, in its own session
// (the process and its children form one process group with the terminal
// as controlling terminal): a program sees a terminal, what is written
// to the PTY is its input (a 0x03 byte interrupts it, as Ctrl+C does) and
// its output is one stream. On timeout or cancellation the group gets
// SIGTERM and, after the grace period, SIGKILL.
func RunPTY(ctx context.Context, name string, args []string, opts PTYOptions) (PTYResult, error) {
	if opts.Grace <= 0 {
		opts.Grace = 2 * time.Second
	}
	if opts.MaxOutputBytes <= 0 {
		opts.MaxOutputBytes = 1 << 20
	}
	if opts.Cols <= 0 {
		opts.Cols = 200
	}
	if opts.Rows <= 0 {
		opts.Rows = 50
	}
	start := time.Now()
	cmd := exec.Command(name, args...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	if opts.ReplaceEnv {
		cmd.Env = append([]string{}, opts.Env...)
	} else {
		cmd.Env = append(envx.Environ(), opts.Env...)
	}
	f, tty, err := pty.Open()
	if err != nil {
		return PTYResult{}, fmt.Errorf("%w: %v", ErrNoPTY, err)
	}
	if f, err = nonblocking(f); err != nil {
		_ = tty.Close()
		return PTYResult{}, fmt.Errorf("%w: %v", ErrNoPTY, err)
	}
	_ = setWinsize(f, opts.Cols, opts.Rows)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	err = cmd.Start()
	_ = tty.Close()
	if err != nil {
		_ = f.Close()
		return PTYResult{}, fmt.Errorf("execution: start %s on a terminal: %w", name, err)
	}
	grp := GroupOf(cmd.Process.Pid)
	term := &PTY{f: f}
	defer term.close()
	if opts.OnStart != nil {
		opts.OnStart(term)
	}

	var out limitedBuffer
	out.limit = opts.MaxOutputBytes
	// Reads happen under the reader's lock, so what is in the terminal's
	// buffer when the command ended is drained before the terminal is
	// closed, however late the reading goroutine runs.
	var rd OutputReader
	if err := rd.Source(f, func(p []byte) {
		_, _ = out.Write(p)
		if opts.OnOutput != nil {
			opts.OnOutput(p)
		}
	}); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return PTYResult{}, fmt.Errorf("execution: read the terminal: %w", err)
	}
	rd.Start()
	read := make(chan struct{})
	go func() {
		rd.Wait() // EIO: every process left the terminal
		close(read)
	}()

	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var deadline <-chan time.Time
	if opts.Timeout > 0 {
		t := time.NewTimer(opts.Timeout)
		defer t.Stop()
		deadline = t.C
	}
	var waitErr error
	timedOut, cancelled := false, false
	select {
	case waitErr = <-waited:
	case <-ctx.Done():
		cancelled = true
		grp.Terminate(opts.Grace)
		waitErr = <-waited
	case <-deadline:
		timedOut = true
		grp.Terminate(opts.Grace)
		waitErr = <-waited
	}
	// The rest of the output: the read ends when the last process left
	// the terminal; one that stays behind (`sleep 100 &`) does not hold
	// the result.
	select {
	case <-read:
	case <-time.After(300 * time.Millisecond):
		rd.Drain() // what is buffered is the command's output
	}
	term.close()
	<-read

	res := PTYResult{Result: Result{Stdout: out.data(), Duration: time.Since(start), TimedOut: timedOut, Killed: timedOut}}
	var exitErr *exec.ExitError
	switch {
	case errors.As(waitErr, &exitErr):
		res.ExitCode = exitErr.ExitCode()
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			res.ExitCode, res.Signal = 128+int(ws.Signal()), SignalName(ws.Signal())
		}
		waitErr = nil
	case waitErr != nil:
		res.ExitCode = -1
	}
	if cancelled {
		return res, ctx.Err()
	}
	if timedOut {
		waitErr = nil
	}
	return res, waitErr
}
