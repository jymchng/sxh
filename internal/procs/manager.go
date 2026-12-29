package procs

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/execution"
)

// ID prefixes of this area.
const (
	PrefixProcess = "prc"
	PrefixMonitor = "mon"
)

// Config tunes the manager. Zero values select the documented defaults
// (see Config.withDefaults).
type Config struct {
	// Dir holds the process logs (<data_dir>/procs).
	Dir string
	// LogCapBytes caps one process log on disk as a ring: older output
	// is dropped; offsets stay stable. 0 (the default) is Claude Code's
	// limit instead: the log keeps everything up to 5 GB and a command
	// that writes more is killed (DefaultOutputCapBytes).
	LogCapBytes int64
	// StopGrace is the time between SIGTERM and SIGKILL (default 5s).
	StopGrace time.Duration
	// LeaveOnShutdown leaves process groups running when the daemon
	// shuts down. Default false: they are stopped gracefully.
	LeaveOnShutdown bool
	// KeepOrphans disables killing a surviving process group found by
	// Recover. Default false: orphans are killed.
	KeepOrphans bool
	// MaxRunning caps running managed processes per daemon (default 64);
	// MaxPerSession per session (default 16).
	MaxRunning    int
	MaxPerSession int
	// MonitorWindow is the monitor batching window (default 200ms, as
	// Claude Code).
	MonitorWindow time.Duration
	// MonitorMaxLines caps the lines of one monitor event (default 3000:
	// the event's text is cut at MonitorEventMax first);
	// MonitorMaxLineBytes one line (default 500, as Claude Code 2.1.358).
	MonitorMaxLines     int
	MonitorMaxLineBytes int
	// MaxMonitorsPerSession caps active monitors (default 16).
	MaxMonitorsPerSession int
	// MonitorDefaultDeadline applies when a monitor is started without a
	// deadline (default 5m; negative = no default deadline).
	// MonitorMaxDeadline clamps every deadline (default 30m, Claude Code
	// 2.1.354 ; the Monitor tool itself allows a -p run of one prompt 10m; negative = no maximum).
	MonitorDefaultDeadline time.Duration
	MonitorMaxDeadline     time.Duration
	// ExitTailLines is kept for configuration compatibility: exit
	// notices are Claude Code's <task-notification>, which quotes no
	// output (notification.go).
	ExitTailLines int
	// WaitDelay bounds the wait for output pipes after the process
	// leader exited while descendants keep them open (default 2s).
	WaitDelay time.Duration
	// IdleReapAfter stops a managed process that wrote no output for
	// this long (0 = never; see reap.go).
	IdleReapAfter time.Duration
	// QuietCheckin is the silence after which a background command is
	// reported to the agent as still running (Claude Code's
	// tengu_silent_heron; 0, the default, = off; at least
	// MinQuietCheckin). The interval doubles after each check-in.
	QuietCheckin time.Duration
	// PromptPoll and PromptQuiet tune the interactive-prompt warning
	// (defaults 5s and 45s, as Claude Code; tests shorten them).
	PromptPoll  time.Duration
	PromptQuiet time.Duration
	// WSAllowPrivate lets WebSocket monitors connect to private,
	// loopback and link-local addresses (default false; see ws.go).
	WSAllowPrivate bool
	// quietCheckinExact (tests) accepts a QuietCheckin under the minimum.
	quietCheckinExact bool
	// ShimBinary, when set, runs every child under the shim (shim.go):
	// the daemon's own binary. Background commands then survive a
	// daemon restart or crash and the next daemon adopts them
	// (Recover, StartAdopted). Empty: children hang on the daemon's
	// pipes and end with it.
	ShimBinary string
	// Shell, when set, decides how a command of a session runs when its
	// spec carries no Argv: the argument vector (the user's shell with
	// its snapshot) and environment entries placed before the spec's
	// own. nil runs "/bin/sh -c <command>".
	Shell func(sessionID, command string) (argv, env []string)
}

func (c Config) withDefaults() Config {
	if c.LogCapBytes == 0 {
		// Negative: a hard cap (ringLog.hard); tests set a small one.
		c.LogCapBytes = -DefaultOutputCapBytes
	}
	if c.StopGrace <= 0 {
		c.StopGrace = 5 * time.Second
	}
	if c.MaxRunning <= 0 {
		c.MaxRunning = 64
	}
	if c.MaxPerSession <= 0 {
		c.MaxPerSession = 16
	}
	if c.MonitorWindow <= 0 {
		c.MonitorWindow = 200 * time.Millisecond // Claude Code: 200ms
	}
	if c.MonitorMaxLines <= 0 {
		c.MonitorMaxLines = 3000
	}
	if c.MonitorMaxLineBytes <= 0 {
		c.MonitorMaxLineBytes = 500
	}
	if c.MaxMonitorsPerSession <= 0 {
		c.MaxMonitorsPerSession = 16
	}
	if c.MonitorDefaultDeadline == 0 {
		c.MonitorDefaultDeadline = 5 * time.Minute
	}
	if c.MonitorMaxDeadline == 0 {
		c.MonitorMaxDeadline = 30 * time.Minute
	}
	if c.ExitTailLines <= 0 {
		c.ExitTailLines = 20
	}
	if c.WaitDelay <= 0 {
		c.WaitDelay = 2 * time.Second
	}
	if c.PromptPoll <= 0 {
		c.PromptPoll = promptPoll
	}
	if c.PromptQuiet <= 0 {
		c.PromptQuiet = promptQuiet
	}
	if c.QuietCheckin > 0 && c.QuietCheckin < MinQuietCheckin && !c.quietCheckinExact {
		c.QuietCheckin = 0 // below Claude Code's minimum: off
	}
	return c
}

