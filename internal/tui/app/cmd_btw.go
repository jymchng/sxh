package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/btw"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// /btw <question> (CMD-26, docs/cc-parity/research/btw.md):
// session.side_query answers from the session's context without storing
// anything; the answer streams as ephemeral side_query.delta events for
// our query_id, and the pane shows `Answering…` until it is whole, as
// Claude Code 2.1.353 does (CMD-130). Esc cancels a running query (session.side_query.cancel).
// The daemon keeps no side-question history, so the TUI keeps this run's
// answered exchanges per session (tab browses, as [ ] and ⇧←/→; x clears);
// /btw alone reopens the last one.

func init() {
	commands.Register(&commands.Command{
		Name: "btw", ArgHint: "[question]", Description: "Ask a side question without interrupting the model",
		Gate: string(daemonlink.GateSideQuery),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.sideQuery(strings.TrimSpace(args))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case btw.Copy, btw.Fork, btw.Closed, btw.ClearHistory, btw.Agents:
			return handleBtwMsg
		}
		return nil
	})
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "side_query.delta" && ev.Type != "side_query.retrying" {
			return nil
		}
		p, _ := m.dlg.Get(btw.ID).(*btw.Panel)
		if p == nil {
			return nil
		}
		var d struct {
			QueryID      string `json:"query_id"`
			Delta        string `json:"delta"`
			Attempt      int    `json:"attempt"`
			MaxRetries   int    `json:"max_retries"`
			RetryDelayMs int64  `json:"retry_delay_ms"`
			ErrorStatus  int    `json:"error_status"`
		}
		if ev.Decode(&d) != nil || d.QueryID != p.QueryID {
			return nil
		}
		if ev.Type == "side_query.retrying" {
			// Claude Code's "<API error> · retrying in Ns · attempt N/M".
			p.Retry = &btw.Retry{Attempt: d.Attempt, MaxRetries: d.MaxRetries, Status: d.ErrorStatus,
				At: m.now.Add(time.Duration(d.RetryDelayMs) * time.Millisecond)}
			return nil
		}
		p.Retry = nil
		p.Delta(d.Delta)
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		p, _ := m.dlg.Get(btw.ID).(*btw.Panel)
		if p == nil {
			return time.Time{}
		}
		var ds []time.Time
		if u := p.CopiedUntil(); u.After(m.now) {
			ds = append(ds, u)
		}
		if !p.Done {
			ds = append(ds, anim.SpinnerDeadline(p.Started, m.now, m.motion()))
			if p.Retry != nil && p.Retry.At.After(m.now) {
				// The countdown ticks each second.
				ds = append(ds, m.now.Add(p.Retry.At.Sub(m.now)%time.Second+time.Millisecond))
			}
		}
		return anim.Earliest(ds...)
	})
	// A request that arrived while the pane is up waits under it (the
	// pane says so). A running query whose pane went away (Esc) is
	// cancelled.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		p, _ := m.dlg.Get(btw.ID).(*btw.Panel)
		if p != nil {
			p.Rows, p.Motion = m.h, m.motion()
			p.Waiting = m.dlg.Top() == dialogs.Dialog(p) && m.paneRequestWaiting()
			m.btwAgents(p)
		}
		id, _ := m.s.Ext(extBtwRunning).(string)
		if id == "" || (p != nil && p.QueryID == id) {
			return nil
		}
		m.s.SetExt(extBtwRunning, "")
		return call(m, "session.side_query.cancel", map[string]any{"session_id": m.sid(), "query_id": id},
			func(m *Model, _ struct{}, _ error) tea.Cmd { return nil })
	})
}

