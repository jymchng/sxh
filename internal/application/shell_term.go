package application

// The terminal of a shell job (session.shell {async}): Claude Code's
// agents view runs a `!` job on a pseudo terminal, opens its raw output
// with Enter (the keys typed there go to the job, Ctrl+C interrupts it)
// and writes a reply to it. sxh-daemon runs an async command the same
// way and serves the terminal with session.shell_output (the output so
// far, then what follows) and session.shell_input (input and the window
// size); docs/protocol/workspace.md "Shell jobs".
//
// The output is kept in memory: the last shellRingMax bytes while the
// command runs and for shellOutputKeep after it ended (Claude Code: a
// 256 KiB ring, dropped five minutes after the job settled); a stopped
// job's output goes at once, as there.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/execution"
)

// shellRingMax bounds the kept output of a shell job (bytes).
const shellRingMax = 256 << 10

// shellOutputKeep is how long the output of an ended shell job stays
// readable (a variable for tests).
var shellOutputKeep = 5 * time.Minute

// maxShellOutputWait bounds session.shell_output's wait for new output.
const maxShellOutputWait = 10 * time.Second

// jobTerm is the terminal of one shell job: its output ring, and the
// pseudo terminal while the command runs.
type jobTerm struct {
	mu      sync.Mutex
	shellID string
	ring    []byte
	start   int64 // offset of ring[0] in the whole output
	state   string
	code    int
	signal  string
	term    *execution.PTY
	changed chan struct{} // closed and replaced on every write and at the end
}

func newJobTerm(shellID string) *jobTerm {
	return &jobTerm{shellID: shellID, state: ShellJobRunning, changed: make(chan struct{})}
}

func (t *jobTerm) wake() {
	close(t.changed)
	t.changed = make(chan struct{})
}

func (t *jobTerm) write(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ring = append(t.ring, p...)
	// Trimmed in steps, as Claude Code's ring: above 1.25 times the
	// bound, down to the bound.
	if len(t.ring) > shellRingMax+shellRingMax/4 {
		drop := len(t.ring) - shellRingMax
		t.start += int64(drop)
		t.ring = append([]byte(nil), t.ring[drop:]...)
	}
	t.wake()
}

func (t *jobTerm) setTerm(p *execution.PTY) {
	t.mu.Lock()
	t.term = p
	t.mu.Unlock()
}

func (t *jobTerm) end(state string, code int, signal string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state, t.code, t.signal, t.term = state, code, signal, nil
	t.wake()
}

// ShellOutput is a part of a shell job's terminal output.
type ShellOutput struct {
	ShellID string
	// State is the job's state (ShellJobRunning, ...); ExitCode and
	// Signal are set once it ended.
	State    string
	ExitCode int
	Signal   string
	// Data is the output from Offset on; Next is the offset to ask for
	// next. Offset is past the asked offset when older output left the
	// ring: the reader starts its screen again from Data.
	Data   []byte
	Offset int64
	Next   int64
}

// ShellOutputOptions configures SessionShellOutput.
type ShellOutputOptions struct {
	SessionID string
	ShellID   string // "" = the session's latest job
	Offset    int64
	// Wait: when nothing follows Offset and the job runs, wait this long
	// for output or for its end (at most maxShellOutputWait).
	Wait time.Duration
}

// ErrShellOutputGone reports a shell job whose output is not kept (it was
// stopped, ended more than shellOutputKeep ago, or ran in an earlier
// daemon): Claude Code's "Output no longer available".
var ErrShellOutputGone = fmt.Errorf("%w: the output of this shell command is no longer available", ErrNotFound)

// termOf returns the kept terminal of the session's job.
func (m *workspaceModule) termOf(sessionID, shellID string) *jobTerm {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.terms[sessionID]
	if t == nil || (shellID != "" && t.shellID != shellID) {
		return nil
	}
	return t
}

// termStart keeps the terminal of a job that starts (replacing the
// session's earlier one).
func (m *workspaceModule) termStart(sessionID, shellID string) *jobTerm {
	t := newJobTerm(shellID)
	m.mu.Lock()
	if m.terms == nil {
		m.terms = map[string]*jobTerm{}
	}
	m.terms[sessionID] = t
	m.mu.Unlock()
	return t
}