// Deps are the manager's connections to the rest of the daemon.
type Deps struct {
	Store Store
	// Emit publishes an ephemeral event (process.output). May be nil.
	Emit func(sessionID, eventType string, payload map[string]any)
	// Enqueue injects an input into a session: it starts a turn when the
	// session is idle and queues one otherwise (Services.EnqueueInput).
	// It returns the turn id. May be nil (no agent delivery).
	Enqueue func(ctx context.Context, sessionID, input, source string, meta map[string]string) (string, error)
	// TurnQueued reports whether a turn is still waiting in the queue.
	// Monitors use it for back-pressure. May be nil.
	TurnQueued func(ctx context.Context, turnID string) bool
	// BackgroundDeadline returns the background time limit of a command
	// of the session started with the given `timeout` (0 = none asked),
	// and the session's maximum; limit 0 = no limit (a session someone
	// watches). May be nil (no limit).
	BackgroundDeadline func(sessionID string, requested time.Duration) (limit, max time.Duration)
	// SessionBusy reports a turn of the session running or queued; a
	// quiet check-in then waits. May be nil.
	SessionBusy func(sessionID string) bool
	// LastUserInput is when the user last wrote to the session (zero
	// when unknown). May be nil.
	LastUserInput func(sessionID string) time.Time
	// BackgroundDisabled, when set, reports a session in which nothing
	// moves to the background (Claude Code's
	// CLAUDE_CODE_DISABLE_BACKGROUND_TASKS): Background fails with
	// ErrBackgroundDisabled.
	BackgroundDisabled func(sessionID string) bool
	Logger             *slog.Logger
}

// Input sources and kinds used with Deps.Enqueue.
const (
	SourceMonitor = "monitor"
	SourceSystem  = "system"

	MetaKind          = "trigger" // not "kind": turn.MetaKind selects a turn runner (BE-B)
	MetaProcessID     = "process_id"
	MetaMonitorID     = "monitor_id"
	KindProcessExit   = "process_exit"
	KindProcessLost   = "process_lost"
	KindMonitorEvent  = "monitor_event"
	KindMonitorEnded  = "monitor_ended"
	maxOutputChunk    = 8 << 10
	maxLineBuffer     = 64 << 10
	maxCommandBytes   = 64 << 10
	recoverKillGrace  = 2 * time.Second
	shutdownExtraWait = 3 * time.Second
)

// Manager owns the managed processes and monitors of one daemon.
type Manager struct {
	cfg  Config
	deps Deps
	log  *slog.Logger

	mu       sync.Mutex
	live     map[string]*proc      // process id -> running process (managed or foreground)
	fg       map[string]*proc      // session id + "\x00" + call id -> foreground run
	monitors map[string]*monitorRT // monitor id -> active monitor
	closing  bool
	quit     chan struct{}  // closed by Close
	leave    chan struct{}  // closed by Handoff: adopted tails stop, survivors stay
	adopted  []*proc        // adopted by Recover, tailed from StartAdopted
	wg       sync.WaitGroup // wait goroutines of processes
	bg       sync.WaitGroup // deliveries and timers in flight

	quiet quietState // quiet check-ins (watchdog.go)

	// promotedHook, when set (tests), runs in RunForeground after a
	// promotion is seen and before the call reports it.
	promotedHook func(done <-chan struct{})
}

// NewManager builds a manager. The log directory is created on first use.
func NewManager(cfg Config, deps Deps) (*Manager, error) {
	if cfg.Dir == "" {
		return nil, fmt.Errorf("procs: log directory is required")
	}
	if deps.Store == nil {
		return nil, fmt.Errorf("procs: store is required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	m := &Manager{
		cfg: cfg.withDefaults(), deps: deps, log: deps.Logger,
		quit: make(chan struct{}), leave: make(chan struct{}),
		live: map[string]*proc{}, fg: map[string]*proc{}, monitors: map[string]*monitorRT{},
	}
	m.startReaper()
	m.startQuietCheckins()
	return m, nil
}

// proc is the runtime of one child process.
type proc struct {
	m   *Manager
	cmd *exec.Cmd
	log *ringLog

	mu            sync.Mutex
	rec           Process
	managed       bool // has a durable record (background)
	exited        bool
	stopRequested bool
	stopDetail    string
	lineBuf       []byte
	subs          map[int]func(line string)
	nextSub       int
	exitSubs      []func(rec Process)
	onExit        func(rec Process) ExitNote // StartSpec.OnExit
	fg            *fgState
	virt          *virtualRun   // set for a source without a child process (WebSocket monitor)
	lastOutput    time.Time     // start, then the last output write (idle reaping)
	deadlineAt    time.Time     // background time limit (watchdog.go); zero = none
	stderrBytes   int64         // bytes written to stderr (a monitor's expiry notice)
	done          chan struct{} // closed after the exit was recorded
	groupGone     chan struct{} // set by the first Stop; closed when the group is gone

	// Shim runs (shim.go): ctl is the control pipe to the shim, frames
	// the output it forwards (closed when framesDone is). adopted marks
	// a process a previous daemon started (tailed from its log); left a
	// process handed over to the next daemon (Handoff).
	shim       bool
	ctl        *os.File
	frames     *os.File
	framesDone chan struct{}
	// stopCut is closed when the shim answered a stop request: every
	// chunk written before the cut was forwarded.
	stopCut chan struct{}
	// out reads a direct child's output (no shim).
	out     *execution.OutputReader
	adopted bool
	left    bool
}

func (p *proc) goneChan() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.groupGone
}

// StartSpec describes a background process to start.
type StartSpec struct {
	SessionID string
	TurnID    string
	CallID    string
	Name      string
	Command   string
	// Cwd is an absolute directory. The caller confines it to the
	// session workspace.
	Cwd string
	// Env entries are appended to the daemon environment.
	Env []string
	// Argv, when set, is executed instead of the configured shell
	// running Command (the caller wrapped the command already). Command
	// stays what the record and events show.
	Argv         []string
	StartedBy    string
	NotifyOnExit bool
	// Timeout is the `timeout` the call asked for (0 = none): in a
	// session nobody watches it is how long the command may run in the
	// background (Deps.BackgroundDeadline).
	Timeout time.Duration
	// MergeOutput gives the command one pipe for stdout and stderr, so
	// its output keeps the order it was written in (Claude Code's Bash
	// tool writes both to one file): every chunk is "stdout".
	MergeOutput bool
	// OnExit, when set, is called once when the process has ended under
	// the manager (not for a foreground run that never moved to the
	// background); the notice of its end carries what it returns.
	OnExit func(rec Process) ExitNote
}

