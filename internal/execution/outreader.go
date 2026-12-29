package execution

import (
	"errors"
	"os"
	"sync"
	"syscall"
)

// OutputReader reads the output of a child process from pipes (or a
// pseudo terminal) so that the output can be cut at an instant without
// losing what was written before it: every read happens under one lock,
// so Stop, which drains what is buffered and then drops the rest, splits
// the output exactly at the moment it takes the lock. What a child wrote
// before Stop is delivered even when it was still in the pipe; what it
// writes after is read and dropped (the child is never blocked).
//
// Claude Code 2.1.337 makes a stopped command's result when the stop
// begins, from the output file the command writes directly: output
// written before the SIGTERM is in the result, a trap's output after it
// is not. OutputReader gives sxh's pipes the same cut.
type OutputReader struct {
	mu      sync.Mutex
	stopped bool
	srcs    []*outputSource
	wg      sync.WaitGroup
}

type outputSource struct {
	f     *os.File
	rc    syscall.RawConn
	child *os.File // the write end for the child (nil for a terminal)
	fn    func([]byte)
	buf   []byte
}

// Pipe makes a pipe whose output goes to fn (called under the reader's
// lock, in order) and returns the write end to give the child. Call
// Start once the child started.
func (o *OutputReader) Pipe(fn func([]byte)) (*os.File, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	if err := o.add(r, w, fn); err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	return w, nil
}

// Source reads f (a pseudo terminal's master, say) into fn. The reader
// does not close f.
func (o *OutputReader) Source(f *os.File, fn func([]byte)) error { return o.add(f, nil, fn) }

func (o *OutputReader) add(r, w *os.File, fn func([]byte)) error {
	rc, err := r.SyscallConn()
	if err != nil {
		return err
	}
	o.srcs = append(o.srcs, &outputSource{f: r, rc: rc, child: w, fn: fn, buf: make([]byte, 32<<10)})
	return nil
}

// Start closes the child's ends of the pipes (the child has its own
// copies) and starts reading.
func (o *OutputReader) Start() {
	for _, s := range o.srcs {
		if s.child != nil {
			_ = s.child.Close()
			s.child = nil
		}
		o.wg.Add(1)
		go o.read(s)
	}
}

// Abort closes the child's ends of pipes that were never started (the
// child failed to start) and the read ends.
func (o *OutputReader) Abort() {
	for _, s := range o.srcs {
		if s.child != nil {
			_ = s.child.Close()
		}
		_ = s.f.Close()
	}
}

// read delivers a source's output until its end (EOF, or EIO on a
// terminal every process left).
func (o *OutputReader) read(s *outputSource) {
	defer o.wg.Done()
	done := false
	for !done {
		err := s.rc.Read(func(fd uintptr) bool {
			o.mu.Lock()
			defer o.mu.Unlock()
			n, err := o.readOnce(s, fd)
			if errors.Is(err, syscall.EAGAIN) {
				return false // wait until readable
			}
			if n <= 0 {
				done = true
			}
			return true
		})
		if err != nil {
			done = true // closed
		}
	}
}

// readOnce reads one chunk of s; mu is held.
func (o *OutputReader) readOnce(s *outputSource, fd uintptr) (int, error) {
	n, err := syscall.Read(int(fd), s.buf)
	if errors.Is(err, syscall.EINTR) {
		return 1, nil // try again
	}
	if n > 0 && !o.stopped {
		s.fn(s.buf[:n])
	}
	return n, err
}

// Stop delivers what is buffered in the pipes now and drops everything
// read after it.
func (o *OutputReader) Stop() {
	o.Drain()
	o.mu.Lock()
	o.stopped = true
	o.mu.Unlock()
}

// Drain delivers what is buffered in the pipes now (unless stopped).
func (o *OutputReader) Drain() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, s := range o.srcs {
		_ = s.rc.Control(func(fd uintptr) {
			for {
				n, err := o.readOnce(s, fd)
				if n <= 0 || (err != nil && !errors.Is(err, syscall.EINTR)) {
					return
				}
			}
		})
	}
}

// End makes the output end with the process itself: what is in the
// pipes now is delivered, what descendants that still hold them write
// later is read and dropped, and the read ends are closed once every
// writer closed its own, so that such a descendant is neither blocked
// nor ended by a closed pipe. It returns at once.
//
// Claude Code 2.1.358 gives a command its output file directly and
// makes the result when the shell exits: a job the shell leaves running
// (`sh -c ls &`, `time sleep 0.1 &`) adds nothing to the result and
// keeps writing to the file (live, parity runs oddbg5 and oddbg7).
func (o *OutputReader) End() {
	o.Stop()
	go func() {
		o.Wait()
		o.Close()
	}()
}

// Wait waits until every source ended.
func (o *OutputReader) Wait() { o.wg.Wait() }

// Close closes the read ends; reading ends.
func (o *OutputReader) Close() {
	for _, s := range o.srcs {
		_ = s.f.Close()
	}
}
