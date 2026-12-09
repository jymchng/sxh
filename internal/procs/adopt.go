package procs

import (
	"context"
	"os"
	"time"
)

// Adoption of shim processes across daemon restarts (ARCH-19, see
// shim.go). A planned restart hands its background commands over
// (Handoff); after a crash they are simply still running. Either way
// the next daemon's Recover adopts every process recorded as running
// whose shim is alive or left its status file, and StartAdopted tails
// each one: new output in its log becomes process.output, and the end
// (the status file, or the shim gone without one) is recorded as for
// a child of this daemon, with the completion notice to the agent.

// adoptPoll is how often an adopted process's log and status are read.
var adoptPoll = 100 * time.Millisecond

// adoptable reports whether a process recorded as running can be
// adopted: it ran under a shim (marker file), was not a monitor's own
// command (monitors do not survive a restart) and its shim still runs or
// recorded the command's end.
func (m *Manager) adoptable(rec *Process) bool {
	if rec.StartedBy == StartedByMonitor {
		return false
	}
	if _, ok := readShimMarker(rec.LogPath); !ok {
		return false
	}
	if _, ok := readShimStatus(rec.LogPath); ok {
		return true
	}
	return shimAlive(*rec)
}

// adopt registers a process a previous daemon started. Its live output
// resumes where the previous daemon stopped delivering it (handover) or
// at the current end of its log (crash: what was delivered is unknown,
// and process.logs serves everything).
func (m *Manager) adopt(rec *Process) {
	end := readBase(rec.LogPath)
	if st, err := os.Stat(rec.LogPath); err == nil {
		end += st.Size()
	}
	from := end
	if mk, _ := readShimMarker(rec.LogPath); mk.Forwarded > 0 && mk.Forwarded <= end {
		from = mk.Forwarded
	}
	_ = writeShimMarker(rec.LogPath, shimMarker{})
	p := &proc{
		m: m, log: viewRingLog(rec.LogPath, from), managed: true, adopted: true, shim: true,
		rec: *rec, subs: map[int]func(string){}, done: make(chan struct{}), lastOutput: time.Now(),
	}
	m.mu.Lock()
	m.live[rec.ID] = p
	m.adopted = append(m.adopted, p)
	m.mu.Unlock()
}

// StartAdopted starts tailing the processes Recover adopted and returns
// how many there are. The application calls it once recovery has
// settled the queues (an adopted command that already ended delivers
// its completion notice now).
func (m *Manager) StartAdopted() int {
	m.mu.Lock()
	list := m.adopted
	m.adopted = nil
	if m.closing {
		m.mu.Unlock()
		return 0
	}
	m.wg.Add(len(list))
	m.mu.Unlock()
	for _, p := range list {
		m.log.Info("procs: background process adopted from the previous daemon", "process", p.rec.ID,
			"session", p.rec.SessionID, "pid", p.rec.PID)
		go m.tailAdopted(p)
		m.watch(p, 0) // its watchdogs start again (watchdog.go)
	}
	return len(list)
}

// tailAdopted delivers an adopted process's new output and records its
// end.
func (m *Manager) tailAdopted(p *proc) {
	defer m.wg.Done()
	t := time.NewTicker(adoptPoll)
	defer t.Stop()
	for {
		m.pumpLog(p)
		st, ok := readShimStatus(p.rec.LogPath)
		if !ok && !shimAlive(p.rec) {
			// The status may have been written just before the shim ended.
			st, ok = readShimStatus(p.rec.LogPath)
			if !ok {
				// The shim was killed (SIGKILL to the group): no status.
				m.pumpLog(p)
				m.finish(p, 128+9, "KILL", "")
				return
			}
		}
		if ok {
			m.pumpLog(p)
			p.log.advance(st.OutputBytes)
			m.finish(p, st.ExitCode, st.Signal, "")
			return
		}
		select {
		case <-m.leave:
			return // handed over again: the next daemon adopts it
		case <-t.C:
		}
	}
}

// pumpLog delivers the output an adopted process wrote since the last
// call (process.output, monitor lines). The log combines both streams,
// so it is delivered as stdout.
func (m *Manager) pumpLog(p *proc) {
	for i := 0; i < 64; i++ {
		c, err := p.log.read(p.log.end(), maxOutputChunk*8)
		if err != nil || len(c.Chunk) == 0 {
			return
		}
		p.mu.Lock()
		p.log.advance(c.NextOffset)
		p.outputLocked("stdout", c.Offset, c.Chunk)
		p.mu.Unlock()
		if c.NextOffset >= c.End {
			return
		}
	}
}

// leaveRunning marks p as handed over to the next daemon when it is a
// background command under a shim (Handoff): it keeps running, the
// next daemon adopts it. Called with m.mu held.
func (m *Manager) leaveRunning(p *proc) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.managed || !(p.shim || p.adopted) || p.exited || p.stopRequested || p.virt != nil || p.rec.StartedBy == StartedByMonitor {
		return false
	}
	p.left = true
	// The next daemon goes on delivering output from here.
	_ = writeShimMarker(p.rec.LogPath, shimMarker{Forwarded: p.log.end()})
	if p.frames != nil {
		_ = p.frames.Close() // the shim keeps logging; EPIPE ends its forwarding
	}
	return true
}

// Handoff stops the manager for a planned restart (the daemon hands
// over to its successor): background commands under a shim keep
// running, with their records "running", for the next daemon to adopt;
// everything else ends as with Close (foreground runs, monitors and
// their commands, processes without a shim).
func (m *Manager) Handoff(ctx context.Context) error { return m.closeWith(ctx, true) }
