package app

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/modelpick"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Agent hub glue (HUB-*): opening the hub (←, /agents-hub, `sxh
// agents`), polling session.overview (or session.list + permission.list),
// running the hub's intents, and switching the conversation view between
// sessions while keeping each one's draft and scroll position.

// hubState is per-model hub state.
type hubState struct {
	// clearedHeld maps a /clear's new session to the old one when the
	// agents view had opened before the /clear (Claude Code's background
	// job keeps its row: hub.Options.ClearedHeld).
	clearedHeld map[string]string
	// keySeq numbers key presses; keyAt and prevKeyAt are when the last
	// two came (wall clock). leftPend is the keySeq of a ← waiting for
	// its solo test (0: none); leftBtw: it came from the /btw pane.
	keySeq            int
	keyAt, prevKeyAt  time.Time
	leftPend          int
	leftBtw, leftWait bool
	pollAt            time.Time // next poll (zero: due now)
	inflight          bool
	again             bool      // a feed event arrived during the read in flight
	bgPollAt          time.Time // background poll for the footer (needs you)
	parked            map[string]*parkedSession
	errBackoff        time.Duration
	prefs             hub.Prefs // the hub choices when no state directory is set (tests)
	// viaHub are the sessions this client reached through a hub: a hub
	// opened from one of them shows no `Your session moved to the
	// background` notice (Claude Code shows it for the session the
	// client started in only).
	viaHub map[string]bool
	// movedBg are the sessions this client moved to the background by
	// opening the agents view from them (moveToBackground): Ctrl+C
	// twice in one shows the view again (stillRunningHub).
	movedBg map[string]bool
	// drafts are the sessions with a saved draft, as read at draftsAt
	// (hasDraft).
	drafts   map[string]bool
	draftsAt time.Time
	// movedAt is when this client first opened the agents view from
	// each session (hub.Options.MovedAt).
	movedAt map[string]time.Time
	// viewMode is the permission mode of the agents view: that of the
	// session it was first opened from (not of one opened from it).
	viewMode    string
	viewModeSet bool
	// held: the agents view opened in this client (or it started in
	// one): Claude Code's session is then held by its background
	// service, and the /btw pane shows `← for agents` and takes ← to
	// the agents view (2.1.337 btw pane: Re = Gt() && !sr(), Gt() is
	// H6()==="bg").
	held bool
	// jobAttached is the shell job session this client attached to as
	// controller for its open output view ("" when none).
	jobAttached string
	// jobIn is the input typed in the output view that is not sent yet,
	// jobCols and jobRows a size not sent yet; jobSending: a
	// session.shell_input call is on its way (one at a time, so the
	// job reads the keys in the order they were typed).
	// ended is the session that leaving the hub ended (a session that
	// never got a prompt, HUB-33): the exit line does not name it.
	ended string
	// last is the newest overview this client read (lastAt: when;
	// lastFallback: session.list data), hub open or not: a hub that
	// opens shows its rows on its first frame (OWN-121). agentsAsked:
	// the hub's agent.definitions.list is on its way.
	last         []hub.Entry
	lastAt       time.Time
	lastFallback bool
	lastOK       bool
	agentsAsked  bool
	// pre: the launch's overview request the next poll waits for in
	// place of its own (`sxh agents`).
	pre              *HubOverview
	jobIn            string
	jobCols, jobRows int
	jobSending       bool
}

type parkedSession struct {
	s     *state.Session
	tr    *transcript.Model
	draft *composer.Draft
}

// agentsHintFor is how long a new session's footer shows `← for agents`
// (Claude Code: about ten seconds, other sessions or not).
var agentsHintFor = 10 * time.Second

func hubUI(m *Model) *hubState {
	s := feature[hubState](m, "tui5.hub")
	if s.parked == nil {
		s.parked = map[string]*parkedSession{}
	}
	return s
}

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		hubUI(m)
		foot(m).showUntil = m.now.Add(agentsHintFor)
		if m.o.Hub {
			return m.openHub(true)
		}
		return nil
	})
	commands.Register(&commands.Command{
		Name: "hub", Description: "Open the agent hub (all sessions)",
		Run: func(h commands.Host, args string) tea.Cmd {
			return h.(host).m.openHub(false)
		},
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		st := hubUI(m)
		h := m.hub()
		if h == nil {
			if m.gate(string(daemonlink.GateOverview)) && !st.inflight {
				if st.bgPollAt.IsZero() {
					return m.now
				}
				return st.bgPollAt
			}
			return time.Time{}
		}
		var ds []time.Time
		if !st.inflight {
			if st.pollAt.IsZero() {
				return m.now
			}
			ds = append(ds, st.pollAt)
		}
		if t := h.NextFrame(m.now); !t.IsZero() {
			ds = append(ds, t)
		}
		var first time.Time
		for _, d := range ds {
			if first.IsZero() || d.Before(first) {
				first = d
			}
		}
		return first
	})
	RegisterFrameHook(func(m *Model) tea.Cmd {
		st := hubUI(m)
		if st.inflight {
			if m.hub() != nil {
				// The "@" menu's agents go with an overview (pollHub).
				// The view may open while an overview asked for in the
				// background is on its way: its own first one is then
				// seconds away, and the menu had no agents until it
				// came (found by the scenario
				// TestHubTaskForAnAgentRunsAsIt on a busy machine).
				// They are asked for now.
				return m.hubAgents()
			}
			return nil
		}
		if h := m.hub(); h != nil {
			if st.pollAt.IsZero() || !m.now.Before(st.pollAt) {
				return m.pollHub()
			}
			// The peeked row left the list and the selection, with the
			// peek, moved to the row that took its place: load that peek.
			// Never beside an overview: it would count the peek's own
			// short attachment as another client (HUB-05 ` ● n`).
			if id := h.TakePeekWanted(); id != "" {
				return m.peek(id)
			}
			return nil
		}
		if m.gate(string(daemonlink.GateOverview)) && (st.bgPollAt.IsZero() || !m.now.Before(st.bgPollAt)) {
			return m.pollHub()
		}
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(hubPollMsg); !ok {
			return nil
		}
		return func(m *Model, _ tea.Msg) tea.Cmd {
			st := hubUI(m)
			if m.hub() == nil {
				return nil
			}
			if st.inflight || (!st.pollAt.IsZero() && m.now.Before(st.pollAt)) {
				// An overview asked for before the view opened is on its
				// way, or just came: it brings no agents with it.
				return m.hubAgents()
			}
			return m.pollHub()
		}
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case hub.RefreshIntent, hub.AttachIntent, hub.PeekIntent, hub.DispatchIntent, hub.ReplyIntent,
			hub.DecideIntent, hub.StopIntent, hub.DeleteIntent, hub.ArchiveIntent, hub.TerminateIntent, hub.ForkIntent, hub.LeaveIntent, hubDecidedMsg,
			hub.AttachChildIntent, hub.TreeIntent, hub.RenameIntent, hub.DeleteManyIntent, hub.SessionsIntent,
			hub.ApprovalsIntent, hub.PrefsIntent, hub.QuestionIntent,
			hub.OpenJobIntent, hub.JobInputIntent, hub.CloseJobIntent, jobOutputMsg:
		default:
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.hubIntent(msg) }
	})
}

// hub returns the open hub, if any.
func (m *Model) hub() *hub.Hub {
	h, _ := m.dlg.Get(hub.ID).(*hub.Hub)
	return h
}

// openHub pushes the hub screen (root: it is the first screen and Esc
// quits). Its command marks the session it was opened from a background
// one (moveToBackground).
func (m *Model) openHub(root bool) tea.Cmd { return m.openHubWith(root, false) }

// stillRunningHub is Ctrl+C twice in a session that moved to the
// background (the agents view was opened from it): Claude Code 2.1.358
// shows the agents view with `session still running` in place of
// leaving. It reports false for any other session.
func (m *Model) stillRunningHub() (tea.Cmd, bool) {
	if m.hub() != nil || m.o.Hub || !hubUI(m).movedBg[m.s.ID()] || m.agentViewOff() != "" {
		return nil, false
	}
	return m.openHubWith(false, true), true
}

