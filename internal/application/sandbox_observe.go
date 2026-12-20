package application

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/sandbox"
)

// sandboxObserver is the daemon's end of the monitor of refused file
// writes (sandbox/observe_linux.go): a Unix socket bound into every
// sandbox. A sandboxed command's observer connects, names its run and
// sends one line per write the sandbox's mounts refused; each becomes a
// violation "deny <syscall> <path>" of the run's session.
type sandboxObserver struct {
	m *shellModule
	// path and ln: the socket (Linux). logSuffix and stopLog: the
	// system log's follower (macOS).
	path      string
	ln        net.Listener
	logSuffix string
	stopLog   func()

	mu   sync.Mutex
	runs map[string]*observedRun
}

// observedRun is one sandboxed command the observer expects.
type observedRun struct {
	sessionID, command string
	ignore             map[string][]string
	// open counts its connections; idle is closed while none is open.
	open int
	idle chan struct{}
}

// maxObservedLine bounds one line of the socket.
const maxObservedLine = 16 << 10

// newSandboxTag names one sandboxed run.
func newSandboxTag() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// observerFor starts the monitor's socket on first use (nil where the
// platform has no monitor or the socket cannot be made).
func (m *shellModule) observerFor() *sandboxObserver {
	sb := m.sb
	if sandbox.LogMonitorSupported() {
		return m.logObserver()
	}
	if !sandbox.ObserveSupported() {
		return nil
	}
	root, err := sb.privateRoot()
	if err != nil {
		return nil
	}
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.observer != nil {
		return sb.observer
	}
	path := filepath.Join(root, "observe.sock")
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		m.s.log.Warn("sandbox: violation monitor", "error", err.Error())
		return nil
	}
	_ = os.Chmod(path, 0o600)
	o := &sandboxObserver{m: m, path: path, ln: ln, runs: map[string]*observedRun{}}
	sb.observer = o
	go o.serve()
	return o
}

// logObserver starts the follower of the system log on first use.
func (m *shellModule) logObserver() *sandboxObserver {
	sb := m.sb
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.observer != nil {
		return sb.observer
	}
	if sb.observerFailed {
		return nil
	}
	o := &sandboxObserver{m: m, logSuffix: "_" + newSandboxTag() + "_SXH", runs: map[string]*observedRun{}}
	stop, err := sandbox.StartLogMonitor(o.logSuffix, func(line, tag string) {
		o.mu.Lock()
		run := o.runs[tag]
		o.mu.Unlock()
		if run != nil {
			m.recordViolation(run.sessionID, line, run.command, tag, run.ignore)
		}
	})
	if err != nil {
		sb.observerFailed = true
		m.s.log.Warn("sandbox: violation monitor", "error", err.Error())
		return nil
	}
	o.stopLog = stop
	sb.observer = o
	return o
}

func (o *sandboxObserver) close() {
	if o.ln != nil {
		_ = o.ln.Close()
	}
	if o.stopLog != nil {
		o.stopLog()
	}
}

// expect registers a run before its command starts.
func (o *sandboxObserver) expect(tag, sessionID, command string, ignore map[string][]string) {
	idle := make(chan struct{})
	close(idle)
	o.mu.Lock()
	o.runs[tag] = &observedRun{sessionID: sessionID, command: command, ignore: ignore, idle: idle}
	o.mu.Unlock()
}

// forget drops a run once its command has ended and its result is made.
func (o *sandboxObserver) forget(tag string) {
	o.mu.Lock()
	delete(o.runs, tag)
	o.mu.Unlock()
}

// wait gives the observer of an ended command a moment to hand in its
// last lines: the command's process is gone, its connection closes right
// behind it.
func (o *sandboxObserver) wait(tag string) {
	o.mu.Lock()
	r := o.runs[tag]
	var idle chan struct{}
	if r != nil {
		idle = r.idle
	}
	o.mu.Unlock()
	if idle == nil {
		return
	}
	if o.stopLog != nil {
		// The system log trails the command by a moment.
		time.Sleep(100 * time.Millisecond)
		return
	}
	select {
	case <-idle:
	case <-time.After(500 * time.Millisecond):
	}
}

func (o *sandboxObserver) serve() {
	for {
		c, err := o.ln.Accept()
		if err != nil {
			return
		}
		go o.handle(c)
	}
}

func (o *sandboxObserver) handle(c net.Conn) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 4096), maxObservedLine)
	var run *observedRun
	var tag string
	defer func() {
		if run == nil {
			return
		}
		o.mu.Lock()
		if run.open--; run.open == 0 {
			close(run.idle)
		}
		o.mu.Unlock()
	}()
	for sc.Scan() {
		var line struct {
			Tag     string `json:"tag"`
			Syscall string `json:"syscall"`
			Path    string `json:"path"`
			Error   string `json:"observe_init_error"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		switch {
		case run == nil:
			if line.Tag == "" {
				return
			}
			o.mu.Lock()
			run, tag = o.runs[line.Tag], line.Tag
			if run != nil {
				if run.open == 0 {
					run.idle = make(chan struct{})
				}
				run.open++
			}
			o.mu.Unlock()
			if run == nil {
				return // not a run of this daemon
			}
		case line.Error != "":
			o.m.s.log.Debug("sandbox: violation monitor not installed", "error", line.Error)
		case line.Path != "" && filepath.IsAbs(line.Path):
			name := line.Syscall
			if name == "" {
				name = "syscall"
			}
			// Claude Code 2.1.351's Linux sandbox reports no refused
			// file operation: not to the model, and no "⧈ Sandbox
			// blocked" notice (live, TUI: a refused write shows the
			// command's own error only). The observer's line is kept
			// for sandbox.status and not announced.
			o.m.recordViolationAs(run.sessionID, "deny "+name+" "+filepath.Clean(line.Path), run.command, tag, run.ignore, false)
		}
	}
}