func (s *StartSpec) validate() error {
	if s.SessionID == "" {
		return fmt.Errorf("%w: session_id is required", ErrInvalid)
	}
	if strings.TrimSpace(s.Command) == "" {
		return fmt.Errorf("%w: command is required", ErrInvalid)
	}
	if len(s.Command) > maxCommandBytes {
		return fmt.Errorf("%w: command is longer than %d bytes", ErrInvalid, maxCommandBytes)
	}
	if s.Cwd == "" || !filepath.IsAbs(s.Cwd) {
		return fmt.Errorf("%w: cwd must be an absolute directory", ErrInvalid)
	}
	if st, err := os.Stat(s.Cwd); err != nil || !st.IsDir() {
		return fmt.Errorf("%w: cwd %s is not a directory", ErrInvalid, s.Cwd)
	}
	if len(s.Name) > 200 {
		s.Name = s.Name[:200]
	}
	switch s.StartedBy {
	case StartedByAgent, StartedByUser, StartedByMonitor:
	case "":
		s.StartedBy = StartedByUser
	default:
		return fmt.Errorf("%w: unknown started_by %q", ErrInvalid, s.StartedBy)
	}
	return nil
}

// Start launches a managed background process and records it (durable
// process.started).
func (m *Manager) Start(ctx context.Context, spec StartSpec) (*Process, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	if err := m.checkLimits(spec.SessionID); err != nil {
		return nil, err
	}
	p, err := m.spawn(spec, nil, true, nil)
	if err != nil {
		return nil, err
	}
	m.watch(p, spec.Timeout)
	rec := p.snapshot()
	return &rec, nil
}

func (p *proc) snapshot() Process {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rec
}

func (m *Manager) checkLimits(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return ErrClosed
	}
	total, mine := 0, 0
	for _, p := range m.live {
		p.mu.Lock()
		if p.managed && !p.exited {
			total++
			if p.rec.SessionID == sessionID {
				mine++
			}
		}
		p.mu.Unlock()
	}
	if total >= m.cfg.MaxRunning {
		return fmt.Errorf("%w: %d background processes are running (daemon limit)", ErrLimit, total)
	}
	if mine >= m.cfg.MaxPerSession {
		return fmt.Errorf("%w: %d background processes are running in this session", ErrLimit, mine)
	}
	return nil
}

// spawn starts the child in its own process group with the daemon
// environment and wires its output. fg is set for foreground runs. With
// record the process is managed from its first instant: its durable
// record and process.started are committed before any output or the exit
// can be observed (both wait on p.mu). pre runs before the child starts
// (subscriptions that must not miss the first line).
func (m *Manager) spawn(spec StartSpec, fg *fgState, record bool, pre func(p *proc)) (*proc, error) {
	if err := os.MkdirAll(m.cfg.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("procs: create log dir: %w", err)
	}
	id := domain.NewID(PrefixProcess)
	logPath := filepath.Join(m.cfg.Dir, id+".log")
	shim := m.cfg.ShimBinary != ""
	argv, shellEnv := spec.Argv, []string(nil)
	if len(argv) == 0 {
		if m.cfg.Shell != nil {
			argv, shellEnv = m.cfg.Shell(spec.SessionID, spec.Command)
		}
		if len(argv) == 0 {
			argv = []string{"/bin/sh", "-c", spec.Command}
		}
	}
	var (
		rl  *ringLog
		err error
		cmd *exec.Cmd
		// shim pipes: control to the shim, frames from it
		ctlR, ctlW, frR, frW *os.File
	)
	closePipes := func() {
		for _, f := range []*os.File{ctlR, ctlW, frR, frW} {
			if f != nil {
				_ = f.Close()
			}
		}
	}
	if shim {
		// The shim writes the log; the daemon reads it.
		_ = os.Remove(logPath + ".base")
		if err := os.WriteFile(logPath, nil, 0o600); err != nil {
			return nil, fmt.Errorf("procs: open log: %w", err)
		}
		rl = viewRingLog(logPath, 0)
		if lp, lerr := exec.LookPath(argv[0]); lerr == nil {
			argv = append([]string{lp}, argv[1:]...) // resolved with the daemon's PATH, as without the shim
		}
		if err := writeShimMarker(logPath, shimMarker{}); err != nil {
			rl.remove()
			return nil, fmt.Errorf("procs: shim marker: %w", err)
		}
		if ctlR, ctlW, err = os.Pipe(); err == nil {
			frR, frW, err = os.Pipe()
		}
		if err != nil {
			closePipes()
			rl.remove()
			removeShimFiles(logPath)
			return nil, fmt.Errorf("procs: shim pipes: %w", err)
		}
		sargv := m.shimArgv(logPath, record && spec.StartedBy != StartedByMonitor, spec.MergeOutput, argv)
		cmd = exec.Command(sargv[0], sargv[1:]...)
		// Its own session (and so process group): the shim leads the
		// group the manager signals; no terminal reaches it.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Stdin, cmd.Stdout = ctlR, frW
	} else {
		if rl, err = openRingLog(logPath, m.cfg.LogCapBytes); err != nil {
			return nil, err
		}
		cmd = exec.Command(argv[0], argv[1:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	cmd.Dir = spec.Cwd
	cmd.Env = append(append(os.Environ(), shellEnv...), spec.Env...)
	p := &proc{
		m: m, cmd: cmd, log: rl, fg: fg,
		subs: map[int]func(string){}, done: make(chan struct{}), onExit: spec.OnExit,
		rec: Process{
			ID: id, SessionID: spec.SessionID, TurnID: spec.TurnID, CallID: spec.CallID,
			Name: spec.Name, Command: spec.Command, Cwd: spec.Cwd, StartedBy: spec.StartedBy,
			Status: StatusRunning, NotifyOnExit: spec.NotifyOnExit, LogPath: logPath,
		},
	}
	if shim {
		p.shim, p.ctl, p.frames, p.framesDone = true, ctlW, frR, make(chan struct{})
		p.stopCut = make(chan struct{})
	} else {
		// Read under one lock (execution.OutputReader), so a stop cuts
		// the output at that instant without losing what is still in
		// the pipe.
		p.out = &execution.OutputReader{}
		sink := func(stream string) func([]byte) {
			w := procWriter{p: p, stream: stream}
			return func(b []byte) { _, _ = w.Write(b) }
		}
		ow, perr := p.out.Pipe(sink("stdout"))
		ew := ow // MergeOutput: one pipe for both
		if perr == nil && !spec.MergeOutput {
			ew, perr = p.out.Pipe(sink("stderr"))
		}
		if perr != nil {
			p.out.Abort()
			rl.remove()
			return nil, fmt.Errorf("procs: output pipes: %w", perr)
		}
		cmd.Stdout, cmd.Stderr = ow, ew
	}
	if pre != nil {
		pre(p)
	}

	// p.mu is held until the record is committed. p is not reachable by
	// anyone else yet, so taking m.mu inside cannot deadlock.
	p.mu.Lock()
	defer p.mu.Unlock()
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		closePipes()
		rl.remove()
		removeShimFiles(logPath)
		return nil, ErrClosed
	}
	// Start under the manager lock so Close never misses a child.
	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		closePipes()
		if p.out != nil {
			p.out.Abort()
		}
		rl.remove()
		removeShimFiles(logPath)
		return nil, fmt.Errorf("%w: start: %v", ErrInvalid, err)
	}
	if p.out != nil {
		p.out.Start()
	}
	if shim {
		_ = ctlR.Close() // the shim's ends
		_ = frW.Close()
		go p.readFrames()
	}
	p.rec.PID = cmd.Process.Pid
	p.rec.PGID = cmd.Process.Pid // Setpgid: the child leads its own group
	p.rec.StartTicks, _ = execution.ProcessStartTicks(p.rec.PID)
	p.rec.StartedAt = time.Now().UTC()
	p.lastOutput = time.Now()
	m.live[id] = p
	m.wg.Add(1)
	m.mu.Unlock()

	go m.wait(p)
	if record {
		rec := p.rec
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := m.deps.Store.InsertProcess(ctx, &rec, Event{Type: EventProcessStarted, Payload: startedPayload(rec)})
		cancel()
		if err != nil {
			// No record: the process must not outlive the failed start.
			// It ends as an unmanaged run (no log, no events).
			_ = groupOf(rec).Signal(syscall.SIGKILL)
			return nil, fmt.Errorf("procs: record process: %w", err)
		}
		p.managed = true
	}
	return p, nil
}

// procWriter receives one output stream of a child.
type procWriter struct {
	p      *proc
	stream string
}

func (w procWriter) Write(b []byte) (int, error) {
	p := w.p
	p.mu.Lock()
	defer p.mu.Unlock()
	off, err := p.log.write(b)
	if err != nil {
		// Keep draining: a full disk must not block the child forever.
		p.m.log.Warn("procs: log write", "process", p.rec.ID, "err", err)
	}
	p.outputLocked(w.stream, off, b)
	if p.log.takeExceeded() {
		// Claude Code's 5 GB output limit: the command is killed.
		p.outputLocked(w.stream, off+int64(len(b)), []byte("\n"+OutputCapKilled+"\n"))
		if g := groupOf(p.rec); g.ID > 1 {
			go func() { _ = g.Signal(syscall.SIGKILL) }()
		}
	}
	return len(b), nil
}

// readFrames receives the output a shim forwards (already in the log).
func (p *proc) readFrames() {
	defer close(p.framesDone)
	r := bufio.NewReaderSize(p.frames, 64<<10)
	for {
		stream, off, b, err := readFrame(r)
		if err != nil {
			return
		}
		if stream == "stopped" {
			p.mu.Lock()
			if p.stopCut != nil {
				close(p.stopCut)
				p.stopCut = nil
			}
			p.mu.Unlock()
			continue
		}
		p.mu.Lock()
		p.log.advance(off + int64(len(b)))
		p.outputLocked(stream, off, b)
		p.mu.Unlock()
	}
}

// outputLocked delivers output that is in the log at off: the
// foreground capture, live process.output events and monitor lines.
func (p *proc) outputLocked(stream string, off int64, b []byte) {
	p.lastOutput = time.Now()
	if p.fg != nil {
		p.fg.capture(stream, b)
	}
	if p.managed && p.m.deps.Emit != nil {
		for rest, o := b, off; len(rest) > 0; {
			n := len(rest)
			if n > maxOutputChunk {
				n = maxOutputChunk
			}
			p.m.deps.Emit(p.rec.SessionID, EventProcessOutput, map[string]any{
				"process_id": p.rec.ID, "stream": stream, "offset": o, "chunk": string(rest[:n]),
			})
			rest, o = rest[n:], o+int64(n)
		}
	}
	if stream == "stdout" {
		p.feedLinesLocked(b)
	} else {
		p.stderrBytes += int64(len(b))
	}
}

// feedLinesLocked splits stdout into lines for the subscribers (monitors).
func (p *proc) feedLinesLocked(b []byte) {
	buf := append(p.lineBuf, b...)
	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			if len(buf) < maxLineBuffer {
				break
			}
			i = maxLineBuffer - 1 // an endless line is cut into pieces
			p.dispatchLineLocked(buf[:i+1])
			buf = buf[i+1:]
			continue
		}
		p.dispatchLineLocked(buf[:i])
		buf = buf[i+1:]
	}
	p.lineBuf = append(p.lineBuf[:0], buf...)
}