// termEnd records the end of a job's terminal: a stopped job's output is
// dropped, any other is kept for shellOutputKeep.
func (m *workspaceModule) termEnd(sessionID string, t *jobTerm, state string, code int, signal string) {
	if t == nil {
		return
	}
	t.end(state, code, signal)
	drop := func() {
		m.mu.Lock()
		if m.terms[sessionID] == t {
			delete(m.terms, sessionID)
		}
		m.mu.Unlock()
	}
	if state == ShellJobStopped {
		drop()
		return
	}
	time.AfterFunc(shellOutputKeep, drop)
}

// SessionShellOutput reads the terminal output of the session's shell job
// from an offset (session.shell_output).
func (s *Services) SessionShellOutput(ctx context.Context, opts ShellOutputOptions) (*ShellOutput, error) {
	m, err := s.wsModule()
	if err != nil {
		return nil, err
	}
	if opts.Offset < 0 {
		return nil, invalidParams("offset must not be negative")
	}
	if _, err := s.SessionGet(ctx, opts.SessionID); err != nil {
		return nil, err
	}
	t := m.termOf(opts.SessionID, opts.ShellID)
	if t == nil {
		return nil, ErrShellOutputGone
	}
	wait := min(opts.Wait, maxShellOutputWait)
	var deadline <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		deadline = timer.C
	}
	for {
		t.mu.Lock()
		end := t.start + int64(len(t.ring))
		if opts.Offset < end || t.state != ShellJobRunning || deadline == nil {
			from := max(opts.Offset, t.start)
			if from > end {
				from = end
			}
			out := &ShellOutput{
				ShellID: t.shellID, State: t.state, ExitCode: t.code, Signal: t.signal,
				Data: append([]byte(nil), t.ring[from-t.start:]...), Offset: from, Next: end,
			}
			t.mu.Unlock()
			return out, nil
		}
		changed := t.changed
		t.mu.Unlock()
		select {
		case <-changed:
		case <-deadline:
			deadline = nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// ShellInputOptions configures SessionShellInput.
type ShellInputOptions struct {
	SessionID string
	ShellID   string // "" = the session's running job
	// Input is written to the job's terminal as typed (a reply ends with
	// "\r"; "\x03" interrupts the job, as Ctrl+C does).
	Input string
	// Cols and Rows, when set, size the job's terminal first.
	Cols, Rows int
}

// SessionShellInput writes input to the terminal of the session's running
// shell job and sizes it (session.shell_input). A session without a
// running job on a terminal is a conflict: Claude Code answers a reply to
// an ended job with "That session isn't running". A shell job session
// whose output is no longer kept is not found (ErrShellOutputGone), as
// Claude Code's "Output no longer available" for such a reply.
func (s *Services) SessionShellInput(ctx context.Context, opts ShellInputOptions) error {
	m, err := s.wsModule()
	if err != nil {
		return err
	}
	if len(opts.Input) > maxShellCommand {
		return invalidParams("input exceeds %d bytes", maxShellCommand)
	}
	if (opts.Cols != 0 || opts.Rows != 0) && (opts.Cols < 1 || opts.Rows < 1 || opts.Cols > 1000 || opts.Rows > 1000) {
		return invalidParams("cols and rows must be between 1 and 1000")
	}
	if opts.Input == "" && opts.Cols == 0 {
		return invalidParams("input or cols and rows are required")
	}
	sess, err := s.SessionGet(ctx, opts.SessionID)
	if err != nil {
		return err
	}
	var term *execution.PTY
	t := m.termOf(opts.SessionID, opts.ShellID)
	if t != nil {
		t.mu.Lock()
		term = t.term
		t.mu.Unlock()
	}
	if t == nil && sess.Metadata[session.MetaShellJob] != "" {
		// A job session whose output is not kept any more: Claude Code
		// answers a reply to it with "Output no longer available".
		return ErrShellOutputGone
	}
	if term == nil {
		return fmt.Errorf("%w: no shell job is running on a terminal in session %s", ErrConflict, opts.SessionID)
	}
	if opts.Cols > 0 {
		if err := term.Resize(opts.Cols, opts.Rows); err != nil {
			return fmt.Errorf("%w: the shell job ended", ErrConflict)
		}
	}
	if opts.Input != "" {
		if _, err := term.Write([]byte(opts.Input)); err != nil {
			return fmt.Errorf("%w: the shell job ended", ErrConflict)
		}
	}
	return nil
}