// btwAgents sets the pane's agents hint and its ←: Claude Code shows
// the footer's agents hint after the pane's key hints, without the 10 s
// limit, and takes ← to the agents view, while its background service
// holds the session (2.1.337 btw pane: Re = Gt() && !sr(); ZGi is gW
// with restingHintExpired false; 2.1.341 live: `c to copy · f to fork ·
// esc to close · ← for agents` once the agents view had opened, none in
// a session that never left the terminal). sxh's equivalent: the agents
// view opened in this client (hubState.held).
func (m *Model) btwAgents(p *btw.Panel) {
	st := hubUI(m)
	p.Agents, p.LeftAgents = nil, false
	if !st.held || !m.leftOpensAgents() {
		return
	}
	p.LeftAgents = true
	fs := foot(m)
	need, done := fs.needYou, 0
	if v := statusValues[hub.ValDone](m); v != "" {
		done, _ = strconv.Atoi(v)
	}
	cue := statusValues[hub.ValNeedCue](m)
	for _, r := range hub.AgentsRuns(m.g.Left, need, done, cue, true) {
		p.Agents = append(p.Agents, btw.Seg{Text: r.Text, Tok: r.Tok})
	}
}

// extBtwRunning holds the query id of a running side question.
const extBtwRunning = "tui4.btw.running"

// extBtwHistory holds the answered side questions of this TUI run, per
// session id (map[string][]btw.Exchange), oldest first.
const extBtwHistory = "tui.btw.history"

// extBtwForkAborted marks a /btw fork aborted with Esc or Ctrl+C while
// agent.fork ran.
const extBtwForkAborted = "tui.btw.fork_aborted"

// wheelPanel scrolls the /btw answer when the wheel turns over the pane.
func (m *Model) wheelPanel(msg tea.MouseWheelMsg) bool {
	p, _ := m.dlg.Top().(*btw.Panel)
	l := m.ti.lay
	if p == nil || l.paneTop <= 0 || msg.Y < l.paneTop {
		return false
	}
	switch msg.Button {
	case tea.MouseWheelUp:
		p.ScrollBy(-btw.ScrollStep)
	case tea.MouseWheelDown:
		p.ScrollBy(btw.ScrollStep)
	default:
		return false
	}
	return true
}

func (m *Model) btwHistory() []btw.Exchange {
	h, _ := m.s.Ext(extBtwHistory).(map[string][]btw.Exchange)
	return h[m.sid()]
}

func (m *Model) setBtwHistory(xs []btw.Exchange) {
	h, _ := m.s.Ext(extBtwHistory).(map[string][]btw.Exchange)
	if h == nil {
		h = map[string][]btw.Exchange{}
		m.s.SetExt(extBtwHistory, h)
	}
	h[m.sid()] = xs
}

// openBtw pushes a panel with this session's earlier exchanges.
func (m *Model) openBtw(p *btw.Panel, earlier []btw.Exchange) tea.Cmd {
	p.Earlier = append([]btw.Exchange(nil), earlier...)
	p.Rows, p.Motion, p.Started = m.h, m.motion(), m.now
	p.MidTurn = m.busy()
	// The answer is drawn as an assistant message's text is (Claude
	// Code's pane uses its Markdown component).
	p.Markdown = func(text string, w int) []string {
		return transcript.MarkdownLines(text, w, m.w, m.trOptions())
	}
	return m.Push(p)
}

func newQueryID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "sq_tui_" + hex.EncodeToString(b[:])
}

type sideAnswer struct {
	QueryID string `json:"query_id"`
	Answer  string `json:"answer"`
	Model   string `json:"model"`
	// Synthetic: the daemon's text in place of an answer (feature
	// side_query_synthetic).
	Synthetic bool `json:"synthetic"`
}

