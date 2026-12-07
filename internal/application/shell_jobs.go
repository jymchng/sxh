package application

// Shell jobs: the state of a session's latest user shell command ("!",
// session.shell) for session.overview. Claude Code's agents view lists a
// `!` job under Working with its last output line while it runs, then
// under Completed as done (the last line, or "(no output)"), failed
// ("exit 3 — <last line>") or stopped; sxh-daemon reports the same for a
// session whose latest run is a user shell command (docs/protocol/agents.md §3.5, workspace.md "Shell jobs").
//
// The running state lives in memory (the last output line moves with every
// chunk); the start and the outcome are written to shell_jobs, so a
// finished job still reads done, failed or stopped after a restart.

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/agents"
)

// Shell job states (session.overview shell.state).
const (
	ShellJobRunning = agents.ShellRunning
	ShellJobDone    = agents.ShellDone
	ShellJobFailed  = agents.ShellFailed
	ShellJobStopped = agents.ShellStopped
)

// shellLineMax bounds the stored last output line (bytes).
const shellLineMax = 400

// shellJob is one session's latest user shell command.
type shellJob struct {
	agents.ShellFacts
	tail lineTail
}

// waiting reports a running job that stopped at an unfinished line:
// Claude Code calls a job blocked when its output does not end with a
// newline, it has a last line, and nothing came for 2 s.
func (j *shellJob) waiting(now time.Time) bool {
	return j.State == ShellJobRunning && j.tail.partial() && j.LastLine != "" &&
		!j.OutputAt.IsZero() && now.Sub(j.OutputAt) >= agents.ShellWaitAfter
}

// lineTail keeps the last non-empty line of an output stream: the line
// being written when it has text, else the last complete one. Escape
// sequences and control characters are dropped, as a terminal row shows
// the text.
type lineTail struct {
	cur  []byte // the line being written (after the last newline)
	last string // the last complete non-empty line
}

func (t *lineTail) write(p []byte) {
	for len(p) > 0 {
		i := indexNewline(p)
		if i < 0 {
			t.cur = appendCapped(t.cur, p)
			return
		}
		t.cur = appendCapped(t.cur, p[:i])
		if p[i] == '\n' {
			if s := cleanLine(t.cur); s != "" {
				t.last = s
			}
		}
		// A carriage return starts the line again (progress output).
		if s := cleanLine(t.cur); p[i] == '\r' && s != "" {
			t.last = s
		}
		t.cur = t.cur[:0]
		p = p[i+1:]
	}
}

func indexNewline(p []byte) int {
	for i, b := range p {
		if b == '\n' || b == '\r' {
			return i
		}
	}
	return -1
}

func appendCapped(dst, p []byte) []byte {
	if room := 4*shellLineMax - len(dst); room < len(p) {
		if room <= 0 {
			return dst
		}
		p = p[:room]
	}
	return append(dst, p...)
}

// partial reports an unfinished line: text after the last newline
// (escape sequences aside; blanks count, as in Claude Code).
func (t *lineTail) partial() bool {
	for i := 0; i < len(t.cur); {
		if t.cur[i] == 0x1b {
			i += escapeLen(string(t.cur[i:]))
			continue
		}
		return true
	}
	return false
}

// line is the last non-empty line so far.
func (t *lineTail) line() string {
	if s := cleanLine(t.cur); s != "" {
		return s
	}
	return t.last
}

// cleanLine is one output line as a list row shows it: no escape
// sequences, tabs as spaces, no control characters, trimmed and bounded.
func cleanLine(b []byte) string {
	s := strings.ToValidUTF8(string(b), "")
	var out strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == 0x1b:
			i += escapeLen(s[i:])
			continue
		case r == '\t':
			out.WriteByte(' ')
		case unicode.IsControl(r):
		default:
			out.WriteRune(r)
		}
		i += n
	}
	res := strings.TrimSpace(out.String())
	if len(res) > shellLineMax {
		cut := shellLineMax
		for cut > 0 && !utf8.RuneStart(res[cut]) {
			cut--
		}
		res = res[:cut] + "…"
	}
	return res
}

// escapeLen is the length of the escape sequence at the start of s (CSI,
// OSC, or a two-byte escape).
func escapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
		}
		return len(s)
	case ']':
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	}
	return 2
}

// jobStart records a command that starts running in a session.
func (m *workspaceModule) jobStart(ctx context.Context, sessionID, shellID, command string, at time.Time) {
	j := &shellJob{ShellFacts: agents.ShellFacts{ShellID: shellID, Command: command, State: ShellJobRunning, StartedAt: at}}
	m.mu.Lock()
	if m.jobs == nil {
		m.jobs = map[string]*shellJob{}
	}
	m.jobs[sessionID] = j
	m.mu.Unlock()
	m.jobStore(ctx, sessionID, j.ShellFacts)
}