func (p *proc) dispatchLineLocked(line []byte) {
	if len(p.subs) == 0 {
		return
	}
	s := strings.TrimRight(string(line), "\r")
	ids := make([]int, 0, len(p.subs))
	for id := range p.subs {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		p.subs[id](s)
	}
}

// subscribe registers a stdout line callback and an exit callback. The
// line callback runs on the process's output goroutine with the process
// locked: it must be quick and must not call back into the process.
// ok=false when the process already exited.
func (p *proc) subscribe(onLine func(string), onExit func(Process)) (cancel func(), ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exited {
		return func() {}, false
	}
	return p.subscribeLocked(onLine, onExit), true
}

func (p *proc) subscribeLocked(onLine func(string), onExit func(Process)) (cancel func()) {
	id := p.nextSub
	p.nextSub++
	p.subs[id] = onLine
	p.exitSubs = append(p.exitSubs, onExit)
	return func() {
		p.mu.Lock()
		delete(p.subs, id)
		p.mu.Unlock()
	}
}

// wait reaps the child and records its end.
func (m *Manager) wait(p *proc) {
	defer m.wg.Done()
	var (
		code int
		sig  string
	)
	if p.shim {
		// The shim closes its frames when the command ended, and stays
		// for as long as a job the command left running holds the
		// command's output (it reads and drops what the job writes): the
		// record does not wait for that.
		<-p.framesDone // every forwarded chunk delivered
		_ = p.frames.Close()
		if st, ok := readShimStatus(p.rec.LogPath); ok {
			code, sig = st.ExitCode, st.Signal
			p.log.advance(st.OutputBytes)
			go func() { _ = p.cmd.Wait() }() // reaped when it ends
		} else {
			// No status: the shim itself was ended.
			code, sig = exitInfo(p.cmd, p.cmd.Wait())
		}
		p.mu.Lock()
		_ = p.ctl.Close()
		p.mu.Unlock()
	} else {
		code, sig = exitInfo(p.cmd, p.cmd.Wait())
		// The output ends with the command; a job it left running adds
		// nothing and is neither blocked nor ended by a closed pipe.
		p.out.End()
	}
	m.finish(p, code, sig, "")
}