func (m *Model) sideQuery(q string) tea.Cmd {
	if q == "" {
		// Claude Code reopens the last exchange.
		if hist := m.btwHistory(); len(hist) > 0 {
			last := hist[len(hist)-1]
			p := btw.New("", last.Question, m.gate(string(GateAgentFork)) && m.o.Role.CanSubmit())
			p.Finish(last.Answer, "", "")
			return m.openBtw(p, hist[:len(hist)-1])
		}
		return m.record("btw", "", "Usage: /btw <your question>", recSystem, toastFallback("Usage: /btw <your question>", 5*time.Second))
	}
	if !m.o.Role.CanSubmit() {
		// Claude Code's text for a session viewed read-only.
		m.toast("Side questions aren't available when viewing a session read-only", 5*time.Second)
		return nil
	}
	id := newQueryID()
	p := btw.New(id, q, m.gate(string(GateAgentFork)) && m.o.Role.CanSubmit())
	open := m.openBtw(p, m.btwHistory())
	m.s.SetExt(extBtwRunning, id)
	params := map[string]any{"session_id": m.sid(), "question": q, "query_id": id}
	return tea.Batch(open, call(m, "session.side_query", params, func(m *Model, r sideAnswer, err error) tea.Cmd {
		if running, _ := m.s.Ext(extBtwRunning).(string); running == id {
			m.s.SetExt(extBtwRunning, "")
		}
		if err == nil && r.Answer != "" && !r.Synthetic {
			// The history keeps an answer even when its panel has closed
			// (Claude Code appends when the answer lands).
			m.setBtwHistory(append(m.btwHistory(), btw.Exchange{Question: q, Answer: r.Answer}))
		}
		cur, _ := m.dlg.Get(btw.ID).(*btw.Panel)
		if cur == nil || cur.QueryID != id {
			return nil // closed or replaced
		}
		if err != nil {
			var re *daemonlink.RPCError
			if errors.As(err, &re) && re.Code == daemonlink.CodeConflict && strings.Contains(re.Message, "cancel") {
				return nil
			}
			// An older daemon (no side_query_synthetic) fails the
			// request: Claude Code's bracketed text, from this side.
			cur.Synthetic = true
			cur.Finish("(API error: "+strings.TrimPrefix(errText(err), "API Error: ")+")", "", "")
			return nil
		}
		cur.Synthetic = r.Synthetic
		cur.Finish(r.Answer, r.Model, "")
		return nil
	}))
}

func handleBtwMsg(m *Model, msg tea.Msg) tea.Cmd {
	switch r := msg.(type) {
	case btw.Copy:
		// The panel's footer says "Copied to clipboard"; only a failure
		// becomes a toast.
		text := r.Text
		return tea.Batch(tea.SetClipboard(text), func() tea.Msg {
			if err := nativeCopy(text); err != nil && !errors.Is(err, term.ErrNoClipboardTool) {
				return toastMsg{text: "Copy failed: " + err.Error(), d: 6 * time.Second}
			}
			return nil
		})
	case btw.Fork:
		// The panel says Forking… until the fork answers.
		return m.btwFork(r.Question, r.Answer, r.MidTurn)
	case btw.ClearHistory:
		hist := m.btwHistory()
		n := 0
		for n < len(hist) && n < len(r.Exchanges) && hist[n] == r.Exchanges[n] {
			n++
		}
		m.setBtwHistory(append([]btw.Exchange(nil), hist[n:]...))
		return nil
	case btw.Agents:
		// ← in the pane: the ← gesture (a solo ←), then the pane closes
		// and the agents view opens (Claude Code 2.1.337 btw pane: "fire"
		// runs the close, then the agents view; 2.1.341 live).
		if m.dlg.Get(btw.ID) == nil || !m.leftOpensAgents() {
			return nil
		}
		return m.leftGesture(true)
	case btw.Closed:
		// The update hook cancels the query once the panel is gone. A
		// fork under way is aborted: its agent is stopped when
		// agent.fork answers, and nothing is recorded.
		if r.AbortFork {
			m.s.SetExt(extBtwForkAborted, true)
		}
		return nil
	}
	return nil
}

// GateAgentFork opens agent.fork (a forked subagent started by a client).
const GateAgentFork daemonlink.Gate = "agent_fork_directive"

func init() { daemonlink.RegisterGate(GateAgentFork, []string{"agent.fork"}) }