// jobOutput feeds output of a running command to its job.
func (m *workspaceModule) jobOutput(sessionID, shellID string, p []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.jobs[sessionID]; j != nil && j.ShellID == shellID {
		j.tail.write(p)
		j.LastLine, j.OutputAt = j.tail.line(), time.Now().UTC()
	}
}

// jobEnd records the outcome of a command. A newer command of the session
// keeps its own state.
func (m *workspaceModule) jobEnd(ctx context.Context, sessionID, shellID, state string, exitCode int, signal, line string) {
	now := time.Now().UTC()
	m.mu.Lock()
	j := m.jobs[sessionID]
	if j == nil || j.ShellID != shellID {
		m.mu.Unlock()
		return
	}
	j.State, j.ExitCode, j.Signal, j.EndedAt = state, exitCode, signalName(signal), now
	if line != "" {
		j.LastLine = line
	} else {
		j.LastLine = j.tail.line()
	}
	facts := j.ShellFacts
	delete(m.jobs, sessionID)
	m.mu.Unlock()
	m.jobStore(ctx, sessionID, facts)
}

func (m *workspaceModule) jobStore(ctx context.Context, sessionID string, f agents.ShellFacts) {
	nano := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.UnixNano()
	}
	_, err := m.s.db.SQL().ExecContext(context.WithoutCancel(ctx), `INSERT INTO shell_jobs(session_id, shell_id, command, state, exit_code, signal, last_line, started_at, output_at, ended_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET shell_id=excluded.shell_id, command=excluded.command, state=excluded.state,
			exit_code=excluded.exit_code, signal=excluded.signal, last_line=excluded.last_line,
			started_at=excluded.started_at, output_at=excluded.output_at, ended_at=excluded.ended_at`,
		sessionID, f.ShellID, f.Command, f.State, f.ExitCode, f.Signal, f.LastLine, nano(f.StartedAt), nano(f.OutputAt), nano(f.EndedAt))
	if err != nil {
		m.s.log.Warn("workspace: store shell job", "session", sessionID, "error", err.Error())
	}
}

// recoverJobs marks the jobs a previous run left running as stopped: their
// processes went with that daemon.
func (m *workspaceModule) recoverJobs(ctx context.Context) error {
	_, err := m.s.db.SQL().ExecContext(ctx, `UPDATE shell_jobs SET state = ?, ended_at = ? WHERE state = ?`,
		ShellJobStopped, time.Now().UTC().UnixNano(), ShellJobRunning)
	return err
}

// shellJobs returns the latest shell job of every session that has one:
// the stored rows, with the live state of the running ones.
func (m *workspaceModule) shellJobs(ctx context.Context) (map[string]agents.ShellFacts, error) {
	rows, err := m.s.db.SQL().QueryContext(ctx, `SELECT session_id, shell_id, command, state, exit_code, signal, last_line, started_at, output_at, ended_at FROM shell_jobs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := func(n int64) time.Time {
		if n == 0 {
			return time.Time{}
		}
		return time.Unix(0, n).UTC()
	}
	out := map[string]agents.ShellFacts{}
	for rows.Next() {
		var id string
		var f agents.ShellFacts
		var started, output, ended int64
		if err := rows.Scan(&id, &f.ShellID, &f.Command, &f.State, &f.ExitCode, &f.Signal, &f.LastLine, &started, &output, &ended); err != nil {
			return nil, err
		}
		f.StartedAt, f.OutputAt, f.EndedAt = at(started), at(output), at(ended)
		out[id] = f
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	m.mu.Lock()
	for id, j := range m.jobs {
		f := j.ShellFacts
		f.Waiting = j.waiting(now)
		out[id] = f
	}
	m.mu.Unlock()
	return out, nil
}

// cancelShells stops every running user command of a session (the session
// is archived, terminated or deleted).
func (m *workspaceModule) cancelShells(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.running {
		if r.sessionID == sessionID {
			r.cancelled = true
			r.cancel()
		}
	}
}

// signalName names a signal as Claude Code's shell jobs do ("SIGKILL");
// the overview adds the exit status a shell reports for it.
func signalName(name string) string {
	n := strings.ToUpper(strings.TrimSpace(name))
	if n == "" || strings.HasPrefix(n, "SIG") {
		return n
	}
	return "SIG" + n
}

// runningShell is the id of the session's running command started with
// the idempotency key ("" when none).
func (m *workspaceModule) runningShell(sessionID, idemKey string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.running {
		if r.sessionID == sessionID && r.idemKey == idemKey {
			return id
		}
	}
	return ""
}
