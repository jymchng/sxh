package procs

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Watchdogs of a background command (Claude Code 2.1.337, bundle: the
// local shell task module — nJr/zhn, Bhn/Cxr/Axr, Vhn/Lxr/Khn):
//
//   - the interactive-prompt warning: a command whose output has not
//     grown for 45 s and whose last line looks like a prompt ("(y/n)",
//     "Press Enter", …) is reported once: `Background command "<d>"
//     appears to be waiting for interactive input`, with its last output;
//   - the background time limit of a session nobody watches (-p, SDK):
//     the command is stopped at its deadline and reported as killed:
//     `Background command "<d>" was stopped after reaching its background
//     time limit`, with a <note> on starting it again;
//   - the quiet check-in (Claude Code's tengu_silent_heron, 0 = off by
//     default; processes.quiet_checkin): a command silent for the
//     interval is reported as `… is still running after <t>, with no new
//     output for <t>`, the interval doubling after each check-in (at
//     most 16×).
//
// Monitors' own commands are not watched (kind "monitor").

// Trigger kinds of the watchdog notices (MetaKind).
const (
	KindProcessStalled  = "process_stalled"  // waiting for interactive input
	KindProcessCheckin  = "process_checkin"  // quiet check-in
	KindProcessDeadline = "process_deadline" // stopped at its background time limit
)

// DeadlineDetail is the Process.Detail of a command stopped at its
// background time limit.
const DeadlineDetail = "background time limit"

const (
	promptPoll      = 5 * time.Second  // Pn
	promptQuiet     = 45 * time.Second // Nn
	promptTailBytes = 1024             // Ln
	// MinQuietCheckin is the shortest quiet check-in interval (Rxr).
	MinQuietCheckin    = 10 * time.Second
	quietPollMax       = time.Minute // Exr
	quietBackoffCap    = 4           // Hhn
	foregroundMaxBgCap = 2 * time.Hour
)

// promptPatterns is Bn: what the last line of a command waiting for
// input looks like.
var promptPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\(y/n\)`),
	regexp.MustCompile(`(?i)\[y/n\]`),
	regexp.MustCompile(`(?i)\(yes/no\)`),
	regexp.MustCompile(`(?i)\b(?:Do you|Would you|Shall I|Are you sure|Ready to)\b.*\? *$`),
	regexp.MustCompile(`(?i)Press (any key|Enter)`),
	regexp.MustCompile(`(?i)Continue\?`),
	regexp.MustCompile(`(?i)Overwrite\?`),
}

// LooksLikePrompt is Dn: the last line of the output's end matches a
// prompt pattern.
func LooksLikePrompt(tail string) bool {
	t := strings.TrimRight(tail, " \t\r\n\v\f")
	last := t[strings.LastIndexByte(t, '\n')+1:]
	for _, re := range promptPatterns {
		if re.MatchString(last) {
			return true
		}
	}
	return false
}

// StalledHint is kSd.
const StalledHint = "The command is likely blocked on an interactive prompt. Stop this task and re-run with piped input (e.g., `echo y | command`) or a non-interactive flag if one exists."

// DeadlineAtMaxNote is Claude Code 2.1.349's <note> for a command
// stopped at its background time limit when that limit was already the
// longest allowed (D349-41: Claude may keep waiting for a long job that
// is still making progress, or resume it, instead of never restarting).
const DeadlineAtMaxNote = "It already had the longest `timeout` allowed, so do not restart it if it never ends by itself, like a server or a queue worker. Otherwise, restart it only to keep waiting for something that is still making progress or to carry on from where it stopped. Either way, report that it was stopped."

// DeadlineNoteFor is the <note> of a command stopped at its background
// limit: DeadlineAtMaxNote when the limit was the session's maximum,
// DeadlineNote otherwise.
func DeadlineNoteFor(limit, max time.Duration) string {
	if max > 0 && limit >= max {
		return DeadlineAtMaxNote
	}
	return DeadlineNote(max)
}

// DeadlineNote is nfo.deadline, the <note> of a command stopped at its
// background time limit; with a session maximum under two hours it
// names it (ySd).
func DeadlineNote(max time.Duration) string {
	note := "If the work in progress still needs it, start it again with `run_in_background` and a longer `timeout`. If it already had the longest `timeout` allowed, do not restart it. Either way, report that it was stopped."
	if max > 0 && max < foregroundMaxBgCap {
		note += fmt.Sprintf(" The longest `timeout` allowed in this session is %d ms (%d minutes).", max.Milliseconds(), int(math.Round(max.Minutes())))
	}
	return note
}

func procDesc(rec Process) string {
	if rec.Name != "" {
		return rec.Name
	}
	return rec.Command
}

func agentToolUse(rec Process) string {
	if rec.StartedBy == StartedByAgent {
		return rec.CallID
	}
	return ""
}

// stalledNotification is zhn's notice.
func stalledNotification(rec Process, lastOutput string) TaskNotification {
	return TaskNotification{
		TaskID: rec.ID, ToolUseID: agentToolUse(rec), OutputFile: rec.LogPath,
		Summary:  xmlEscape(cutSummary("Background command " + quoteDesc(procDesc(rec)) + " appears to be waiting for interactive input")),
		Trailing: "\nLast output:\n" + lastOutput + "\n\n" + StalledHint,
	}
}

// deadlineNotification is Khn's notice (u5o with stopCause deadline).
func deadlineNotification(rec Process, limit, max time.Duration) TaskNotification {
	return TaskNotification{
		TaskID: rec.ID, ToolUseID: agentToolUse(rec), OutputFile: rec.LogPath, Status: TaskKilled,
		Summary: xmlEscape(cutSummary("Background command " + quoteDesc(procDesc(rec)) + " was stopped after reaching its background time limit")),
		Body:    "\n<note>" + xmlEscape(DeadlineNoteFor(limit, max)) + "</note>",
	}
}

// roundedDuration is hS: a minute or more is rounded to whole minutes.
func roundedDuration(d time.Duration) string {
	if d >= time.Minute {
		d = time.Duration(math.Round(d.Minutes())) * time.Minute
	}
	return DurationText(d)
}

// quietOther is another silent command a check-in speaks for.
type quietOther struct {
	rec   Process
	quiet time.Duration
}

// checkinNotification is Axr's notice for rec, running for ran and
// silent for quiet; next is the silence before the next check-in.
func checkinNotification(rec Process, ran, quiet, next time.Duration, others []quietOther) TaskNotification {
	trailing := "\nThis is a check-in, not a completion. The command may be working quietly, or it may be hung: waiting on a lock, on input, or on a process that will never exit. Find out which before you wait any longer: read its output file and look at its processes. If it is stuck, stop this task and get the work done another way. If it is making progress, or is meant to keep running (a server, a watcher), leave it and end your turn. The next check-in comes after another " + roundedDuration(next) + " of silence."
	if len(others) > 0 {
		trailing += "\nIt speaks for your other background commands too, which get none of their own. Look at any that has been silent for longer than it should:"
		for _, o := range others {
			trailing += fmt.Sprintf("\n- %s \"%s\": no new output for %s, output file %s",
				o.rec.ID, xmlEscape(cutSummary(procDesc(o.rec))), roundedDuration(o.quiet), o.rec.LogPath)
		}
	}
	return TaskNotification{
		TaskID: rec.ID, ToolUseID: agentToolUse(rec), OutputFile: rec.LogPath,
		Summary: xmlEscape(cutSummary(fmt.Sprintf("Background command %s is still running after %s, with no new output for %s",
			quoteDesc(procDesc(rec)), roundedDuration(ran), roundedDuration(quiet)))),
		Trailing: trailing,
	}
}

// watched reports a process the watchdogs look at: a background command
// the agent is told about, not a monitor's.
func watched(rec Process) bool {
	return rec.NotifyOnExit && rec.StartedBy != StartedByMonitor
}

// watch starts the watchdogs of a process that just became a managed
// background command (started in the background, promoted or adopted).
// requested is the call's `timeout` (0 = none).
func (m *Manager) watch(p *proc, requested time.Duration) {
	rec := p.snapshot()
	if !watched(rec) || p.virt != nil {
		return
	}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return
	}
	m.bg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.bg.Done()
		m.watchPrompt(p)
	}()
	if m.deps.BackgroundDeadline != nil {
		if limit, max := m.deps.BackgroundDeadline(rec.SessionID, requested); limit > 0 {
			at := rec.StartedAt.Add(limit)
			if rec.Promoted {
				at = time.Now().Add(limit)
			}
			p.mu.Lock()
			p.deadlineAt = at
			p.mu.Unlock()
			m.mu.Lock()
			closing := m.closing
			if !closing {
				m.bg.Add(1)
			}
			m.mu.Unlock()
			if !closing {
				go func() {
					defer m.bg.Done()
					m.watchDeadline(p, at, limit, max)
				}()
			}
		}
	}
}

// watchPromoted is watch for a foreground run that moved to the
// background; extra is added to the default limit (Claude Code: a
// command moved so a message can be read keeps its call's timeout on top
// of the background default).
func (m *Manager) watchPromoted(p *proc, extra time.Duration) {
	if extra <= 0 || m.deps.BackgroundDeadline == nil {
		m.watch(p, 0)
		return
	}
	rec := p.snapshot()
	limit, _ := m.deps.BackgroundDeadline(rec.SessionID, 0)
	if limit <= 0 {
		m.watch(p, 0)
		return
	}
	m.watch(p, extra+limit)
}

// watchPrompt is nJr: every poll, a command whose output did not grow
// for promptQuiet and ends in a prompt is reported, once.
func (m *Manager) watchPrompt(p *proc) {
	poll, quietAfter := m.cfg.PromptPoll, m.cfg.PromptQuiet
	t := time.NewTicker(poll)
	defer t.Stop()
	var size int64
	last := time.Now()
	for {
		select {
		case <-m.quit:
			return
		case <-p.done:
			return
		case <-t.C:
		}
		p.mu.Lock()
		end, over := p.log.end(), p.exited || p.stopRequested
		rec := p.rec
		p.mu.Unlock()
		if over {
			return
		}
		if end > size {
			size, last = end, time.Now()
			continue
		}
		if time.Since(last) < quietAfter {
			continue
		}
		from := end - promptTailBytes
		if from < 0 {
			from = 0
		}
		chunk, err := p.log.read(from, promptTailBytes)
		if err != nil {
			continue
		}
		tail := string(chunk.Chunk)
		if !LooksLikePrompt(tail) {
			last = time.Now()
			continue
		}
		m.enqueue(rec.SessionID, stalledNotification(rec, strings.TrimRight(tail, " \t\r\n\v\f")).XML(), SourceSystem, map[string]string{
			MetaKind: KindProcessStalled, MetaProcessID: rec.ID,
		})
		return
	}
}

// watchDeadline is Lxr: at the deadline a command still running is
// stopped and reported.
func (m *Manager) watchDeadline(p *proc, at time.Time, limit, max time.Duration) {
	timer := time.NewTimer(time.Until(at))
	defer timer.Stop()
	select {
	case <-m.quit:
		return
	case <-p.done:
		return
	case <-timer.C:
	}
	p.mu.Lock()
	over := p.exited || p.stopRequested || !p.managed
	id := p.rec.ID
	p.mu.Unlock()
	if over || m.isClosing() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.cfg.StopGrace+m.cfg.WaitDelay+shutdownExtraWait+5*time.Second)
	rec, err := m.Stop(ctx, id, "", DeadlineDetail)
	cancel()
	if err != nil || rec == nil {
		m.log.Warn("procs: stop at the background deadline failed", "process", id, "err", err)
		return
	}
	if rec.Detail != DeadlineDetail {
		return // it ended, or was stopped by someone else, first
	}
	m.log.Info(fmt.Sprintf("LocalShellTask %s: stopped at its %dms background deadline", id, limit.Milliseconds()), "session", rec.SessionID)
	m.enqueue(rec.SessionID, deadlineNotification(*rec, limit, max).XML(), SourceSystem, map[string]string{
		MetaKind: KindProcessDeadline, MetaProcessID: rec.ID,
	})
}

// quietOwner is the check-in state of one session (vxr).
type quietOwner struct {
	checkins      int
	lastCheckinAt time.Time
}

type quietState struct {
	mu     sync.Mutex
	owners map[string]*quietOwner
}

// startQuietCheckins runs the quiet check-in poll until Close when
// QuietCheckin is set.
func (m *Manager) startQuietCheckins() {
	every := m.cfg.QuietCheckin
	if every <= 0 {
		return
	}
	poll := every / 4
	if poll > quietPollMax {
		poll = quietPollMax
	}
	if poll <= 0 {
		poll = time.Millisecond
	}
	go func() {
		t := time.NewTicker(poll)
		defer t.Stop()
		for {
			select {
			case <-m.quit:
				return
			case now := <-t.C:
				m.QuietCheckins(now)
			}
		}
	}()
}

// QuietCheckins is Axr for every session at now: it returns how many
// check-ins it sent. The poll calls it; tests call it directly.
func (m *Manager) QuietCheckins(now time.Time) int {
	every := m.cfg.QuietCheckin
	if every <= 0 || m.isClosing() {
		return 0
	}
	type item struct {
		rec   Process
		quiet time.Time
	}
	bySession := map[string][]item{}
	m.mu.Lock()
	for _, p := range m.live {
		p.mu.Lock()
		if p.managed && !p.exited && !p.stopRequested && p.virt == nil && watched(p.rec) {
			bySession[p.rec.SessionID] = append(bySession[p.rec.SessionID], item{rec: p.rec, quiet: p.lastOutput})
		}
		p.mu.Unlock()
	}
	m.mu.Unlock()
	sent := 0
	m.quiet.mu.Lock()
	defer m.quiet.mu.Unlock()
	if m.quiet.owners == nil {
		m.quiet.owners = map[string]*quietOwner{}
	}
	for id := range m.quiet.owners {
		if len(bySession[id]) == 0 {
			delete(m.quiet.owners, id)
		}
	}
	for sessionID, items := range bySession {
		o := m.quiet.owners[sessionID]
		if o == nil {
			o = &quietOwner{}
			m.quiet.owners[sessionID] = o
		}
		var submit time.Time
		if m.deps.LastUserInput != nil {
			submit = m.deps.LastUserInput(sessionID)
		}
		// A command the user has written after is no longer watched;
		// their message also starts the check-in count again.
		if submit.After(o.lastCheckinAt) {
			o.checkins = 0
		}
		kept := items[:0]
		for _, it := range items {
			if !submit.After(it.rec.StartedAt) {
				kept = append(kept, it)
			}
		}
		items = kept
		threshold := every << min(o.checkins, quietBackoffCap)
		pick := -1
		for i, it := range items {
			since := it.quiet
			if o.lastCheckinAt.After(since) {
				since = o.lastCheckinAt
			}
			if now.Sub(since) >= threshold {
				pick = i
				break
			}
		}
		if pick < 0 || (!submit.IsZero() && now.Sub(submit) < every) {
			continue
		}
		if m.deps.SessionBusy != nil && m.deps.SessionBusy(sessionID) {
			continue // a turn runs or waits: it will look itself
		}
		if o.pending(m) {
			continue
		}
		z := items[pick]
		var others []quietOther
		for i, it := range items {
			if i != pick {
				others = append(others, quietOther{rec: it.rec, quiet: now.Sub(it.quiet)})
			}
		}
		next := every << min(o.checkins+1, quietBackoffCap)
		quiet := now.Sub(z.quiet)
		turnID, err := m.enqueue(sessionID, checkinNotification(z.rec, now.Sub(z.rec.StartedAt), quiet, next, others).XML(), SourceSystem, map[string]string{
			MetaKind: KindProcessCheckin, MetaProcessID: z.rec.ID,
		})
		if err != nil {
			continue
		}
		o.lastCheckinAt, o.checkins = now, o.checkins+1
		_ = turnID
		sent++
		m.log.Debug(fmt.Sprintf("LocalShellTask %s: quiet check-in #%d for %d command(s) after %dms of silence", z.rec.ID, o.checkins, len(items), quiet.Milliseconds()))
	}
	return sent
}

// pending is reserved for a queued check-in that has not been read: the
// session-busy test already covers it (a queued check-in is a queued
// turn).
func (o *quietOwner) pending(*Manager) bool { return false }
