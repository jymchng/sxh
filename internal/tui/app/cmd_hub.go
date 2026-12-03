package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Agent hub glue (HUB-*): opening the hub (double ←, /agents-hub, `sxh
// agents`), polling session.overview (or session.list + permission.list),
// running the hub's intents, and switching the conversation view between
// sessions while keeping each one's draft and scroll position.

// hubState is per-model hub state.
type hubState struct {
	leftAt     time.Time
	pollAt     time.Time // next poll (zero: due now)
	inflight   bool
	bgPollAt   time.Time // background poll for the footer (needs you)
	parked     map[string]*parkedSession
	errBackoff time.Duration
}

type parkedSession struct {
	s     *state.Session
	tr    *transcript.Model
	draft string
}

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
		foot(m).showUntil = m.now.Add(10 * time.Second)
		if m.o.Hub {
			m.openHub(true)
		}
		return nil
	})
	commands.Register(&commands.Command{
		Name: "hub", Description: "Open the agent hub (all sessions)",
		Run: func(h commands.Host, args string) tea.Cmd {
			h.(host).m.openHub(false)
			return nil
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
			return nil
		}
		if m.hub() != nil {
			if st.pollAt.IsZero() || !m.now.Before(st.pollAt) {
				return m.pollHub()
			}
			return nil
		}
		if m.gate(string(daemonlink.GateOverview)) && (st.bgPollAt.IsZero() || !m.now.Before(st.bgPollAt)) {
			return m.pollHub()
		}
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case hub.RefreshIntent, hub.AttachIntent, hub.PeekIntent, hub.DispatchIntent, hub.ReplyIntent,
			hub.DecideIntent, hub.StopIntent, hub.ArchiveIntent, hub.ForkIntent, hub.LeaveIntent, hubDecidedMsg:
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
// quits).
func (m *Model) openHub(root bool) {
	if m.hub() != nil {
		return
	}
	m.unfocusFooter()
	title := m.s.Info().Name
	if title == "" {
		title = m.s.ID()
	}
	o := hub.Options{
		Workspace: m.s.Info().WorkspacePath, Model: m.s.Model(), Version: m.o.Version,
		DaemonVersion: m.o.Caps.Version, CanSubmit: m.o.Role.CanSubmit(), CanApprove: m.o.Role.CanApprove(),
		Root: root, Live: false, Motion: m.o.Motion,
	}
	if o.Workspace == "" {
		o.Workspace = m.o.Workspace
	}
	if !root {
		o.CameFrom, o.CameFromTitle = m.s.ID(), title
	}
	h := hub.New(o)
	m.dlg.Push(h)
	hubUI(m).pollAt = time.Time{}
}

// pollHub reads the overview (or the session list fallback).
func (m *Model) pollHub() tea.Cmd {
	st := hubUI(m)
	st.inflight = true
	link, ctx := m.o.Link, m.ctx
	overview := m.gate(string(daemonlink.GateOverview))
	return async(func() func(*Model) tea.Cmd {
		var entries []hub.Entry
		var err error
		if overview {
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
			st.pollAt = m.now.Add(next)
			st.bgPollAt = m.now.Add(30*time.Second + st.errBackoff)
			if err == nil {
				need, others := 0, 0
				for i := range entries {
					e := &entries[i]
					if e.SessionID == m.s.ID() || e.Kind == "subagent" || e.Status == hub.StatusArchived {
						continue
					}
					others++
					if e.NeedsInput || e.Status == hub.StatusNeedsInput {
						need++
					}
				}
				fs := foot(m)
				fs.needYou, fs.others = need, others
			}
			if h := m.hub(); h != nil {
				h.SetOverview(entries, errText, m.now, !overview)
			}
			return nil
		}
	})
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
		if r.Quit {
			return quit
		}
		m.dlg.Remove(hub.ID)
		return nil
	case hub.AttachIntent:
		return m.attachFromHub(r.SessionID)
	case hub.PeekIntent:
		return m.peek(r.SessionID)
	case hub.DispatchIntent:
		ws := m.s.Info().WorkspacePath
		if ws == "" {
			ws = m.o.Workspace
		}
		name := dispatchTitle(r.Text)
		caps, environ := m.o.Caps, m.launchEnviron()
		return async(func() func(*Model) tea.Cmd {
			info, err := link.CreateSession(ctx, name, ws, newIdemKey())
			envErr := error(nil)
			if err == nil && environ != nil {
				// Before the first turn: its commands see this shell's
				// PATH, virtualenv, ... as the launcher's session does.
				_, envErr = daemonlink.ApplyLaunchEnv(ctx, link, caps, info.ID, environ)
			}
			if err == nil {
				err = asAttached(ctx, link, own, info.ID, daemonlink.RoleController, func() error {
					_, err := link.Submit(ctx, info.ID, r.Text, daemonlink.SubmitOptions{IdempotencyKey: newIdemKey()})
					return err
				})
			}
			return func(m *Model) tea.Cmd {
				h := m.hub()
				if err != nil {
					if h != nil {
						h.DispatchFailed(r.Text, rpcErrText(err))
					}
					return nil
				}
				if envErr != nil {
					m.toasts.Show("the new session's commands do not get this shell's environment: "+rpcErrText(envErr), m.now, 5*time.Second)
				}
				if h != nil {
					h.Dispatched(info.ID, name, m.now)
				}
				if r.Attach {
					return m.attachFromHub(info.ID)
				}
				hubUI(m).pollAt = m.now.Add(500 * time.Millisecond)
				return nil
			}
		})
	case hub.ReplyIntent:
		mode := r.Mode
		steer := m.gate(string(daemonlink.GateSteer))
		queue := m.gate(string(daemonlink.GateTurnQueue))
		return async(func() func(*Model) tea.Cmd {
			var err error
			result := "sent"
			err = asAttached(ctx, link, own, r.SessionID, daemonlink.RoleController, func() error {
				var err error
				switch {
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
					h.ReplyDone(result, err, r.Text)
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
				h.Toast("stopping needs a controller role")
			}
			return nil
		}
		return async(func() func(*Model) tea.Cmd {
			err := asAttached(ctx, link, own, r.SessionID, daemonlink.RoleController, func() error {
				return link.Cancel(ctx, r.SessionID, r.TurnID)
			})
			return func(m *Model) tea.Cmd {
				if h := m.hub(); h != nil {
					if err != nil {
						h.Toast("stop failed: " + rpcErrText(err))
					} else if r.SessionID == m.s.ID() {
						h.Toast("stopped")
					} else {
						h.Toast("stopped · x again to archive")
					}
				}
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	case hub.ArchiveIntent:
		if !m.gate(string(daemonlink.GateArchive)) {
			if h != nil {
				h.Toast("archiving needs daemon support (session.archive)")
			}
			return nil
		}
		if r.SessionID == m.s.ID() {
			if h != nil {
				h.Toast("cannot archive the session you are attached to")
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
						h.Toast("archive failed: " + rpcErrText(err))
					} else {
						h.Toast("archived · it stays in sxh-daemon and can be restored")
					}
				}
				hubUI(m).pollAt = m.now
				return nil
			}
		})
	case hub.ForkIntent:
		if !m.gate(string(daemonlink.GateFork)) {
			if h != nil {
				h.Toast("forking needs daemon support (fork)")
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
						h.Toast("fork failed: " + rpcErrText(err))
					} else {
						h.Dispatched(res.ID, res.Name, m.now)
						h.Toast("forked · send a prompt to start")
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
	if _, err := link.Attach(ctx, sid, role); err != nil {
		return err
	}
	defer func() { _ = link.Detach(ctx, sid) }()
	return fn()
}

// hubDecidedMsg reports a decision made from the peek.
type hubDecidedMsg struct {
	sessionID string
	approve   bool
	err       error
}

type errString string

func (e errString) Error() string { return string(e) }

// dispatchTitle names a dispatched session after its first line.
func dispatchTitle(text string) string {
	first := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	return clip(first, 40)
}

// peek loads the peek panel data of a session.
func (m *Model) peek(id string) tea.Cmd {
	if id == m.s.ID() {
		if h := m.hub(); h != nil {
			h.SetPeek(peekFrom(m.s))
		}
		return nil
	}
	link, ctx := m.o.Link, m.ctx
	tree := m.gate(string(daemonlink.GateSessionTree))
	return async(func() func(*Model) tea.Cmd {
		snap, err := link.Attach(ctx, id, daemonlink.RoleObserver)
		if err == nil {
			_ = link.Detach(ctx, id)
		}
		var child []state.Approval
		var titles map[string]string
		if err == nil && tree {
			child, titles = childApprovals(ctx, link, id)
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
			d := peekFrom(s)
			d.SessionID = id
			d.Approvals = append(d.Approvals, child...)
			d.ChildTitles = titles
			h.SetPeek(d)
			return nil
		}
	})
}

// childApprovals reads the pending approvals of a session's subagent
// descendants (session.tree, then permission.list per waiting child), so
// the peek of a root row can show and decide them (HUB-13). Deciding goes
// through TUI-3's path, which attaches to the child as approver; the
// decision is recorded against the child.
func childApprovals(ctx context.Context, link daemonlink.Link, id string) ([]state.Approval, map[string]string) {
	var r struct {
		Root state.TreeNode `json:"root"`
	}
	if link.Call(ctx, "session.tree", map[string]any{"session_id": id}, &r) != nil {
		return nil, nil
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
	return out, titles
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
	return d
}

// attachFromHub opens a session in the conversation view.
func (m *Model) attachFromHub(id string) tea.Cmd {
	if id == "" {
		return nil
	}
	if id == m.s.ID() {
		m.dlg.Remove(hub.ID)
		return nil
	}
	return m.switchTo(id, nil)
}

// switchTo attaches to session id and shows it; the current session is
// parked (draft, mirror and scroll kept) and detached. after runs once
// the new session is shown.
func (m *Model) switchTo(id string, after func(m *Model) tea.Cmd) tea.Cmd {
	link, ctx, role, old := m.o.Link, m.ctx, m.o.Role, m.s.ID()
	return async(func() func(*Model) tea.Cmd {
		snap, err := link.Attach(ctx, id, role)
		if err == nil && old != id {
			_ = link.Detach(ctx, old)
		}
		return func(m *Model) tea.Cmd {
			if err != nil {
				msg := "could not open the session: " + rpcErrText(err)
				if h := m.hub(); h != nil {
					h.Toast(msg)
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
	outgoing := m.comp.Value()
	st.parked[m.s.ID()] = &parkedSession{s: m.s, tr: m.tr, draft: outgoing}
	// The composer keeps drafts per session (drafts.json): SetSession
	// stores the outgoing draft under the outgoing session and loads the
	// incoming session's saved draft into an empty composer. A parked
	// draft is fresher than the saved one.
	m.comp.SetSession(snap.Session.ID)
	p := st.parked[snap.Session.ID]
	switch {
	case p != nil:
		m.comp.SetValue(p.draft)
	case outgoing != "":
		m.comp.SetValue("")
	}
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