func (m *Model) openHubWith(root, stillRunning bool) tea.Cmd {
	if m.hub() != nil {
		return nil
	}
	if why := m.agentViewOff(); why != "" {
		m.toasts.Show("Agent view "+why, m.now, 6*time.Second)
		return nil
	}
	m.unfocusFooter()
	hubUI(m).held = true
	title := m.s.Info().Name
	if title == "" {
		title = m.s.ID()
	}
	// The header names what new sessions start with, as Claude Code
	// 2.1.341's agents view does: the default model (model.list's) and
	// its effort (the saved one, else the model's default).
	model := m.newSessionModelID()
	mode := m.s.PermissionMode()
	if root && m.o.HubHolder != "" && !m.o.HubModeGiven && mode != "bypassPermissions" && mode != "dontAsk" {
		// Plain `sxh agents`: the view has no mode of its own, new
		// sessions start in the configured one (Claude Code 2.1.358,
		// live: no mode in the footer; `agents --permission-mode auto`
		// shows `⏵⏵ auto mode ·`). A mode that skips the questions is
		// always shown.
		mode = ""
	}
	// The view keeps its mode: the one of the session it was first
	// opened from. Claude Code 2.1.358 (live): after a session in auto
	// mode was opened from a view in manual mode and left again with ←,
	// a task typed in the view still starts in manual mode. sxh took
	// the mode of the session just left, so the task started in auto.
	if vs := hubUI(m); !root && vs.viaHub[m.s.ID()] && vs.viewModeSet {
		mode = vs.viewMode
	} else {
		vs.viewMode, vs.viewModeSet = mode, true
	}
	o := hub.Options{
		Workspace: m.s.Info().WorkspacePath, Model: model, Version: m.o.Version,
		DaemonVersion: m.o.Caps.Version, CanSubmit: m.o.Role.CanSubmit(), CanApprove: m.o.Role.CanApprove(),
		Root: root, Live: m.feedLive(), Motion: m.o.Motion, Prefs: m.loadHubPrefs(),
		Effort: m.newSessionEffort(model), Mode: mode,
		ModelName: m.hubModelName, EffortFor: m.newSessionEffort,
		Models: m.hubPickModels(), CanFast: m.gate(gateFastMode), Fast: m.newSessionFast(),
		CanCommand: m.gate(gateHubCommands),
		CanShell:   m.gate(string(daemonlink.GateShell)), CanWorktree: m.gate(string(daemonlink.GateWorktreeSessions)) || m.bgIsolates(),
		NameSource:     m.gate(string(daemonlink.GateNameSource)),
		BackgroundJobs: m.gate(string(daemonlink.GateOverviewBackgroundJob)), HasDraft: m.hasDraft,
		Intent:       m.gate(string(daemonlink.GateOverview)) && m.gate(string(daemonlink.GateOverviewIntent)),
		Terminal:     m.gate(string(daemonlink.GateShellTerminal)),
		Working:      m.gate(string(daemonlink.GateOverview)) && m.gate(string(daemonlink.GateOverviewWorking)),
		Moved:        !root && !m.o.Hub && !hubUI(m).viaHub[m.s.ID()],
		StillRunning: stillRunning,
		Home:         m.o.Term.Home,
	}
	o.DefaultToAgents = m.prefs.Bool(prefs.DefaultToAgents, false)
	o.Commands = m.hubMenuCommands
	if o.Workspace == "" {
		o.Workspace = m.o.Workspace
	}
	if !root {
		o.CameFrom, o.CameFromTitle = m.s.ID(), title
		o.ClearedHeld = hubUI(m).clearedHeld[m.s.ID()]
	}
	o.Attached, o.Holder = m.s.ID(), m.o.HubHolder
	st := hubUI(m)
	if o.Moved {
		if st.movedAt == nil {
			st.movedAt = map[string]time.Time{}
		}
		if st.movedAt[m.s.ID()].IsZero() {
			st.movedAt[m.s.ID()] = m.now
		}
		o.MovedAt = st.movedAt[m.s.ID()]
	}
	if len(st.movedAt) > 0 {
		o.MovedEarlier = map[string]time.Time{}
		for id, at := range st.movedAt {
			if id != m.s.ID() {
				o.MovedEarlier[id] = at
			}
		}
	}
	h := hub.New(o)
	// The rows this client knows are on the hub's first frame, as
	// Claude Code's agents view draws its list with its first frame:
	// the overview the launch read for `sxh agents`, else the newest
	// one the session's footer read. The overview asked for below
	// replaces them.
	pre := m.o.HubOverview
	m.o.HubOverview = nil
	seeded := false
	switch {
	case root && pre != nil && pre.Ready():
		if entries, err := pre.Wait(); err == nil {
			h.Seed(entries, m.now, false)
			st.last, st.lastAt, st.lastFallback, st.lastOK = entries, m.now, false, true
			seeded = true
		}
		pre = nil
	case st.lastOK:
		h.Seed(st.last, m.now, st.lastFallback)
	}
	m.dlg.Push(h)
	// The overview is due now (pollAt zero), and taken from the
	// launch's request when that is still on its way. It is asked for
	// with the key (hubPollMsg), not one frame later: a frame is at
	// least anim.MinInterval away.
	st.pollAt, st.agentsAsked, st.pre = time.Time{}, false, pre
	var cmds []tea.Cmd
	if o.Moved {
		if bgSeed(m.s, "") {
			// It has something to carry on: a background job from
			// now on, as in Claude Code (stillRunningHub).
			if st.movedBg == nil {
				st.movedBg = map[string]bool{}
			}
			st.movedBg[m.s.ID()] = true
		}
		cmds = append(cmds, m.moveToBackground())
	}
	if seeded && m.feedWanted() {
		// Read a moment ago: the feed's opening asks again, once it
		// can tell what changes after it (feedMsg).
		st.pollAt = m.now.Add(feedDebounce)
	} else {
		cmds = append(cmds, func() tea.Msg { return hubPollMsg{} })
	}
	return tea.Batch(cmds...)
}

// hubPollMsg asks for the overview that is due, without waiting for the
// next frame.
type hubPollMsg struct{}

// moveToBackground marks the session the agents view was opened from a
// background session, as Claude Code 2.1.351 makes the REPL it leaves a
// background job ("Your session moved to the background"): its turns
// are classified at their end (the job state its row follows), and with
// bg_isolation "none" it keeps editing the checkout it was in (Claude
// Code's `bgIsolation: "none"` for a session from the REPL). A session
// without a conversation is left alone (Claude Code ends it).
func (m *Model) moveToBackground() tea.Cmd {
	sid := m.sid()
	if sid == "" || !m.bgIsolates() || !m.gate("session_bg_isolation") || !bgSeed(m.s, "") || m.s.Config("background") == "true" {
		return nil
	}
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		_, _ = link.Configure(ctx, sid, map[string]any{"background": "true", "bg_isolation": "none"})
		return nil
	}
}

// HubOverview is a session.overview the launch asked for before the
// screen started (`sxh agents`, OWN-121): the hub shows it on its first
// frame when it is there, and waits for it in place of a second request
// when it is not.
type HubOverview struct {
	done    chan struct{}
	entries []hub.Entry
	err     error
}

// ReadHubOverview asks for the overview on its own goroutine.
func ReadHubOverview(ctx context.Context, link daemonlink.Link) *HubOverview {
	p := &HubOverview{done: make(chan struct{})}
	go func() {
		defer close(p.done)
		var r struct {
			Sessions []hub.Entry `json:"sessions"`
		}
		p.err = link.Call(ctx, "session.overview", map[string]any{}, &r)
		p.entries = r.Sessions
	}()
	return p
}

// Ready reports an answer that arrived.
func (p *HubOverview) Ready() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// WaitFor waits up to d for the answer and reports whether it is there.
func (p *HubOverview) WaitFor(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-p.done:
		return true
	case <-t.C:
		return false
	}
}

// Wait returns the answer.
func (p *HubOverview) Wait() ([]hub.Entry, error) {
	<-p.done
	return p.entries, p.err
}

// pollHub reads the overview (or the session list fallback).
func (m *Model) pollHub() tea.Cmd {
	st := hubUI(m)
	pre := st.pre
	st.pre = nil
	return m.pollHubWith(pre)
}

