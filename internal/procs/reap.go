package procs

import (
	"context"
	"fmt"
	"time"
)

// Idle-process reaping (BG-08). The policy is explicit and off by
// default: sxh never kills a background process on its own unless
// processes.idle_reap_after is set. With it, a managed process that has
// written no output for that long (and is not watched by an active
// monitor, whose deadline already bounds it) is stopped like a user
// stop (SIGTERM, then SIGKILL after the grace period). Its record ends
// killed with detail "reaped: idle for <d>", the reap is logged, and a
// notice is held for the session's next user turn (a reap never starts
// a turn).

// ReapedDetailPrefix starts the Process.Detail of a reaped process.
const ReapedDetailPrefix = "reaped: idle for "

// NoticeReaped is the held-notice kind of a reaped process.
const NoticeReaped = "reaped"

// reapPeriod is how often the reaper looks for idle processes.
func reapPeriod(after time.Duration) time.Duration {
	p := after / 4
	if p < 50*time.Millisecond {
		p = 50 * time.Millisecond
	}
	if p > 30*time.Second {
		p = 30 * time.Second
	}
	return p
}

// startReaper runs the reaper until Close when IdleReapAfter is set.
func (m *Manager) startReaper() {
	if m.cfg.IdleReapAfter <= 0 {
		return
	}
	m.log.Info("procs: idle reaping on", "idle_reap_after", m.cfg.IdleReapAfter.String())
	go func() {
		t := time.NewTicker(reapPeriod(m.cfg.IdleReapAfter))
		defer t.Stop()
		for {
			select {
			case <-m.quit:
				return
			case now := <-t.C:
				m.ReapIdle(now)
			}
		}
	}()
}

// idleCandidates returns the managed, running processes that have been
// quiet for at least IdleReapAfter at now.
func (m *Manager) idleCandidates(now time.Time) []Process {
	watched := map[string]bool{}
	for _, rt := range m.activeMonitors("") {
		watched[rt.snapshot().ProcessID] = true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Process
	for _, p := range m.live {
		p.mu.Lock()
		quiet := now.Sub(p.lastOutput)
		ok := p.managed && !p.exited && !p.stopRequested && p.virt == nil && quiet >= m.cfg.IdleReapAfter
		rec := p.rec
		p.mu.Unlock()
		if ok && !watched[rec.ID] {
			out = append(out, rec)
		}
	}
	return out
}

// ReapIdle stops the processes idle at now and returns how many it
// stopped. The reaper calls it on its tick; tests call it directly.
func (m *Manager) ReapIdle(now time.Time) int {
	if m.cfg.IdleReapAfter <= 0 || m.isClosing() {
		return 0
	}
	n := 0
	for _, rec := range m.idleCandidates(now) {
		idle := m.cfg.IdleReapAfter.Round(time.Second).String()
		detail := ReapedDetailPrefix + idle + " (processes.idle_reap_after)"
		m.log.Info("procs: reaping idle process", "process", rec.ID, "session", rec.SessionID,
			"name", rec.Name, "idle_reap_after", idle, "command", oneLine(rec.Command, 200))
		ctx, cancel := context.WithTimeout(context.Background(), m.cfg.StopGrace+m.cfg.WaitDelay+shutdownExtraWait+5*time.Second)
		out, err := m.Stop(ctx, rec.ID, "", detail)
		cancel()
		if err != nil {
			m.log.Warn("procs: reap idle process", "process", rec.ID, "err", err)
			continue
		}
		n++
		m.AddNotice(context.Background(), rec.SessionID, NoticeReaped, fmt.Sprintf(
			"[process manager] Background process %s%s (%s) was stopped because it wrote no output for %s (idle reaping, processes.idle_reap_after). Its output is kept in %s: read it with Read. Start it again if it is still needed.",
			out.ID, quotedName(out.Name), oneLine(out.Command, 200), idle, out.LogPath))
	}
	return n
}