// finish records the end of a process (a child that was reaped, or a
// virtual source that returned): the line buffer is flushed, the record
// and durable process.exited committed, and the subscribers told.
// detail qualifies an end nobody asked for (a virtual source's reason).
func (m *Manager) finish(p *proc, code int, sig, detail string) {
	p.mu.Lock()
	if len(p.lineBuf) > 0 {
		p.dispatchLineLocked(p.lineBuf)
		p.lineBuf = nil
	}
	p.exited = true
	now := time.Now().UTC()
	p.rec.ExitCode, p.rec.Signal, p.rec.EndedAt = &code, sig, &now
	p.rec.OutputBytes = p.log.end()
	p.rec.LogTruncated = p.log.dropped()
	if p.stopRequested {
		p.rec.Status, p.rec.Detail = StatusKilled, p.stopDetail
	} else {
		p.rec.Status, p.rec.Detail = StatusExited, detail
	}
	managed := p.managed
	rec := p.rec
	// A promoted foreground run whose call has not returned yet: the call
	// returns the result, so no exit notice (fgState.reported).
	callReports := p.fg != nil && !p.fg.reported
	exitSubs := p.exitSubs
	p.exitSubs = nil
	if p.fg != nil {
		p.fg.finish(code, sig)
	}
	p.mu.Unlock()

	if !managed {
		// A foreground run that completed leaves no log and no record.
		p.log.remove()
		removeShimFiles(p.rec.LogPath)
		m.forget(p)
		close(p.done)
		return
	}
	p.log.close()
	p.mu.Lock()
	left := p.left
	p.mu.Unlock()
	if m.isClosing() && (m.cfg.LeaveOnShutdown || left) {
		// The daemon is going away and leaves the process group running:
		// the row stays "running" and the next start reconciles it
		// (Recover). Without LeaveOnShutdown the end is recorded here
		// like any other, with detail daemon_shutdown.
		m.forget(p)
		close(p.done)
		return
	}
	var note ExitNote
	if p.onExit != nil {
		note = p.onExit(rec)
	}
	payload := map[string]any{
		"process_id": rec.ID, "session_id": rec.SessionID, "exit_code": code,
		"reason": string(rec.Status), "duration_ms": now.Sub(rec.StartedAt).Milliseconds(),
		"output_bytes": rec.OutputBytes,
	}
	if rec.LogTruncated {
		payload["log_truncated"] = true
	}
	if note.BlockedSites > 0 {
		payload["sandbox_blocked_sites"] = note.BlockedSites
	}
	if sig != "" {
		payload["signal"] = sig
	}
	if rec.Detail != "" {
		payload["detail"] = rec.Detail
	}
	if rec.Name != "" {
		payload["name"] = rec.Name
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := m.deps.Store.UpdateProcess(ctx, &rec, Event{Type: EventProcessExited, Payload: payload}); err != nil {
		m.log.Error("procs: record process exit", "process", rec.ID, "err", err)
	}
	cancel()
	removeShimFiles(rec.LogPath)
	m.forget(p)
	close(p.done)

	for _, fn := range exitSubs {
		fn(rec)
	}
	if rec.NotifyOnExit && rec.Status == StatusExited && !callReports {
		m.notifyExit(rec, note)
	}
}

func exitInfo(cmd *exec.Cmd, waitErr error) (code int, signal string) {
	ps := cmd.ProcessState
	if ps == nil {
		return -1, ""
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), execution.SignalName(ws.Signal())
	}
	_ = waitErr // ErrWaitDelay and ExitError carry nothing beyond ProcessState
	return ps.ExitCode(), ""
}

func (m *Manager) forget(p *proc) {
	m.mu.Lock()
	delete(m.live, p.rec.ID)
	m.mu.Unlock()
}

func (m *Manager) isClosing() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closing
}

func (m *Manager) liveProc(id string) *proc {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[id]
}

func startedPayload(rec Process) map[string]any {
	out := map[string]any{
		"process_id": rec.ID, "session_id": rec.SessionID, "command": rec.Command,
		"cwd": rec.Cwd, "pid": rec.PID, "started_by": rec.StartedBy,
		"notify_on_exit": rec.NotifyOnExit,
	}
	if rec.Name != "" {
		out["name"] = rec.Name
	}
	if rec.TurnID != "" {
		out["turn_id"] = rec.TurnID
	}
	if rec.CallID != "" {
		out["call_id"] = rec.CallID
	}
	if rec.Promoted {
		out["promoted"] = true
	}
	return out
}

// Get returns a process record (live state when it is running).
func (m *Manager) Get(ctx context.Context, id string) (*Process, error) {
	if p := m.liveProc(id); p != nil {
		p.mu.Lock()
		managed, rec := p.managed, p.rec
		if !p.exited {
			rec.OutputBytes = p.log.end()
			rec.LogTruncated = p.log.dropped()
		}
		p.mu.Unlock()
		if managed {
			return &rec, nil
		}
		return nil, ErrNotFound
	}
	rec, err := m.deps.Store.GetProcess(ctx, id)
	if err == nil {
		rec.LogTruncated = readBase(rec.LogPath) > 0
	}
	return rec, err
}