// hubAgents reads the "@" agents of the open hub, once per hub
// (agent.definitions.list), beside the overview: the list of sessions
// does not wait for the discovery of the agent files (OWN-121).
func (m *Model) hubAgents() tea.Cmd {
	st := hubUI(m)
	h := m.hub()
	if h == nil || !h.WantsAgents() || st.agentsAsked || !m.gate(string(daemonlink.GateAgentDefinitions)) {
		return nil
	}
	st.agentsAsked = true
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return async(func() func(*Model) tea.Cmd {
		var res struct {
			Definitions []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"definitions"`
		}
		var agents []composer.Mention
		if link.Call(ctx, "agent.definitions.list", map[string]any{"session_id": sid}, &res) == nil {
			agents = []composer.Mention{}
			for _, d := range res.Definitions {
				agents = append(agents, composer.Mention{Kind: composer.MentionAgent, Value: "agent-" + d.Name, Label: d.Name, Description: firstLine(d.Description)})
			}
		}
		return func(m *Model) tea.Cmd {
			// A failed read is asked for again with the next overview.
			hubUI(m).agentsAsked = false
			if h := m.hub(); h != nil && agents != nil {
				h.SetAgents(agents)
			}
			return nil
		}
	})
}

// pollHubWith is pollHub taking the answer of pre, an overview already
// asked for, when there is one.
func (m *Model) pollHubWith(pre *HubOverview) tea.Cmd {
	st := hubUI(m)
	st.inflight = true
	link, ctx := m.o.Link, m.ctx
	overview := m.gate(string(daemonlink.GateOverview))
	return tea.Batch(m.hubAgents(), async(func() func(*Model) tea.Cmd {
		var entries []hub.Entry
		var err error
		if pre != nil {
			entries, err = pre.Wait()
		} else if overview {
			var r struct {
				Sessions []hub.Entry `json:"sessions"`
			}
			err = link.Call(ctx, "session.overview", map[string]any{}, &r)
			entries = r.Sessions
		} else {
			var list []state.SessionInfo
			list, err = link.Sessions(ctx, daemonlink.SessionFilter{})
			if err == nil {
				var pr struct {
					Approvals []state.Approval `json:"approvals"`
				}
				_ = link.Call(ctx, "permission.list", map[string]any{"state": state.ApprovalPending}, &pr)
				entries = hub.FromSessions(list, pr.Approvals)
			}
		}
		return func(m *Model) tea.Cmd {
			st := hubUI(m)
			st.inflight = false
			errText := ""
			if err != nil {
				errText = rpcErrText(err)
				st.errBackoff = min(max(st.errBackoff*2, 2*time.Second), 30*time.Second)
			} else {
				st.errBackoff = 0
			}
			next := hub.PollEvery + st.errBackoff
			if m.feedLive() && err == nil && !shellJobRuns(entries) {
				// The feed brings changes; polling is the safety net. A
				// running shell job's output is not on the feed: its last
				// line is polled at Claude Code's cadence (2 s).
				next = livePoll
			}
			st.pollAt = m.now.Add(next)
			st.bgPollAt = m.now.Add(30*time.Second + st.errBackoff)
			if st.again {
				st.again = false
				st.pollAt, st.bgPollAt = m.now.Add(feedDebounce), m.now.Add(feedDebounce)
			}
			if err == nil {
				st.last, st.lastAt, st.lastFallback, st.lastOK = entries, m.now, !overview, true
				need, others, done := 0, 0, 0
				fs := foot(m)
				status := make(map[string]string, len(entries))
				for i := range entries {
					e := &entries[i]
					if e.SessionID == m.s.ID() || e.Kind == "subagent" || e.Status == hub.StatusArchived || e.HubHolder || e.SessionID == m.o.HubHolder || (e.Cleared && e.AttachedClients == 0) {
						continue
					}
					others++
					if e.NeedsInput || e.Status == hub.StatusNeedsInput {
						need++
					}
					status[e.SessionID] = e.Status
					// A turn that ended well since the last poll (never on
					// the first one): `← N done` (HUB-14; Claude Code
					// counts succeeded sessions only).
					if prev, ok := fs.status[e.SessionID]; ok && (prev == hub.StatusRunning || prev == hub.StatusQueued || prev == hub.StatusWorking) &&
						e.Status == hub.StatusIdle {
						done++
					}
				}
				if fs.status == nil {
					done = 0
				}
				fs.noteOverview(need, done, m.now, m.reducedMotion())
				fs.status = status
				fs.needYou, fs.others = need, others
			}
			if h := m.hub(); h != nil {
				h.SetOverview(entries, errText, m.now, !overview)
				if h.TakePrefsDirty() {
					m.saveHubPrefs(h.Prefs())
				}
				// The agents view's own notifications (HUB-17).
				notes := m.hubNotify(h.TakeNotifications())
				// The peek moved to another row while this overview was
				// on its way (HUB-23): load it now, the frame hook may
				// not run again on a quiet screen.
				// The agents too, when this overview was asked for before
				// the view opened (hubAgents asks once): the next one is
				// livePoll away.
				if id := h.TakePeekWanted(); id != "" {
					return tea.Batch(notes, m.peek(id), m.hubAgents())
				}
				return tea.Batch(notes, m.hubAgents())
			}
			return nil
		}
	}))
}

// shellJobRuns reports an overview with a running shell job.
func shellJobRuns(entries []hub.Entry) bool {
	for i := range entries {
		if s := entries[i].Shell; s != nil && s.State == hub.ShellRunning {
			return true
		}
	}
	return false
}

// shellJobGrace is how long a dispatch waits for a shell job's call on a
// daemon without shell_async: a refusal arrives within it, a running
// command does not answer before it ends.
var shellJobGrace = 1500 * time.Millisecond

// startShellJob starts command in session sid as a shell job (HUB-25):
// it returns as soon as the job runs, as Claude Code's `!` jobs do. On a
// daemon with shell_async the call itself answers at once; an older
// daemon answers when the command ends, so the call goes on in the
// background and only a refusal within shellJobGrace is an error (the
// call's deadline is not: the command keeps running in sxh-daemon).
//
// job marks the session as a shell job session (feature shell_terminal):
// it was created for this command.
func startShellJob(ctx context.Context, link daemonlink.Link, sid, command string, async, job bool) error {
	params := map[string]any{"session_id": sid, "command": command, "idempotency_key": newIdemKey()}
	if async {
		params["async"] = true
		if job {
			params["job"] = true
		}
		return link.Call(ctx, "session.shell", params, nil)
	}
	done := make(chan error, 1)
	go func() { done <- link.Call(ctx, "session.shell", params, nil) }()
	select {
	case err := <-done:
		return err
	case <-time.After(shellJobGrace):
		return nil
	}
}

// hubIntent runs a hub intent.
func (m *Model) hubIntent(msg tea.Msg) tea.Cmd {
	h := m.hub()
	link, ctx, own := m.o.Link, m.ctx, m.s.ID()
	switch r := msg.(type) {
	case hubDecidedMsg:
		txt := "rejected"
		if r.approve {
			txt = "approved"
		}
		if h != nil {
			h.ReplyDone(txt, r.err, "")
		}
		hubUI(m).pollAt = m.now
		if r.err == nil {
			return m.peek(r.sessionID)
		}
		return nil
	case hub.RefreshIntent:
		if hubUI(m).inflight {
			return nil
		}
		return m.pollHub()
	case hub.LeaveIntent:
		if r.Quit && r.End != "" && m.gate(string(daemonlink.GateDelete)) {
			// The session the hub was opened from never got a prompt:
			// leaving ends it, as Claude Code does (HUB-33).
			end := r.End
			return async(func() func(*Model) tea.Cmd {
				_ = link.Detach(ctx, end)
				_, err := deleteSession(ctx, link, "", end)
				return func(m *Model) tea.Cmd {
					if err == nil {
						hubUI(m).ended = end // nothing to resume
					}
					return quit
				}
			})
		}
		if r.Quit {
			switch {
			case r.Removed != "" && r.Removed == m.s.ID():
				m.exit.Removed = true
			case r.Silent:
				m.exit.NoResume = true
			}
			return quit
		}
		m.dlg.Remove(hub.ID)
		m.backFromHub()
		return nil
	case hub.OpenJobIntent:
		return m.openJob(r.SessionID, r.ShellID)
	case hub.JobInputIntent:
		return m.flushJobInput()
	case hub.CloseJobIntent:
		return m.closeJob()
	case jobOutputMsg:
		return m.jobOutput(r)
	case hub.AttachIntent:
		return m.attachFromHub(r.SessionID)
	case hub.AttachChildIntent:
		// A Tab-expanded subagent: its root, then the child's view (the
		// agent panel lists its siblings, AGENT-08).
		child := r.ChildID
		if r.RootID == m.s.ID() {
			m.dlg.Remove(hub.ID)
			m.backFromHub()
			return m.viewChild(child)
		}
		return m.switchTo(r.RootID, func(m *Model) tea.Cmd {
			m.backFromHub()
			return m.viewChild(child)
		})
	case hub.TreeIntent:
		id := r.SessionID
		return async(func() func(*Model) tea.Cmd {
			var res struct {
				Root state.TreeNode `json:"root"`
			}
			err := link.Call(ctx, "session.tree", map[string]any{"session_id": id}, &res)
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if err != nil {
						h.TreeFailed(id, rpcErrText(err))
						h.Toast("could not read the subagents: "+rpcErrText(err), m.now)
					} else {
						h.SetTree(id, res.Root)
					}
				}
				return nil
			}
		})
	case hub.RenameIntent:
		return async(func() func(*Model) tea.Cmd {
			err := asAttached(ctx, link, own, r.SessionID, daemonlink.RoleController, func() error {
				return link.Call(ctx, "session.update", map[string]any{"session_id": r.SessionID, "name": r.Name}, nil)
			})
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if err != nil {
						err = errString(rpcErrText(err))
					}
					h.RenameDone(r, err, m.now)
				}
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	case hub.DeleteManyIntent:
		if !m.gate(string(daemonlink.GateDelete)) {
			if h != nil {
				h.Toast("removing needs daemon support (session.delete)", m.now)
			}
			return nil
		}
		ids := r.SessionIDs
		label := r.Label
		return async(func() func(*Model) tea.Cmd {
			var others []string
			for _, id := range ids {
				if id != own {
					others = append(others, id)
				}
			}
			wts := sessionWorktrees(ctx, link, others)
			if len(wts) > 0 && r.Worktree == "" {
				return func(m *Model) tea.Cmd {
					return askWorktrees(m, wts, func(c string) tea.Msg {
						return hub.DeleteManyIntent{SessionIDs: ids, Label: label, Worktree: c}
					})
				}
			}
			failed := 0
			var last error
			var done []string
			var left []string
			for _, id := range ids {
				if id == own {
					continue
				}
				gone, err := deleteSession(ctx, link, own, id)
				if err != nil {
					failed++
					last = err
					continue
				}
				done = append(done, gone...)
				if r.Worktree != hub.WorktreeKeep {
					for _, w := range wts {
						if w.id == id {
							left = append(left, removeWorktrees([]sessWorktree{w}, r.Worktree == hub.WorktreeDiscard)...)
						}
					}
				}
			}
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if len(left) > 0 {
						h.Toast("The worktree stays: "+strings.Join(left, ", "), m.now)
					}
					// Claude Code: the rows just leave the list; only a
					// failure is reported.
					h.Removed(done...)
					if failed > 0 {
						h.Toast("Couldn't remove "+itoaApp(failed)+" of "+itoaApp(len(ids))+" in "+label+": "+rpcErrText(last), m.now)
					}
				}
				hubUI(m).pollAt = m.now
				for _, id := range ids {
					if id == own && own != "" {
						// The session the view was opened from is in
						// the group: it is let go as Ctrl+X twice on
						// its own row lets it go (kept, resumable).
						return m.removeOwnSession(own)
					}
				}
				return nil
			}
		})
	case hub.SessionsIntent:
		// The sessions browser (TUI-4's /resume picker) over the hub:
		// picking a session attaches to it (switchTo closes the hub).
		return m.resumeCommand("")
	case hub.ApprovalsIntent:
		return tea.Batch(m.Push(dialogs.NewApprovals()), m.loadApprovals())
	case hub.PrefsIntent:
		m.saveHubPrefs(r.Prefs)
		return nil
	case hub.QuestionIntent:
		return async(func() func(*Model) tea.Cmd {
			err := asAttached(ctx, link, own, r.SessionID, daemonlink.RoleController, func() error {
				return link.Call(ctx, "interaction.answer", map[string]any{"interaction_id": r.InteractionID,
					"answer": map[string]any{"answers": r.Answers}, "idempotency_key": newIdemKey()}, nil)
			})
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if daemonlink.IsCode(err, daemonlink.CodeConflict) {
						h.ReplyDone("", errString("the question was already answered"), "")
					} else {
						h.ReplyDone("answered", err, "")
					}
				}
				hubUI(m).pollAt = m.now
				if err == nil {
					return m.peek(r.SessionID)
				}
				return nil
			}
		})
	case hub.PeekIntent:
		return m.peek(r.SessionID)
	case hub.DispatchIntent:
		ws := r.Workspace
		if ws == "" {
			ws = m.s.Info().WorkspacePath
		}
		if ws == "" {
			ws = m.o.Workspace
		}
		// "@rev task" (OWN-129): the session starts as the agent rev,
		// through the launcher's own `--agent` path (Options.StartAs).
		// The task with its mention as text is what the session gets
		// when that path is not taken (asMention).
		agent, task, asMention := r.Agent, r.Text, r.Text
		if agent != "" {
			asMention = "@agent-" + agent + " " + r.Text
		}
		startAs := m.o.StartAs
		if startAs == nil || m.o.Role != daemonlink.RoleApprover {
			// As for the launch environment: a view that is not an
			// approver itself starts nothing as one.
			agent, task = "", asMention
		}
		name := dispatchTitle(task)
		if r.Shell {
			name = dispatchTitle("! " + r.Text)
		}
		if r.Name != "" {
			name = r.Name // the title of the /new form (SESS-04)
		}
		changes := map[string]any{}
		for k, v := range map[string]string{"model": r.Model, "effort": r.Effort, "permission_mode": r.Mode} {
			if v != "" {
				changes[k] = v
			}
		}
		// Claude Code 2.1.341: a dispatched session starts in the
		// workspace and moves into its own git worktree under
		// .claude/worktrees/ before its first edit (the
		// worktree.bgIsolation guard of a background session; nothing in
		// a folder outside git). A daemon without it makes the worktree
		// at once. Every session Claude Code 2.1.351's agents view
		// dispatches is a background job (its end-of-turn classifier
		// groups it): one in the shared workspace (sxh's /isolate
		// shared) is background too, with the guard off.
		switch {
		case r.Shell:
		case r.Worktree && m.bgIsolates():
			changes["background"] = "true"
		case !r.Worktree && m.bgIsolates() && m.gate("session_bg_isolation"):
			changes["background"], changes["bg_isolation"] = "true", "none"
		}
		eager := r.Worktree && changes["background"] == nil
		caps, environ := m.o.Caps, m.launchEnviron()
		shellAsync := m.gate(string(daemonlink.GateShellAsync))
		shellJob := m.gate(string(daemonlink.GateShellTerminal))
		return async(func() func(*Model) tea.Cmd {
			var info state.SessionInfo
			var err error
			if agent != "" {
				// A folder `sxh --agent` would ask about first is not
				// started in as an agent from here: nobody answers the
				// trust prompt in the view.
				if _, need, terr := TrustNeeded(ctx, link, caps, ws); need || terr != nil {
					agent, task, name = "", asMention, dispatchTitle(asMention)
				}
			}
			if eager {
				// HUB-10 /isolate worktree: a new git worktree and a session in it.
				err = link.Call(ctx, "session.create_worktree", map[string]any{"name": name, "workspace_path": ws, "idempotency_key": newIdemKey()}, &info)
			} else {
				info, err = link.CreateSession(ctx, name, ws, newIdemKey())
			}
			envErr := error(nil)
			if err == nil && environ != nil {
				// Before the first turn: its commands see this shell's
				// PATH, virtualenv, ... as the launcher's session does.
				_, envErr = daemonlink.ApplyLaunchEnv(ctx, link, caps, info.ID, environ)
			}
			if err == nil && agent != "" && !agentDefined(ctx, link, info.ID, agent) {
				// The new session's folder has no such agent (the menu
				// lists those of the view's own): the mention stays text.
				agent, task, name = "", asMention, dispatchTitle(asMention)
				_ = asAttached(ctx, link, own, info.ID, daemonlink.RoleController, func() error {
					return link.Call(ctx, "session.update", map[string]any{"session_id": info.ID, "name": name}, nil)
				})
			}
			if err == nil && agent != "" {
				// What `sxh --agent <name>` does to the session it made,
				// by the launcher's own code and nothing else: the view
				// writes no settings itself. One short attachment, as
				// asAttached.
				unlock := briefAttach(info.ID)
				err = startAs(ctx, link, caps, info.ID, agent)
				_ = link.Detach(ctx, info.ID)
				unlock()
			}
			if err == nil {
				err = asAttached(ctx, link, own, info.ID, daemonlink.RoleController, func() error {
					// The header's "@sxh · <folder>"; a session without
					// the mark works all the same.
					_ = link.Call(ctx, "session.update", map[string]any{"session_id": info.ID,
						"merge_metadata": map[string]string{state.MetaStartedFrom: state.StartedFromAgents}}, nil)
					if len(changes) > 0 {
						if _, err := link.Configure(ctx, info.ID, changes); err != nil {
							return err
						}
					}
					if r.Fast != "" {
						// /fast in the agents view: new sessions from
						// it start with fast mode on or off.
						if err := link.Call(ctx, "session.fast_mode", map[string]any{"session_id": info.ID, "mode": r.Fast}, nil); err != nil {
							return err
						}
					}
					if r.Shell {
						// HUB-10 "!": a shell job in its own session. The
						// row is live from here (HUB-25): the dispatch
						// does not wait for the command.
						return startShellJob(ctx, link, info.ID, r.Text, shellAsync, shellJob)
					}
					if r.Command != "" {
						// A skill, custom command or workflow from the
						// "/" menu: the new session runs it.
						return runInSession(ctx, link, caps, info.ID, ws, r.Command, r.Args)
					}
					_, err := link.Submit(ctx, info.ID, task, daemonlink.SubmitOptions{IdempotencyKey: newIdemKey()})
					return err
				})
			}
			return func(m *Model) tea.Cmd {
				h := m.hub()
				if err != nil {
					if h != nil {
						h.DispatchFailed(asMention, rpcErrText(err), r.Shell)
					}
					return nil
				}
				if envErr != nil {
					m.toasts.Show("the new session's commands do not get this shell's environment: "+rpcErrText(envErr), m.now, 5*time.Second)
				}
				if h != nil {
					h.Dispatched(info.ID, name, m.now, task)
					if r.Shell && shellJob {
						h.DispatchedJob(info.ID)
					}
				}
				if r.Attach {
					return m.attachFromHub(info.ID)
				}
				// The job or the turn exists already: the row is the
				// daemon's at once (Ctrl+X, the peek and the footer as
				// for any row, as in Claude Code).
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	case hub.ReplyIntent:
		mode := r.Mode
		shellAsync := m.gate(string(daemonlink.GateShellAsync))
		steer := m.gate(string(daemonlink.GateSteer))
		queue := m.gate(string(daemonlink.GateTurnQueue))
		return async(func() func(*Model) tea.Cmd {
			var err error
			result := "sent"
			err = asAttached(ctx, link, own, r.SessionID, daemonlink.RoleController, func() error {
				var err error
				switch {
				case mode == "command":
					err = queueHubCommand(ctx, link, r.SessionID, r.Text)
					result = ""
				case mode == "job":
					// A reply to a running shell job is its input
					// (HUB-30), as typed and entered.
					err = link.Call(ctx, "session.shell_input", map[string]any{"session_id": r.SessionID, "shell_id": r.ShellID, "input": r.Text + "\r"}, nil)
					result = ""
				case mode == "shell":
					// The command runs as the session's shell job: the
					// row shows it (HUB-25).
					err = startShellJob(ctx, link, r.SessionID, r.Text, shellAsync, false)
					result = "! " + r.Text + " started"
				case mode == "steer" && steer && r.TurnID != "":
					err = link.Call(ctx, "turn.steer", map[string]any{"session_id": r.SessionID, "turn_id": r.TurnID, "input": r.Text, "idempotency_key": newIdemKey()}, nil)
					result = "sent · the agent reads it at its next step"
				case mode == "steer" && queue:
					_, err = link.Submit(ctx, r.SessionID, r.Text, daemonlink.SubmitOptions{IdempotencyKey: newIdemKey(), Queue: true})
					result = "queued · it runs after the current turn"
				case mode == "steer":
					err = errString("the session is busy and sxh-daemon cannot queue or steer (turn_steer)")
				default:
					_, err = link.Submit(ctx, r.SessionID, r.Text, daemonlink.SubmitOptions{IdempotencyKey: newIdemKey()})
					result = "sent · a new turn started"
				}
				return err
			})
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					sent := r.Text
					if mode == "shell" {
						sent = "!" + sent // a failed command comes back as typed
					}
					if mode == "job" && (daemonlink.IsCode(err, daemonlink.CodeConflict) || daemonlink.IsCode(err, daemonlink.CodeNotFound)) {
						// The job is over: Claude Code's refusal, by
						// whether its output is still kept.
						h.ReplyRefused(r.SessionID, r.Text, daemonlink.IsCode(err, daemonlink.CodeNotFound))
					} else {
						h.ReplyDone(result, err, sent)
					}
				}
				hubUI(m).pollAt = m.now.Add(300 * time.Millisecond)
				return nil
			}
		})
	case hub.DecideIntent:
		// TUI-3's decision path (approvals.go decideEx): it attaches to
		// the approval's session as approver, decides with the grant
		// scope and reports an approval decided elsewhere.
		inner := m.decideEx(dialogs.DecideExIntent{ApprovalID: r.ApprovalID, SessionID: r.SessionID, Approve: r.Approve, Scope: r.Scope, Note: r.Note})
		return func() tea.Msg {
			msg := inner()
			var err error
			switch d := msg.(type) {
			case decidedMsg:
				err = d.err
			case rpcMsg:
				err = d.err
			}
			done := hubDecidedMsg{sessionID: r.SessionID, approve: r.Approve, err: err}
			return tea.BatchMsg{func() tea.Msg { return msg }, func() tea.Msg { return done }}
		}
	case hub.StopIntent:
		if !m.o.Role.CanSubmit() {
			if h != nil {
				h.Toast("stopping needs a controller role", m.now)
			}
			return nil
		}
		stopMarks := m.gate(string(daemonlink.GateOverviewWorking))
		return async(func() func(*Model) tea.Cmd {
			err := asAttached(ctx, link, own, r.SessionID, daemonlink.RoleController, func() error {
				if r.ShellID != "" {
					// A running shell job (HUB-25): session.shell_cancel.
					return link.Call(ctx, "session.shell_cancel", map[string]any{"session_id": r.SessionID, "shell_id": r.ShellID}, nil)
				}
				if st, ok := link.(interface {
					CancelStopping(ctx context.Context, sessionID, turnID string) error
				}); ok && stopMarks {
					// The row reads `stopped` afterwards, where Esc
					// leaves the session as it was (overview_working).
					return st.CancelStopping(ctx, r.SessionID, r.TurnID)
				}
				return link.Cancel(ctx, r.SessionID, r.TurnID)
			})
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if err != nil {
						h.Toast("stop failed: "+rpcErrText(err), m.now)
					} else if r.SessionID == m.s.ID() {
						h.Toast("stopped", m.now)
					} else {
						h.Stopped(r.SessionID, m.now)
					}
				}
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	case hub.ArchiveIntent:
		if !m.gate(string(daemonlink.GateArchive)) {
			if h != nil {
				h.Toast("archiving needs daemon support (session.archive)", m.now)
			}
			return nil
		}
		if r.SessionID == m.s.ID() {
			if h != nil {
				h.Toast("cannot archive the session you are attached to", m.now)
			}
			return nil
		}
		return async(func() func(*Model) tea.Cmd {
			err := asAttached(ctx, link, own, r.SessionID, daemonlink.RoleAdmin, func() error {
				return link.Call(ctx, "session.archive", map[string]any{"session_id": r.SessionID}, nil)
			})
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if err != nil {
						h.Toast("Couldn't archive: "+rpcErrText(err), m.now)
					} else {
						h.Removed(r.SessionID)
					}
				}
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	case hub.DeleteIntent:
		if !m.gate(string(daemonlink.GateDelete)) {
			if h != nil {
				h.Toast("removing needs daemon support (session.delete)", m.now)
			}
			return nil
		}
		if r.SessionID == m.s.ID() {
			return m.removeOwnSession(r.SessionID)
		}
		return async(func() func(*Model) tea.Cmd {
			wts := sessionWorktrees(ctx, link, []string{r.SessionID})
			if len(wts) > 0 && r.Worktree == "" {
				return func(m *Model) tea.Cmd {
					return askWorktrees(m, wts, func(c string) tea.Msg { return hub.DeleteIntent{SessionID: r.SessionID, Worktree: c} })
				}
			}
			gone, err := deleteSession(ctx, link, own, r.SessionID)
			var left []string
			if err == nil && r.Worktree != hub.WorktreeKeep {
				left = removeWorktrees(wts, r.Worktree == hub.WorktreeDiscard)
			}
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if err != nil {
						h.Toast("Couldn't remove: "+rpcErrText(err), m.now)
					} else {
						if len(left) > 0 {
							h.Toast("The worktree stays: "+strings.Join(left, ", "), m.now)
						}
						// The row and its subagents' rows leave at once,
						// with no notice (Claude Code).
						h.Removed(gone...)
					}
				}
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	case hub.TerminateIntent:
		if !m.gate(string(daemonlink.GateTerminate)) {
			if h != nil {
				h.Toast("terminating needs daemon support (session_terminate)", m.now)
			}
			return nil
		}
		if r.SessionID == m.s.ID() {
			if h != nil {
				h.Toast("cannot terminate the session you are attached to", m.now)
			}
			return nil
		}
		return async(func() func(*Model) tea.Cmd {
			var res struct {
				Terminated bool     `json:"terminated"`
				Children   []string `json:"children"`
			}
			err := asAttached(ctx, link, own, r.SessionID, daemonlink.RoleAdmin, func() error {
				return link.Call(ctx, "session.terminate", map[string]any{"session_id": r.SessionID}, &res)
			})
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					switch {
					case err != nil:
						h.Toast("terminate failed: "+rpcErrText(err), m.now)
					case !res.Terminated:
						h.Toast(r.Name+" was already closed", m.now)
					case len(res.Children) > 0:
						h.Toast("terminated "+r.Name+" and "+strconv.Itoa(len(res.Children))+" "+plural(len(res.Children), "subagent"), m.now)
					default:
						h.Toast("terminated "+r.Name, m.now)
					}
				}
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	case hub.ForkIntent:
		if !m.gate(string(daemonlink.GateFork)) {
			if h != nil {
				h.Toast("forking needs daemon support (fork)", m.now)
			}
			return nil
		}
		return async(func() func(*Model) tea.Cmd {
			var res state.SessionInfo
			err := asAttached(ctx, link, own, r.SessionID, daemonlink.RoleController, func() error {
				return link.Call(ctx, "session.fork", map[string]any{"session_id": r.SessionID}, &res)
			})
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if err != nil {
						h.Toast("fork failed: "+rpcErrText(err), m.now)
					} else {
						h.Dispatched(res.ID, res.Name, m.now)
						h.Toast("forked · send a prompt to start", m.now)
					}
				}
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	}
	return nil
}

// asAttached runs fn with an attachment of role on another session, as
// sxh-daemon authorizes session mutations by attachment (docs/protocol.md
// "Authorization"), then detaches. The model's own session keeps its
// attachment.
func asAttached(ctx context.Context, link daemonlink.Link, own, sid string, role daemonlink.Role, fn func() error) error {
	if sid == own {
		return fn()
	}
	// One short attachment to a session at a time: the peek's attach and
	// detach must not end this one before fn ran ("unauthorized").
	defer briefAttach(sid)()
	if err := daemonlink.AttachOnly(ctx, link, sid, role); err != nil {
		return err
	}
	defer func() { _ = link.Detach(ctx, sid) }()
	return fn()
}

// briefAttachMu serialises the hub's short attachments per session: a
// connection has one attachment to a session, so the peek's observer
// attach and detach would take a reply's controller attachment away
// while its call is on the way.
var briefAttachMu sync.Map // session id -> *sync.Mutex

// briefAttach locks the session's short attachment and returns the
// unlock.
func briefAttach(sid string) func() {
	mu, _ := briefAttachMu.LoadOrStore(sid, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

// deleteSession deletes a session for good, as Claude Code's Ctrl+X
// removes a job (HUB-12): sxh-daemon deletes archived sessions only, so
// it archives first (session.archive), then deletes (session.delete),
// both as admin. A session archived by an earlier, half-finished removal
// is deleted all the same.
//
// It returns the deleted ids: the session and the subagent descendants
// the daemon deleted with it (session.delete deleted_ids, feature
// session_delete_tree), so the hub drops their rows at once; an older
// daemon answers without the list and only sid is reported.
func deleteSession(ctx context.Context, link daemonlink.Link, own, sid string) ([]string, error) {
	var res struct {
		DeletedIDs []string `json:"deleted_ids"`
	}
	del := func() error {
		return link.Call(ctx, "session.delete", map[string]any{"session_id": sid}, &res)
	}
	err := asAttached(ctx, link, own, sid, daemonlink.RoleAdmin, func() error {
		if err := link.Call(ctx, "session.archive", map[string]any{"session_id": sid}, nil); err != nil {
			if del() == nil {
				return nil // it was archived already
			}
			return err
		}
		return del()
	})
	if err != nil {
		return nil, err
	}
	if len(res.DeletedIDs) == 0 {
		return []string{sid}, nil
	}
	return res.DeletedIDs, nil
}

// MetaHubHolder is the session metadata key that marks a hub's holder.
const MetaHubHolder = hub.MetaHubHolder

// RemoveHubHolder deletes the session that only held a root hub (plain
// `sxh agents`, HUB-27) when nothing ever ran in it: no turn, no shell
// job. It reports whether the session is gone. A holder that was used
// (opened from another client and given a prompt) is kept and becomes a
// plain session: its mark is cleared.
func RemoveHubHolder(ctx context.Context, link daemonlink.Link, id string) bool {
	if id == "" {
		return false
	}
	var r struct {
		Sessions []hub.Entry `json:"sessions"`
	}
	// session_ids (feature overview_session_ids): the answer holds the
	// holder only; a daemon without it answers with every session.
	if err := link.Call(ctx, "session.overview", map[string]any{"session_ids": []string{id}}, &r); err != nil {
		return false
	}
	for i := range r.Sessions {
		e := &r.Sessions[i]
		if e.SessionID != id {
			continue
		}
		if e.TurnID != "" || e.Shell != nil || e.QueuedTurns > 0 || e.Children > 0 {
			_ = link.Call(ctx, "session.update", map[string]any{"session_id": id, "metadata": map[string]string{hub.MetaHubHolder: ""}}, nil)
			return false
		}
		_ = link.Detach(ctx, id)
		_, err := deleteSession(ctx, link, "", id)
		return err == nil
	}
	return true // already gone
}

// holderStale is how old an unattached holder must be before another hub
// sweeps it (a hub marks its holder right after it attached).
const holderStale = time.Minute

// SweepHubHolders deletes the holder sessions that hubs left behind (a
// hub whose terminal went away cannot remove its holder): marked, no
// client attached, older than holderStale and never used. keep is the
// caller's own holder. It returns how many it deleted.
func SweepHubHolders(ctx context.Context, link daemonlink.Link, keep string, now time.Time) int {
	var r struct {
		Sessions []hub.Entry `json:"sessions"`
	}
	if err := link.Call(ctx, "session.overview", map[string]any{}, &r); err != nil {
		return 0
	}
	return SweepHubHoldersOf(ctx, link, r.Sessions, keep, now)
}

// SweepHubHoldersOf is SweepHubHolders on an overview already read (the
// one `sxh agents` reads for its first frame).
func SweepHubHoldersOf(ctx context.Context, link daemonlink.Link, sessions []hub.Entry, keep string, now time.Time) int {
	n := 0
	for i := range sessions {
		e := &sessions[i]
		if !e.HubHolder || e.SessionID == keep || e.AttachedClients > 0 || now.Sub(e.CreatedAt) < holderStale {
			continue
		}
		if e.TurnID != "" || e.Shell != nil || e.QueuedTurns > 0 || e.Children > 0 {
			continue
		}
		if _, err := deleteSession(ctx, link, "", e.SessionID); err == nil {
			n++
		}
	}
	return n
}

// hubDecidedMsg reports a decision made from the peek.
type hubDecidedMsg struct {
	sessionID string
	approve   bool
	err       error
}

type errString string

func (e errString) Error() string { return string(e) }

// hasDraft reports a draft this client keeps for a session: typed in
// it and parked in this process, or saved in the composer's drafts
// file. The agents view keeps the row of such a session (hub.unlisted).
func (m *Model) hasDraft(id string) bool {
	if id == m.s.ID() {
		return m.comp.CaptureDraft() != nil || m.comp.HasStash()
	}
	if p := hubUI(m).parked[id]; p != nil && p.draft != nil {
		return true
	}
	// The file is read once for all the rows of an overview.
	st := hubUI(m)
	if st.drafts == nil || !st.draftsAt.Equal(m.now) {
		st.drafts, st.draftsAt = m.comp.SavedDrafts(), m.now
	}
	return st.drafts[id]
}

// agentDefined reports whether the session lists an agent of that name
// (agent.definitions.list); false when the list cannot be read.
func agentDefined(ctx context.Context, link daemonlink.Link, sid, agent string) bool {
	var res struct {
		Definitions []struct {
			Name string `json:"name"`
		} `json:"definitions"`
	}
	if link.Call(ctx, "agent.definitions.list", map[string]any{"session_id": sid}, &res) != nil {
		return false
	}
	for _, d := range res.Definitions {
		if d.Name == agent {
			return true
		}
	}
	return false
}

// dispatchTitle names a dispatched session after its first line.
func dispatchTitle(text string) string {
	first := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	return clip(first, 40)
}

// peek loads the peek panel data of a session.
func (m *Model) peek(id string) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	inbox, handles := m.gate(string(daemonlink.GateSessionMessages)), m.gate("message_handles")
	if id == m.s.ID() {
		d := peekFrom(m.s)
		d.SessionID = id
		h := m.hub()
		if h == nil {
			return nil
		}
		h.SetPeek(d)
		if e := h.Entry(id); !inbox || e == nil || e.QueuedMessages == 0 {
			return nil
		}
		// Already attached: only the waiting messages are read (MSG-18).
		return async(func() func(*Model) tea.Cmd {
			q := queuedFrom(ctx, link, id, handles)
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil && q != nil {
					d.Queued = q
					h.SetPeek(d)
				}
				return nil
			}
		})
	}
	tree := m.gate(string(daemonlink.GateSessionTree))
	changes := m.gate(string(daemonlink.GateChanges))
	return async(func() func(*Model) tea.Cmd {
		unlock := briefAttach(id)
		snap, err := daemonlink.AttachTail(ctx, link, id, daemonlink.RoleObserver, 0)
		var qs []state.InteractionDTO
		var files []string
		var queued []hub.QueuedFrom
		if err == nil && changes && len(snap.Turns) > 0 {
			// HUB-07: an idle session's latest turn and the files it changed.
			last := snap.Turns[len(snap.Turns)-1]
			if last.Status == state.TurnCompleted {
				var ch struct {
					Turns []struct {
						Files []struct {
							Path string `json:"path"`
						} `json:"files"`
					} `json:"turns"`
				}
				if link.Call(ctx, "session.changes", map[string]any{"session_id": id, "turn_id": last.ID}, &ch) == nil {
					for _, t := range ch.Turns {
						for _, f := range t.Files {
							files = append(files, f.Path)
						}
					}
				}
			}
		}
		if err == nil {
			var out struct {
				Interactions []state.InteractionDTO `json:"interactions"`
			}
			if link.Call(ctx, "interaction.list", map[string]any{"session_id": id, "state": state.InteractionPending}, &out) == nil {
				qs = out.Interactions
			}
			if inbox {
				queued = queuedFrom(ctx, link, id, handles)
			}
			_ = link.Detach(ctx, id)
		}
		unlock()
		var child []state.Approval
		var titles map[string]string
		var root *state.TreeNode
		if err == nil && tree {
			child, titles, root = childApprovals(ctx, link, id)
		}
		return func(m *Model) tea.Cmd {
			h := m.hub()
			if h == nil {
				return nil
			}
			if err != nil {
				h.SetPeek(hub.PeekData{SessionID: id, Err: "could not load: " + rpcErrText(err)})
				return nil
			}
			s := state.New()
			s.Load(snap)
			state.SeedInteractions(s, qs)
			d := peekFrom(s)
			d.SessionID = id
			d.Approvals = append(d.Approvals, child...)
			d.ChildTitles = titles
			d.FilesChanged = files
			d.Queued = queued
			if root != nil && len(root.Children) > 0 {
				d.Tree = root
			}
			h.SetPeek(d)
			return nil
		}
	})
}

// queuedFrom reads the messages waiting for a session (session.messages
// {state: pending}, observer) and counts them by sender, most first
// (MSG-18). Senders are named by their messaging handle (session.peers
// scope all, when sxh-daemon has handles), else by the label stored with
// the message. nil when nothing waits or the read fails.
func queuedFrom(ctx context.Context, link daemonlink.Link, id string, handles bool) []hub.QueuedFrom {
	var r struct {
		Messages []struct {
			FromSessionID string `json:"from_session_id"`
			FromLabel     string `json:"from_label"`
		} `json:"messages"`
	}
	if link.Call(ctx, "session.messages", map[string]any{"session_id": id, "direction": "inbox", "state": "pending", "limit": 500}, &r) != nil || len(r.Messages) == 0 {
		return nil
	}
	handle := map[string]string{}
	if handles {
		type peer struct {
			SessionID string `json:"session_id"`
			Handle    string `json:"handle"`
		}
		var p struct {
			Self     peer   `json:"self"`
			Parent   *peer  `json:"parent"`
			Children []peer `json:"children"`
			Tree     []peer `json:"tree"`
			Peers    []peer `json:"peers"`
			Sessions []peer `json:"sessions"`
		}
		if link.Call(ctx, "session.peers", map[string]any{"session_id": id, "scope": "all"}, &p) == nil {
			all := append(append(append(append([]peer{p.Self}, p.Children...), p.Tree...), p.Peers...), p.Sessions...)
			if p.Parent != nil {
				all = append(all, *p.Parent)
			}
			for _, x := range all {
				if x.Handle != "" {
					handle[x.SessionID] = x.Handle
				}
			}
		}
	}
	var out []hub.QueuedFrom
	at := map[string]int{}
	// Newest first from sxh-daemon: walk oldest first so ties keep the
	// order the senders started writing.
	for i := len(r.Messages) - 1; i >= 0; i-- {
		msg := r.Messages[i]
		from := msg.FromLabel
		if h := handle[msg.FromSessionID]; h != "" {
			from = "@" + h
		}
		if from == "" {
			from = msg.FromSessionID
		}
		if from == "" {
			from = "a client"
		}
		from = term.Sanitize(from, term.Inline)
		if j, ok := at[from]; ok {
			out[j].N++
			continue
		}
		at[from] = len(out)
		out = append(out, hub.QueuedFrom{From: from, N: 1})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].N > out[j].N })
	return out
}

// childApprovals reads the pending approvals of a session's subagent
// descendants (session.tree, then permission.list per waiting child), so
// the peek of a root row can show and decide them (HUB-13). Deciding goes
// through TUI-3's path, which attaches to the child as approver; the
// decision is recorded against the child.
func childApprovals(ctx context.Context, link daemonlink.Link, id string) ([]state.Approval, map[string]string, *state.TreeNode) {
	var r struct {
		Root state.TreeNode `json:"root"`
	}
	if link.Call(ctx, "session.tree", map[string]any{"session_id": id}, &r) != nil {
		return nil, nil, nil
	}
	var out []state.Approval
	titles := map[string]string{}
	var walk func(n *state.TreeNode)
	walk = func(n *state.TreeNode) {
		for i := range n.Children {
			ch := &n.Children[i]
			if ch.PendingApprovals > 0 {
				var pr struct {
					Approvals []state.Approval `json:"approvals"`
				}
				if link.Call(ctx, "permission.list", map[string]any{"session_id": ch.SessionID, "state": state.ApprovalPending}, &pr) == nil {
					for _, a := range pr.Approvals {
						if a.SessionID == "" {
							a.SessionID = ch.SessionID
						}
						out = append(out, a)
					}
					titles[ch.SessionID] = nonEmpty(ch.Description, nonEmpty(ch.Name, nonEmpty(ch.SubagentType, ch.SessionID)))
				}
			}
			walk(ch)
		}
	}
	walk(&r.Root)
	return out, titles, &r.Root
}

func peekFrom(s *state.Session) hub.PeekData {
	d := hub.PeekData{SessionID: s.ID()}
	items := s.Items()
	if n := len(items); n > 12 {
		items = items[n-12:]
	}
	for _, it := range items {
		d.Items = append(d.Items, *it)
	}
	for _, a := range s.PendingApprovals() {
		ap := *a
		if ap.SessionID == "" {
			ap.SessionID = s.ID()
		}
		d.Approvals = append(d.Approvals, ap)
	}
	if ts := s.Turns(); len(ts) > 0 {
		t := *ts[len(ts)-1]
		d.Turn = &t
	}
	for _, in := range state.PendingInteractions(s) {
		if in.Kind == state.KindQuestion {
			q := *in
			if q.SessionID == "" {
				q.SessionID = s.ID()
			}
			d.Questions = append(d.Questions, q)
		}
	}
	return d
}

// attachFromHub opens a session in the conversation view.
func (m *Model) attachFromHub(id string) tea.Cmd {
	if id == "" {
		return nil
	}
	if id == m.s.ID() {
		m.dlg.Remove(hub.ID)
		m.backFromHub()
		// Moved a moment ago: its job is that young.
		m.effortNoticeOnOpen(hubUI(m).movedAt[id])
		return nil
	}
	st := hubUI(m)
	if st.viaHub == nil {
		st.viaHub = map[string]bool{}
	}
	st.viaHub[id] = true
	// A background session that failed before it started (OWN-050):
	// Claude Code's Enter respawns the job, which runs its prompt.
	resume := ""
	// unwatched: when the turn of a session nobody was attached to
	// ended (zero otherwise): opening it shows its recap (recapOnOpen).
	var unwatched, started time.Time
	if h := m.hub(); h != nil {
		if e := h.Entry(id); e != nil {
			started = e.CreatedAt
		}
		if e := h.Entry(id); e != nil && e.StartError != "" {
			resume = e.StartPrompt
		} else if e != nil && e.Shell == nil && e.AttachedClients == 0 && e.TurnID != "" &&
			(e.Status == hub.StatusIdle || e.Status == hub.StatusWorking) {
			unwatched = e.LastActivityAt
		}
	}
	return m.switchTo(id, func(m *Model) tea.Cmd {
		m.backFromHub()
		if resume != "" {
			return m.submit(composer.Submission{Text: resume})
		}
		m.effortNoticeOnOpen(started)
		return m.recapOnOpen(unwatched)
	})
}

// backFromHub runs when the agents view hands the screen back to a
// session: Claude Code mounts the session's screen again, and its
// `← for agents` footer hint shows for 10 s from there (2.1.337 ize():
// agentsHintExpired after k0n=1e4 ms; 2.1.341 live: shown 0.8 s after
// Esc, gone 11.5 s after it).
func (m *Model) backFromHub() {
	st := foot(m)
	st.showUntil = m.now.Add(agentsHintFor)
	if st.fromHub == nil {
		st.fromHub = map[string]bool{}
	}
	st.fromHub[m.s.ID()] = true
}

// switchTo attaches to session id and shows it; the current session is
// parked (draft, mirror and scroll kept) and detached. after runs once
// the new session is shown.
func (m *Model) switchTo(id string, after func(m *Model) tea.Cmd) tea.Cmd {
	link, ctx, role, old := m.o.Link, m.ctx, m.o.Role, m.s.ID()
	return async(func() func(*Model) tea.Cmd {
		snap, err := daemonlink.AttachTail(ctx, link, id, role, 0)
		if err == nil && old != id {
			_ = link.Detach(ctx, old)
		}
		return func(m *Model) tea.Cmd {
			if err != nil {
				msg := "could not open the session: " + rpcErrText(err)
				if h := m.hub(); h != nil {
					h.Toast(msg, m.now)
				} else {
					m.toasts.Show(msg, m.now, 5*time.Second)
				}
				return nil
			}
			cmd := m.showSession(snap)
			if after != nil {
				cmd = tea.Batch(cmd, after(m))
			}
			return cmd
		}
	})
}

// showSession replaces the viewed session with snap, parking the current
// one; a parked mirror of snap's session is restored (with its draft and
// scroll) and caught up from its own cursor.
func (m *Model) showSession(snap state.Snapshot) tea.Cmd {
	st := hubUI(m)
	conn := m.s.Conn()
	st.parked[m.s.ID()] = &parkedSession{s: m.s, tr: m.tr, draft: m.comp.CaptureDraft()}
	// The composer keeps drafts per session (drafts.json): the outgoing
	// draft is stored under the outgoing session and the incoming
	// session's draft comes back with its caret and collapsed pastes; a
	// parked draft is fresher than the saved one (SESS-21).
	p := st.parked[snap.Session.ID]
	var parked *composer.Draft
	if p != nil {
		parked = p.draft
	}
	m.comp.SwitchSession(snap.Session.ID, parked)
	var ch state.Change
	cursor := snap.Cursor
	if p != nil && p.s.Cursor() <= snap.Cursor {
		m.s, m.tr = p.s, p.tr
		cursor = p.s.Cursor()
		ch = state.Change{Session: true}
	} else {
		// No parked mirror, or a stale one (its draft is still used).
		m.s = state.New()
		ch = m.s.Load(snap)
		m.tr = newTranscript()
		m.tr.SetAutoScroll(m.prefs.Bool(prefs.AutoScroll, true))
	}
	delete(st.parked, snap.Session.ID)
	// Any other switch (the hub, /resume) leaves a child's view; opening
	// a child or a sibling sets it again once shown (openChild).
	if cv := childView(m); cv != nil && cv.childID != snap.Session.ID {
		setChildView(m, nil)
	}
	m.s.SetConn(conn)
	m.queue, m.pending = nil, nil
	for _, d := range m.dlg.All() {
		m.dlg.Remove(d.ID())
	}
	foot(m).focus = nil
	m.comp.SetPlaceholder("")
	m.tr.Sync(m.s, ch)
	m.openPendingApprovals()
	if m.restream != nil {
		m.restream(m.s.ID(), cursor)
	}
	return m.runAttachHooks()
}

// sessionTitle names a session for banners.
func sessionTitle(s *state.Session) string {
	if n := s.Info().Name; n != "" {
		return n
	}
	return s.ID()
}

// hubPrefsPath is where the hub's choices are kept ("" in tests without a
// state directory): $XDG_STATE_HOME/sxh/tui/hub.json.
func (m *Model) hubPrefsPath() string {
	if m.o.HistoryPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(m.o.HistoryPath), "tui", "hub.json")
}

// loadHubPrefs reads the stored hub choices (empty on any error); the
// grouping comes from fleetViewGroupMode and the daemon's document is
// read once the hub is open (hubprefs.go).
func (m *Model) loadHubPrefs() hub.Prefs {
	p := hubUI(m).prefs
	if path := m.hubPrefsPath(); path != "" {
		p = hub.Prefs{}
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &p)
		}
	}
	m.hubPrefsOpened(&p)
	return p
}

// saveHubPrefs stores the hub choices; seen markers of sessions that are
// gone are dropped by the hub before it asks.
func (m *Model) saveHubPrefs(p hub.Prefs) {
	hubUI(m).prefs = p
	m.hubPrefsSaved(p)
	m.writeHubPrefsFile(p)
}

// bgIsolates reports whether the daemon isolates a background session in
// a worktree before its first edit (worktree.bgIsolation, feature
// session_background) and takes the background mark (session.configure).
func (m *Model) bgIsolates() bool {
	return m.gate("session_background") && m.gate(string(daemonlink.GateSessionConfigure))
}

// newSessionModelID is the model a new session starts on: model.list's
// default, else the session's model (before the list is known).
func (m *Model) newSessionModelID() string {
	for _, info := range state.ModelCatalog(m.s) {
		if info.Default {
			return info.Model
		}
	}
	_, model := state.EffectiveModel(m.s)
	return model
}

// hubModelResolve finds a model by id, alias, provider/model or Claude
// Code family alias in the catalogue.
func (m *Model) hubModelResolve(name string) (state.ModelInfo, bool) {
	cat := state.ModelCatalog(m.s)
	if p, mod, ok := strings.Cut(name, "/"); ok {
		if info, ok := state.FindModel(cat, p, mod); ok {
			return info, true
		}
	}
	if info, ok := state.FindModel(cat, "", name); ok {
		return info, true
	}
	id := name
	if full, ok := ccFamilyModels[strings.ToLower(name)]; ok {
		if info, ok := state.FindModel(cat, "", full); ok {
			return info, true
		}
		id = full
	}
	// A Claude model the catalogue does not list (the daemon resolves
	// its family aliases): it takes effort, at its Claude Code default.
	if cm, ok := ccprompt.LookupClaudeModel(id); ok {
		return state.ModelInfo{Model: cm.ID, Display: cm.Name, SupportsEffort: true, DefaultEffort: claudemodel.DefaultEffort(cm.ID)}, true
	}
	return state.ModelInfo{}, false
}

// hubModelName names a model as the agents view header does (Claude
// Code's `Opus 5.5`); ok is false for a model the catalogue does not
// list (every name is accepted before the catalogue is known).
func (m *Model) hubModelName(name string) (string, bool) {
	if info, ok := m.hubModelResolve(name); ok {
		return headerModelName(state.ModelCatalog(m.s), info.Provider, info.Model), true
	}
	if state.ModelCatalog(m.s) == nil {
		return headerModelName(nil, "", name), true
	}
	return "", false
}

// newSessionEffort is the effort a new session on model starts at: the
// saved one (modelSettings.<model>.effortLevel, then effortLevel), else
// the model's default, else high; "" for a model that takes none
// (Claude Code 2.1.341's agents view header).
func (m *Model) newSessionEffort(model string) string {
	info, ok := m.hubModelResolve(model)
	if !ok {
		if state.ModelCatalog(m.s) != nil {
			return ""
		}
		info = state.ModelInfo{SupportsEffort: true}
	}
	if !info.SupportsEffort {
		return ""
	}
	levels := info.EffortLevels
	if len(levels) == 0 {
		levels = defaultEffortLevels
	}
	saved := ""
	if m.prefs != nil {
		saved = m.prefs.SavedEffort(info.Model)
	}
	if saved != "" && slices.Contains(levels, saved) {
		return saved
	}
	if info.DefaultEffort != "" && slices.Contains(levels, info.DefaultEffort) {
		return info.DefaultEffort
	}
	return "high"
}

// hubPickModels are the agents view's /model rows, Claude Code 2.1.341's
// `opus · Opus 5.5 · Best for everyday, complex tasks · $4/$20 per
// Mtok`: each catalogue model by its first alias (else its id), its
// name, description and price.
func (m *Model) hubPickModels() []hub.PickModel {
	var out []hub.PickModel
	for _, info := range state.ModelCatalog(m.s) {
		name := info.Model
		if len(info.Aliases) > 0 {
			name = info.Aliases[0]
		}
		var detail []string
		if d := headerModelName(state.ModelCatalog(m.s), info.Provider, info.Model); d != name {
			detail = append(detail, d)
		}
		if info.Description != "" {
			detail = append(detail, info.Description)
		}
		if p := modelpick.PriceText(info); info.Priced && p != "" {
			detail = append(detail, p)
		}
		out = append(out, hub.PickModel{Name: name, Detail: strings.Join(detail, " · ")})
	}
	return out
}

// newSessionFast is whether new sessions start in fast mode: the saved
// /fast choice ("on" or "off").
func (m *Model) newSessionFast() string {
	if m.prefs != nil && m.prefs.Bool(prefs.FastMode, false) {
		return "on"
	}
	return "off"
}