// btwFork is the panel's f, as Claude Code outside coordinator mode: a
// forked subagent gets the conversation, the side answer and the side
// question as its directive. The client sends the question and its
// answer as extra_messages and the question as the directive; sxh-daemon
// sees the question repeated and sends it once (D346-26: 2.1.337 asked
// the fork twice). 2.1.346's fork request (captures
// cc-2.1.346/gap-wave-p4/btw.requests.jsonl, strings S346-31) has the
// directive, the answer, then "Pick up from the /btw answer above
// rather than answering again. …", which the daemon builds. Its outcome is a system
// line: `⑂ forked <name> (<id4>)`, `Nothing to fork yet. Send a message
// first.`, or `Couldn't fork: <error>`, recorded under `/btw <question>`
// (2.1.353, live: `❯ /btw what is the codeword` / `⎿ ⑂ forked
// what-is-the (1a3f)`). When the question was asked while a turn ran
// (midTurn), the outcome is a notice on the notifications row and
// nothing is recorded, whether or not the turn still runs (2.1.351 to
// 2.1.353, live; captures cc-2.1.353/btw).
func (m *Model) btwFork(q, a string, midTurn bool) tea.Cmd {
	closePanel := func(m *Model) {
		if p, _ := m.dlg.Get(btw.ID).(*btw.Panel); p != nil && p.Forking() {
			m.dlg.Remove(btw.ID)
		}
	}
	sys := func(m *Model, text string, o recOpts) tea.Cmd {
		if midTurn {
			m.midTurnResult(text)
			return nil
		}
		return m.record("btw", q, text, o, toastFallback(text, 6*time.Second))
	}
	if !m.hasConversation() && !m.hasCommandRecord() {
		closePanel(m)
		return sys(m, "Nothing to fork yet. Send a message first.", recSystem)
	}
	if !m.gate(string(GateAgentFork)) {
		closePanel(m)
		return sys(m, "Couldn't fork: sxh-daemon cannot start a forked agent (agent.fork)", recUser)
	}
	m.s.SetExt(extBtwForkAborted, false)
	params := map[string]any{
		"session_id": m.sid(), "directive": q, "origin": "btw",
		"extra_messages": []map[string]string{{"role": "user", "text": q}, {"role": "assistant", "text": a}},
	}
	return call(m, "agent.fork", params, func(m *Model, r struct {
		ChildSessionID string `json:"child_session_id"`
		Name           string `json:"name"`
	}, err error) tea.Cmd {
		closePanel(m)
		if aborted, _ := m.s.Ext(extBtwForkAborted).(bool); aborted {
			m.s.SetExt(extBtwForkAborted, false)
			if err != nil || r.ChildSessionID == "" {
				return nil
			}
			return call(m, "agent.cancel", map[string]any{"session_id": r.ChildSessionID}, func(*Model, map[string]any, error) tea.Cmd { return nil })
		}
		if err != nil {
			msg := errText(err)
			var re *daemonlink.RPCError
			if errors.As(err, &re) {
				if d, ok := re.Data.(string); ok && strings.TrimSpace(d) != "" {
					msg = d
				}
			}
			return sys(m, "Couldn't fork: "+msg, recUser)
		}
		id4 := r.ChildSessionID
		if len(id4) > 4 {
			id4 = id4[len(id4)-4:]
		}
		return sys(m, m.g.Fork+" forked "+r.Name+" ("+id4+")", recSystem)
	})
}

// hasCommandRecord reports a local command's record in the conversation:
// Claude Code 2.1.353 forks a side question from a session that holds
// nothing else (live: `/btw` → `Usage: …`, then `/btw <question>`, `f` →
// `⑂ forked what-is-the (1a3f)`; captures cc-2.1.353/btw/NOTES.md).
func (m *Model) hasCommandRecord() bool {
	for _, it := range m.s.Items() {
		if it.Type == ItemLocalCommand {
			return true
		}
	}
	return false
}