// List lists the processes of a session (every session when sessionID is
// empty), newest first.
func (m *Manager) List(ctx context.Context, sessionID string) ([]*Process, error) {
	list, err := m.deps.Store.ListProcesses(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, rec := range list {
		if rec.Status != StatusRunning {
			rec.LogTruncated = readBase(rec.LogPath) > 0
			continue
		}
		if p := m.liveProc(rec.ID); p != nil {
			rec.OutputBytes = p.log.end()
			rec.LogTruncated = p.log.dropped()
		}
	}
	return list, nil
}

// SessionLogs lists the output files of the processes of a session.
func (m *Manager) SessionLogs(ctx context.Context, sessionID string) []string {
	list, err := m.deps.Store.ListProcesses(ctx, sessionID)
	if err != nil || sessionID == "" {
		return nil
	}
	var out []string
	for _, rec := range list {
		if rec.LogPath != "" && filepath.Dir(filepath.Clean(rec.LogPath)) == filepath.Clean(m.cfg.Dir) {
			out = append(out, rec.LogPath)
		}
	}
	return out
}

// RemoveLogs deletes the output files SessionLogs listed, with the files
// kept next to them: their session was deleted (Claude Code 2.1.354
// removes the output of background commands and monitors with a session
// it does not save, D354-97).
func (m *Manager) RemoveLogs(paths []string) {
	for _, p := range paths {
		_ = os.Remove(p)
		_ = os.Remove(p + ".base")
		removeShimFiles(p)
	}
}

// LogsRequest selects a part of a process log.
type LogsRequest struct {
	// Offset is the logical byte offset to read from. Ignored when
	// TailLines > 0.
	Offset int64
	// TailLines returns the last N lines instead (within MaxBytes).
	TailLines int
	// MaxBytes caps the chunk (default 64 KiB, at most 1 MiB).
	MaxBytes int64
}

// Logs reads a process log. eof is true when the process has ended and
// the chunk reaches the end of its output.
func (m *Manager) Logs(ctx context.Context, id string, req LogsRequest) (chunk LogChunk, eof bool, err error) {
	if req.MaxBytes <= 0 {
		req.MaxBytes = 64 << 10
	}
	if req.MaxBytes > 1<<20 {
		req.MaxBytes = 1 << 20
	}
	if req.Offset < 0 || req.TailLines < 0 {
		return LogChunk{}, false, fmt.Errorf("%w: offset and tail_lines must not be negative", ErrInvalid)
	}
	if p := m.liveProc(id); p != nil {
		p.mu.Lock()
		managed, exited := p.managed, p.exited
		p.mu.Unlock()
		if !managed {
			return LogChunk{}, false, ErrNotFound
		}
		if req.TailLines > 0 {
			chunk, err = p.log.tail(req.TailLines, req.MaxBytes)
		} else {
			chunk, err = p.log.read(req.Offset, req.MaxBytes)
		}
		if !exited || chunk.NextOffset < chunk.End {
			trimPartialRune(&chunk)
		}
		return chunk, exited && chunk.NextOffset >= chunk.End, err
	}
	rec, err := m.deps.Store.GetProcess(ctx, id)
	if err != nil {
		return LogChunk{}, false, err
	}
	base := readBase(rec.LogPath)
	if req.TailLines > 0 {
		chunk, err = tailLogFile(rec.LogPath, base, req.TailLines, req.MaxBytes)
	} else {
		chunk, err = readLogFile(rec.LogPath, base, req.Offset, req.MaxBytes)
	}
	if !rec.Status.Terminal() || chunk.NextOffset < chunk.End {
		trimPartialRune(&chunk)
	}
	return chunk, rec.Status.Terminal() && chunk.NextOffset >= chunk.End, err
}

// trimPartialRune drops an incomplete UTF-8 sequence at the end of a
// chunk that is followed by more output, so a multi-byte character is
// never split across two reads. The chunk keeps at least one byte.
func trimPartialRune(c *LogChunk) {
	b := c.Chunk
	for i := len(b) - 1; i > 0 && i >= len(b)-utf8.UTFMax; i-- {
		if !utf8.RuneStart(b[i]) {
			continue
		}
		if !utf8.FullRune(b[i:]) {
			c.NextOffset -= int64(len(b) - i)
			c.Chunk = b[:i]
		}
		return
	}
}

// Stop asks a process to end: signal (default TERM) to its process group,
// then SIGKILL after the grace period. It waits for the end (bounded by
// the grace period plus a margin, and by ctx) and returns the record.
// Stopping a process that already ended returns its record unchanged.
func (m *Manager) Stop(ctx context.Context, id, signal, detail string) (*Process, error) {
	sig, err := execution.ParseSignal(signal)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	p := m.liveProc(id)
	if p == nil {
		return m.deps.Store.GetProcess(ctx, id)
	}
	p.mu.Lock()
	if !p.managed {
		p.mu.Unlock()
		return nil, ErrNotFound
	}
	first := !p.stopRequested
	if !p.exited {
		p.stopRequested = true
		if first {
			if detail == "" {
				detail = "stop requested"
			}
			p.stopDetail = detail
		}
	}
	grp := groupOf(p.rec)
	var gone chan struct{}
	if first {
		gone = make(chan struct{})
		p.groupGone = gone
	}
	virt := p.virt
	p.mu.Unlock()
	if virt != nil {
		virt.cancel() // no process group: the source ends when cancelled
	}

	_ = grp.Signal(sig)
	if first {
		// Escalation covers the whole group, not only the leader: a
		// descendant that ignores the signal is killed after the grace
		// period even when the leader already ended.
		m.bg.Add(1)
		go func() {
			defer m.bg.Done()
			defer close(gone)
			deadline := time.Now().Add(m.cfg.StopGrace)
			for grp.Alive() {
				if !time.Now().Before(deadline) {
					_ = grp.Signal(syscall.SIGKILL)
					deadline = time.Now().Add(time.Hour) // signal once, keep polling
				}
				select {
				case <-m.quit:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}()
	}
	limit := time.After(m.cfg.StopGrace + m.cfg.WaitDelay + shutdownExtraWait)
	for _, ch := range []<-chan struct{}{p.done, p.goneChan()} {
		select {
		case <-ch:
		case <-limit:
		case <-ctx.Done():
		}
	}
	return m.Get(ctx, id)
}

// StopSession stops every running process and monitor of a session
// (session archived or deleted).
func (m *Manager) StopSession(ctx context.Context, sessionID, detail string) {
	for _, mon := range m.activeMonitors(sessionID) {
		_, _ = m.StopMonitor(ctx, mon.rec.ID, detail)
	}
	m.mu.Lock()
	var ids []string
	for id, p := range m.live {
		p.mu.Lock()
		if p.managed && p.rec.SessionID == sessionID {
			ids = append(ids, id)
		}
		p.mu.Unlock()
	}
	m.mu.Unlock()
	for _, id := range ids {
		_, _ = m.Stop(ctx, id, "", detail)
	}
}

// Notice kinds (Store.AddNotice).
const (
	NoticeLost     = "lost"
	NoticeShutdown = "daemon_shutdown"
	NoticeStopped  = "stopped"
	// NoticeDequeued holds an automatic input that was still queued when
	// the daemon stopped (it is not run after the restart).
	NoticeDequeued = "dequeued"
	// NoticeMissed holds a scheduled wake-up that came due while the
	// daemon was down.
	NoticeMissed = "missed"
)

// StopByUser stops a process on a user's request (process.stop). When
// the process was running and the agent (or one of its monitors) started
// it, or it notifies on exit, a notice is held so
// the agent learns of it with the next user-initiated turn (a stop never
// starts a turn of its own).
func (m *Manager) StopByUser(ctx context.Context, id, signal string) (*Process, error) {
	before, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	rec, err := m.Stop(ctx, id, signal, "stopped by user")
	if err != nil {
		return nil, err
	}
	if before.Status == StatusRunning && (before.StartedBy != StartedByUser || before.NotifyOnExit) {
		// Claude Code's notice of a task the user stopped (pno).
		desc, toolUseID := rec.Name, ""
		if desc == "" {
			desc = rec.Command
		}
		if rec.StartedBy == StartedByAgent {
			toolUseID = rec.CallID
		}
		m.AddNotice(ctx, rec.SessionID, NoticeStopped, userStopNotification(rec.ID, toolUseID, rec.LogPath, desc).XML())
	}
	return rec, nil
}

// AddNotice durably holds a notice for the session's agent that must
// not start a turn of its own: work lost in a daemon restart, or a task
// stopped by the user. The application hands the held notices to the
// model as additional context of the session's next user-initiated turn
// (TakeNotices).
func (m *Manager) AddNotice(ctx context.Context, sessionID, kind, text string) {
	if sessionID == "" || text == "" {
		return
	}
	if err := m.deps.Store.AddNotice(ctx, sessionID, kind, text); err != nil {
		m.log.Warn("procs: hold notice", "session", sessionID, "kind", kind, "err", err)
	}
}

// TakeNotices returns the session's held notices, oldest first, and
// marks them delivered.
func (m *Manager) TakeNotices(ctx context.Context, sessionID string) ([]string, error) {
	return m.deps.Store.TakeNotices(ctx, sessionID)
}

// notifyExit turns a process exit into an agent turn. A process that
// ends on its own while the daemon is closing (after Close looked at it)
// is not lost: its notice is held for the session's next user turn.
func (m *Manager) notifyExit(rec Process, note ExitNote) {
	if m.deps.Enqueue == nil {
		return
	}
	// Claude Code's <task-notification> (notification.go); the model
	// gets it in Claude Code's system notification frame.
	text := exitNotification(rec, note).XML()
	if m.isClosing() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		m.AddNotice(ctx, rec.SessionID, NoticeShutdown, "[process manager] This background process ended while the sxh daemon was shutting down; no turn was started for it:\n"+text)
		return
	}
	m.enqueue(rec.SessionID, text, SourceSystem, map[string]string{
		MetaKind: KindProcessExit, MetaProcessID: rec.ID,
	})
}

// enqueue delivers an input to the agent, logging failures.
func (m *Manager) enqueue(sessionID, input, source string, meta map[string]string) (string, error) {
	if m.deps.Enqueue == nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id, err := m.deps.Enqueue(ctx, sessionID, input, source, meta)
	if err != nil {
		m.log.Warn("procs: deliver input", "session", sessionID, "kind", meta[MetaKind], "err", err)
	}
	return id, err
}

func quotedName(name string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf(" %q", name)
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}

// Recover reconciles the records with reality after a daemon start:
// processes recorded as running under a shim that survived are adopted
// (StartAdopted then tails them, see adopt.go); other processes recorded
// as running are marked lost (their process group is
// killed when it is verifiably still ours) and monitors that were active
// end with reason lost, each with its durable event. A restart never
// starts a model turn: for each affected session one notice is held
// durably and reaches the agent with the next user-initiated turn. Call
// it once before serving.
func (m *Manager) Recover(ctx context.Context) error {
	running, err := m.deps.Store.RunningProcesses(ctx)
	if err != nil {
		return fmt.Errorf("procs: recover processes: %w", err)
	}
	type lost struct {
		procs []string
		mons  []string
	}
	notices := map[string]*lost{}
	note := func(sessionID string) *lost {
		if notices[sessionID] == nil {
			notices[sessionID] = &lost{}
		}
		return notices[sessionID]
	}
	now := time.Now().UTC()
	for _, rec := range running {
		// A command under a shim kept running (or ended and wrote its
		// status) without the daemon: adopt it (adopt.go).
		if m.adoptable(rec) {
			m.adopt(rec)
			continue
		}
		removeShimFiles(rec.LogPath)
		killed := false
		if !m.cfg.KeepOrphans && m.isOurOrphan(rec) {
			killed = groupOf(*rec).Terminate(recoverKillGrace)
		}
		rec.Status, rec.EndedAt = StatusLost, &now
		rec.Detail = "daemon restart"
		if killed {
			rec.Detail = "daemon restart; surviving process group killed"
		}
		if st, err := os.Stat(rec.LogPath); err == nil {
			rec.OutputBytes = readBase(rec.LogPath) + st.Size()
		}
		payload := map[string]any{
			"process_id": rec.ID, "session_id": rec.SessionID, "reason": string(StatusLost),
			"detail": rec.Detail, "output_bytes": rec.OutputBytes,
		}
		if rec.Name != "" {
			payload["name"] = rec.Name
		}
		if err := m.deps.Store.UpdateProcess(ctx, rec, Event{Type: EventProcessExited, Payload: payload}); err != nil {
			return fmt.Errorf("procs: mark %s lost: %w", rec.ID, err)
		}
		if rec.NotifyOnExit {
			note(rec.SessionID).procs = append(note(rec.SessionID).procs,
				fmt.Sprintf("- process %s%s: %s", rec.ID, quotedName(rec.Name), oneLine(rec.Command, 200)))
		}
	}
	mons, err := m.deps.Store.ActiveMonitors(ctx)
	if err != nil {
		return fmt.Errorf("procs: recover monitors: %w", err)
	}
	for _, mon := range mons {
		mon.State, mon.EndReason, mon.EndedAt = MonitorFailed, ReasonLost, &now
		mon.EndDetail = "daemon restart"
		if err := m.deps.Store.UpdateMonitor(ctx, mon, Event{Type: EventMonitorEnded, Payload: endedPayload(*mon)}); err != nil {
			return fmt.Errorf("procs: mark monitor %s lost: %w", mon.ID, err)
		}
		note(mon.SessionID).mons = append(note(mon.SessionID).mons,
			fmt.Sprintf("- monitor %s %q", mon.ID, mon.Description))
	}
	for sessionID, l := range notices {
		var b strings.Builder
		b.WriteString("[process manager] The sxh daemon restarted since your last turn. Work it was running for this session is gone:\n")
		if len(l.procs) > 0 {
			b.WriteString("Background processes no longer running (their logs are kept):\n" + strings.Join(l.procs, "\n") + "\n")
		}
		if len(l.mons) > 0 {
			b.WriteString("Monitors that ended (reason: lost) and will deliver nothing more:\n" + strings.Join(l.mons, "\n") + "\n")
		}
		b.WriteString("Nothing was restarted automatically. Start it again if it is still needed.")
		if err := m.deps.Store.AddNotice(ctx, sessionID, NoticeLost, b.String()); err != nil {
			return fmt.Errorf("procs: hold lost notice: %w", err)
		}
	}
	return nil
}

// isOurOrphan reports whether the recorded process group is still alive
// and verifiably the one this daemon started (same pid AND same kernel
// start time), so a reused pid is never signalled.
func (m *Manager) isOurOrphan(rec *Process) bool {
	if rec.PGID <= 1 || !execution.GroupAlive(rec.PGID) {
		return false
	}
	if rec.StartTicks == 0 {
		return false // cannot verify: leave it alone
	}
	ticks, ok := execution.ProcessStartTicks(rec.PID)
	if ok {
		return ticks == rec.StartTicks
	}
	// The leader is gone but the group still has members. A group id is
	// only reusable once the group is empty, so it is still ours.
	return true
}

// Close stops the manager: no new processes or deliveries. Running
// process groups are stopped gracefully (SIGTERM, then SIGKILL after the
// grace period) and recorded as killed with detail daemon_shutdown;
// active monitors end with reason daemon_shutdown. No turn is started:
// a notice is held for the session's next user-initiated turn. With
// LeaveOnShutdown the groups keep running and their records stay
// "running" until the next Recover.
func (m *Manager) Close(ctx context.Context) error { return m.closeWith(ctx, false) }

func (m *Manager) closeWith(ctx context.Context, handoff bool) error {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return nil
	}
	m.closing = true
	close(m.quit)
	if handoff {
		close(m.leave)
	}
	procs := make([]*proc, 0, len(m.live))
	for _, p := range m.live {
		if handoff && m.leaveRunning(p) {
			continue // handed over to the next daemon (adopt.go)
		}
		procs = append(procs, p)
	}
	mons := make([]*monitorRT, 0, len(m.monitors))
	for _, mon := range m.monitors {
		mons = append(mons, mon)
	}
	m.mu.Unlock()

	for _, mon := range mons {
		mon.shutdown(!m.cfg.LeaveOnShutdown)
	}
	// Virtual sources (WebSocket monitors) live in the daemon: they end
	// with it whatever the shutdown policy.
	for _, p := range procs {
		p.mu.Lock()
		virt := p.virt
		if virt != nil && !p.exited && !p.stopRequested && !m.cfg.LeaveOnShutdown {
			p.stopRequested, p.stopDetail = true, ReasonDaemonShutdown
		}
		p.mu.Unlock()
		if virt != nil {
			virt.cancel()
		}
	}
	if m.cfg.LeaveOnShutdown {
		// Foreground runs belong to tool calls that end with the daemon;
		// only managed processes are left.
		for _, p := range procs {
			p.mu.Lock()
			managed, grp := p.managed, groupOf(p.rec)
			p.mu.Unlock()
			if !managed {
				_ = grp.Signal(syscall.SIGKILL)
			}
		}
		return nil
	}
	for _, p := range procs {
		p.mu.Lock()
		hold := p.managed && !p.exited && !p.stopRequested && p.rec.NotifyOnExit
		if !p.exited && !p.stopRequested {
			p.stopRequested, p.stopDetail = true, ReasonDaemonShutdown
		}
		rec := p.rec
		p.mu.Unlock()
		if hold {
			m.AddNotice(ctx, rec.SessionID, NoticeShutdown, fmt.Sprintf(
				"[process manager] Background process %s%s (%s) was stopped because the sxh daemon shut down. Its log is kept. Start it again if it is still needed.",
				rec.ID, quotedName(rec.Name), oneLine(rec.Command, 200)))
		}
		_ = groupOf(rec).Signal(syscall.SIGTERM)
	}
	done := make(chan struct{})
	go func() {
		if handoff {
			// Processes left running keep their wait goroutines: wait
			// for the stopped ones only.
			for _, p := range procs {
				<-p.done
			}
		} else {
			m.wg.Wait()
		}
		close(done)
	}()
	// Leaders usually end on SIGTERM at once; descendants that ignore it
	// keep the group alive and get SIGKILL after the grace period.
	anyAlive := func() bool {
		for _, p := range procs {
			p.mu.Lock()
			pgid := p.rec.PGID
			p.mu.Unlock()
			if execution.GroupAlive(pgid) {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(m.cfg.StopGrace)
	for anyAlive() && time.Now().Before(deadline) && ctx.Err() == nil {
		time.Sleep(20 * time.Millisecond)
	}
	for _, p := range procs {
		// p.rec is written by finish when the process ends: read it
		// under p.mu.
		p.mu.Lock()
		g := groupOf(p.rec)
		p.mu.Unlock()
		if g.Alive() {
			_ = g.Signal(syscall.SIGKILL)
		}
	}
	select {
	case <-done:
		return nil
	case <-time.After(m.cfg.WaitDelay + shutdownExtraWait):
		return errors.New("procs: processes did not end after SIGKILL")
	}
}

// SessionLog reports whether path is the output log of a process of the
// session (a file the manager keeps for it outside any workspace; the
// model reads it by the path its notices give).
func (m *Manager) SessionLog(ctx context.Context, sessionID, path string) bool {
	if sessionID == "" || filepath.Dir(filepath.Clean(path)) != filepath.Clean(m.cfg.Dir) {
		return false
	}
	base := filepath.Base(path)
	if !strings.HasSuffix(base, ".log") {
		return false
	}
	rec, err := m.Get(ctx, strings.TrimSuffix(base, ".log"))
	return err == nil && rec.SessionID == sessionID && filepath.Clean(rec.LogPath) == filepath.Clean(path)
}

// groupOf is the process group of a record, checked against a reused id
// (execution.Group; Claude Code 2.1.348 no longer kills an unrelated
// process that got the same PID). The start time identifies the group's
// leader only when the record's process leads it.
func groupOf(rec Process) execution.Group {
	g := execution.Group{ID: rec.PGID}
	if rec.PID == rec.PGID {
		g.Start = rec.StartTicks
	}
	return g
}
