package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Queued prompts (COMP-28..31, COMP-36, COMP-37; design §5.6; the key
// table is docs/cc-parity/research/composer-keys.md). Enter while a turn
// runs queues the prompt: in the daemon (turn.submit{queue:true}) when it
// has a turn queue, else locally (submit.go).
//
// Up on the first row of the composer takes the queued prompts back for
// editing (turn.queue.remove for daemon turns). Like Claude Code 2.1.335
// there are two flows:
//
//   - the default takes all of them back at once, above the draft;
//   - with SXH_KB_COHESION_FIXES=1 (Claude Code:
//     CLAUDE_CODE_KB_COHESION_FIXES) Up selects the newest queued prompt,
//     Up again an older one, Up on the oldest goes on to history; Down
//     moves back toward the newest and then leaves; Enter takes the
//     selected prompt back; Esc or an edit leaves the selection.
//
// Ctrl+X Ctrl+S / Alt+S sends the draft, or the queued prompts, to the
// running turn now (turn.steer, gated on turn_steer): the input shows as
// "Sent" until the turn takes it at its next tool round (turn.steered),
// and becomes a queued turn if the turn ends first. With
// SXH_QUEUE_ENTER_SENDS=1 (Claude Code: the tengu_jiggly_mochi flag, off
// in the binary) Enter on an empty composer does the same for the queued
// prompts. An Esc interrupt cancels only the active turn: queued turns
// stay queued and run next.

// The composer placeholders while prompts are queued (Claude Code's
// strings, composer-keys.md §4).
const (
	queuedPlaceholder       = "Press up to edit queued messages"
	queuedPlaceholderSend   = "Press up to edit queued messages, Enter to send them now"
	queuedSelectPlaceholder = "Press up to select a queued message, then Enter to edit it"
	queuedSelectSend        = "Press up to select a queued message to edit, or Enter to send them now"
	queuedSelectedOlder     = "Press Enter to edit the selected message, or up again for an older one"
	queuedSelectedOldest    = "Press Enter to edit the selected message, or up again for history"
)

// The environment switches of the two opt-in flows.
const (
	envQueueSelect     = "SXH_KB_COHESION_FIXES"
	envQueueEnterSends = "SXH_QUEUE_ENTER_SENDS"
)

// localQueueID is queuedRef.id for a prompt in the local queue.
const localQueueID = ""

// selectionEditKeys leave a queue selection even when they change
// nothing (Claude Code: Backspace, Delete, Ctrl+K/U/W).
var selectionEditKeys = map[string]bool{
	"backspace": true, "ctrl+h": true, "shift+backspace": true, "delete": true,
	"ctrl+k": true, "ctrl+u": true, "ctrl+w": true,
}

// queueState is the queue feature's per-model state.
type queueState struct {
	selectFlow bool // Up selects one queued prompt instead of taking all
	enterSends bool // Enter on an empty composer sends the queue now
	// sel is the selected queued prompt and selDraft the draft when it
	// was selected: an edit of the draft leaves the selection.
	sel      *queuedRef
	selDraft string
	hint     string // the placeholder this feature set
}

func queueUI(m *Model) *queueState { return feature[queueState](m, "compq.queue") }

func envOn(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		st := queueUI(m)
		st.selectFlow, st.enterSends = envOn(envQueueSelect), envOn(envQueueEnterSends)
		return nil
	})
	RegisterKeyHook(queueKeys)
	RegisterLiveRows(func(m *Model, w int) []string { return m.steerLiveRows(w) })
	RegisterActionHandler(keymap.ComposerSendNow, func(m *Model, _ string) tea.Cmd { return m.sendNow() })
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		m.queueSelIndex() // drops a stale selection
		m.syncQueuePlaceholder()
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(unqueuedMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.unqueued(msg.(unqueuedMsg)) }
		}
		if _, ok := msg.(steeredMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.steered(msg.(steeredMsg)) }
		}
		return nil
	})
}

// queuedCount is the number of the user's prompts waiting (daemon and
// local). Inputs the daemon queued itself (state.Turn.FromUser) are not
// counted, shown or touched anywhere in this file.
func (m *Model) queuedCount() int { return len(m.s.QueuedUserTurns()) + len(m.queue) }

// queuedRefs lists the queued prompts, oldest first: the daemon's queued
// turns by position, then the local queue (as the queue view shows them).
func (m *Model) queuedRefs() []queuedRef {
	var refs []queuedRef
	for _, t := range m.s.QueuedUserTurns() {
		refs = append(refs, queuedRef{id: t.ID, text: t.Input})
	}
	for i, q := range m.queue {
		refs = append(refs, queuedRef{text: q.draft(), local: i, shell: q.kind == inputShell})
	}
	return refs
}

// queueSelIndex is the index of the selected queued prompt in
// queuedRefs, or -1. The selection ends when its prompt left the queue
// or the draft changed.
func (m *Model) queueSelIndex() int {
	st := queueUI(m)
	if st.sel == nil {
		return -1
	}
	if m.comp.Value() == st.selDraft {
		for i, r := range m.queuedRefs() {
			if r.id == st.sel.id && r.text == st.sel.text && (r.id != localQueueID || r.local == st.sel.local) {
				return i
			}
		}
	}
	st.sel = nil
	return -1
}

func (m *Model) selectQueued(r queuedRef) {
	st := queueUI(m)
	st.sel, st.selDraft = &r, m.comp.Value()
}

// queuePlaceholder is the hint for the empty composer while prompts are
// queued ("" when there are none or this client cannot submit).
func (m *Model) queuePlaceholder() string {
	st := queueUI(m)
	if m.queuedCount() == 0 || !m.o.Role.CanSubmit() {
		return ""
	}
	switch sel := m.queueSelIndex(); {
	case sel == 0:
		return queuedSelectedOldest
	case sel > 0:
		return queuedSelectedOlder
	}
	switch send := st.enterSends && m.canSendNow(); {
	case send && st.selectFlow:
		return queuedSelectSend
	case send:
		return queuedPlaceholderSend
	case st.selectFlow:
		return queuedSelectPlaceholder
	}
	return queuedPlaceholder
}

// syncQueuePlaceholder shows the queue hint while prompts are queued
// (and leaves any other feature's placeholder alone).
func (m *Model) syncQueuePlaceholder() {
	st := queueUI(m)
	cur, want := m.comp.Placeholder(), m.queuePlaceholder()
	if cur != "" && cur != st.hint {
		return // another feature's placeholder
	}
	if cur != want {
		m.comp.SetPlaceholder(want)
	}
	st.hint = want
}

// canSendNow reports a running turn the daemon can steer.
func (m *Model) canSendNow() bool {
	return (m.gate(string(daemonlink.GateSendNow)) || m.gate(string(daemonlink.GateSteer))) && m.s.ActiveTurn() != nil
}

// queueKeys handles the composer keys that act on queued prompts, before
// the composer sees them (composer-keys.md §3).
func queueKeys(m *Model, msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
	if !m.o.Role.CanSubmit() || m.comp.Disabled() != "" || m.comp.Searching() {
		return nil, false
	}
	st := queueUI(m)
	refs := m.queuedRefs()
	sel := m.queueSelIndex()
	if sel >= 0 {
		switch {
		case a == keymap.AppEscape:
			st.sel = nil
			return nil, true
		case a == keymap.ComposerSubmit && !m.comp.MenuOpen():
			return m.takeBack(refs[sel : sel+1]), true
		case selectionEditKeys[msg.Keystroke()]:
			st.sel = nil // an editing key leaves the selection, then acts
			sel = -1
		}
	}
	switch {
	case m.comp.UpEdge(msg, string(a)):
		if len(refs) == 0 || m.comp.ShellMode() || m.comp.ClearedDraftPending() {
			return nil, false // history; a cleared draft comes back first
		}
		if !st.selectFlow {
			return m.takeBack(refs), true
		}
		switch {
		case sel < 0:
			m.selectQueued(refs[len(refs)-1])
		case sel > 0:
			m.selectQueued(refs[sel-1])
		default:
			st.sel = nil
			return nil, false // past the oldest: on to history
		}
		return nil, true
	case sel >= 0 && m.comp.DownEdge(msg, string(a)):
		if sel+1 < len(refs) {
			m.selectQueued(refs[sel+1])
		} else {
			st.sel = nil
		}
		return nil, true
	case a == keymap.ComposerSubmit && st.enterSends && len(refs) > 0 && m.comp.Empty() && !m.comp.MenuOpen() && m.canSendNow():
		if m.gate(string(daemonlink.GateSendNow)) {
			return m.sendQueuedNow(true), true // Claude Code's empty Enter interrupts (dGt)
		}
		return m.sendNow(), true
	}
	return nil, false
}

// takeBack moves queued prompts into the composer, above the draft (one
// per line; the caret keeps its place in the draft), and removes them
// from the queue: turn.queue.remove for the daemon's queued turns.
func (m *Model) takeBack(refs []queuedRef) tea.Cmd {
	queueUI(m).sel = nil
	var texts []string
	var local []int
	remote := false
	for _, r := range refs {
		texts = append(texts, r.text)
		if r.id == localQueueID {
			local = append(local, r.local)
		} else {
			remote = true
		}
	}
	for i := len(local) - 1; i >= 0; i-- { // highest index first
		if k := local[i]; k < len(m.queue) {
			m.queue = append(m.queue[:k:k], m.queue[k+1:]...)
		}
	}
	rest, cur := m.comp.Value(), m.comp.Cursor()
	draft := joinTaken(texts, rest)
	m.comp.SetValue(draft)
	if rest != "" {
		m.comp.SetCursor(len([]rune(draft)) - len([]rune(rest)) + cur)
	}
	if !remote {
		return nil
	}
	refs = append([]queuedRef(nil), refs...)
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		r := unqueuedMsg{refs: refs, draft: draft, rest: rest}
		for i, q := range refs {
			if q.id == localQueueID {
				continue
			}
			var out state.Turn
			if err := link.Call(ctx, "turn.queue.remove", map[string]any{"session_id": sid, "turn_id": q.id}, &out); err != nil {
				refs[i].started = true
				if r.err == nil {
					r.err = err
				}
			}
		}
		return r
	}
}

// joinTaken is the draft after a take-back: the prompts, one per line,
// then the draft that was there.
func joinTaken(texts []string, rest string) string {
	if rest != "" {
		texts = append(append([]string(nil), texts...), rest)
	}
	return strings.Join(texts, "\n")
}

// queuedRef is one queued prompt: a daemon turn (id) or an entry of the
// local queue (id "", local its index).
type queuedRef struct {
	id, text string
	local    int
	shell    bool // a queued `!` command of the local queue
	started  bool // turn.queue.remove failed: the turn already started
}

// unqueuedMsg is the outcome of a take-back.
type unqueuedMsg struct {
	refs        []queuedRef
	draft, rest string // the draft after the take-back, and before it
	err         error
}

// unqueued handles turns that could not be taken back (they had already
// started, or another client took them): they stay sent, so they leave
// the draft again when it is unchanged, and a toast says why.
func (m *Model) unqueued(r unqueuedMsg) tea.Cmd {
	if r.err == nil {
		return nil
	}
	n := 0
	var keep []string
	for _, q := range r.refs {
		if q.started {
			n++
		} else {
			keep = append(keep, q.text)
		}
	}
	if m.comp.Value() == r.draft {
		fromEnd := len([]rune(r.draft)) - m.comp.Cursor()
		v := joinTaken(keep, r.rest)
		m.comp.SetValue(v)
		m.comp.SetCursor(len([]rune(v)) - fromEnd)
	}
	m.toasts.Show(fmt.Sprintf("%d queued prompt(s) already started: %v", n, r.err), m.now, 6*time.Second)
	return nil
}

// sendNow sends the draft and the queued prompts to the running turn now
// (Ctrl+X Ctrl+S, Alt+S): turn.send_now when the daemon has it
// (sendnow.go), else turn.steer with the draft, or else with the queued
// prompts (joined), which leave the queue.
func (m *Model) sendNow() tea.Cmd {
	if m.gate(string(daemonlink.GateSendNow)) && m.o.Role.CanSubmit() && m.s.ActiveTurn() != nil {
		return m.sendQueuedNow(false)
	}
	if !m.gate(string(daemonlink.GateSteer)) {
		return m.unavailable("sending to the running turn", string(daemonlink.GateSteer))
	}
	if !m.o.Role.CanSubmit() {
		return nil
	}
	t := m.s.ActiveTurn()
	if t == nil {
		if !m.comp.Empty() {
			return m.compResult(m.comp.Do("composer:submit")) // idle: an ordinary send
		}
		m.toasts.Show("no running turn to send to", m.now, 3*time.Second)
		return nil
	}
	var text string
	var remove []string
	// A selected queued prompt means the queue, not the draft (Claude
	// Code's chat:sendNow).
	if v := strings.TrimSpace(m.comp.Expanded()); v != "" && !m.comp.ShellMode() && m.queueSelIndex() < 0 {
		text = v
		_ = m.comp.History().Append(historyEntry(m, v))
		m.comp.SetValue("")
	} else {
		var parts []string
		for _, q := range m.s.QueuedUserTurns() {
			parts = append(parts, q.Input)
			remove = append(remove, q.ID)
		}
		parts = append(parts, m.localPrompts()...)
		m.dropLocalPrompts() // commands and `!` input stay queued
		queueUI(m).sel = nil
		text = strings.Join(parts, "\n\n")
	}
	if strings.TrimSpace(text) == "" {
		m.toasts.Show("nothing to send", m.now, 3*time.Second)
		return nil
	}
	return m.steer(t.ID, text, remove)
}

// steer calls turn.steer, then removes the queued turns it absorbed.
func (m *Model) steer(turnID, text string, remove []string) tea.Cmd {
	link, ctx, sid, key := m.o.Link, m.ctx, m.s.ID(), newIdemKey()
	return func() tea.Msg {
		var out steerResult
		err := link.Call(ctx, "turn.steer", map[string]any{
			"session_id": sid, "turn_id": turnID, "input": text, "idempotency_key": key,
		}, &out)
		if err == nil {
			for _, id := range remove {
				var t state.Turn
				_ = link.Call(ctx, "turn.queue.remove", map[string]any{"session_id": sid, "turn_id": id}, &t)
			}
		}
		return steeredMsg{text: text, res: out, err: err, fromDraft: len(remove) == 0}
	}
}

// steerResult is the turn.steer result: "pending" waits for the turn's
// next tool round; "queued" means the turn ended first and the input
// became a queued turn (queued_turn_id).
type steerResult struct {
	InputID      string `json:"input_id"`
	Outcome      string `json:"outcome"`
	QueuedTurnID string `json:"queued_turn_id"`
}

// steeredMsg is the turn.steer result.
type steeredMsg struct {
	text      string
	res       steerResult
	fromDraft bool
	err       error
}

func (m *Model) steered(r steeredMsg) tea.Cmd {
	if r.err != nil {
		if m.comp.Empty() {
			m.comp.SetValue(r.text) // nothing typed is lost
		}
		m.toasts.Show("send now failed: "+r.err.Error(), m.now, 6*time.Second)
		return nil
	}
	if r.res.Outcome == "queued" {
		m.toasts.Show("the turn had ended: queued as the next prompt", m.now, 4*time.Second)
		return nil
	}
	m.toasts.Show("sent to the running turn", m.now, 3*time.Second)
	return nil
}

// steerLiveRows shows input sent to the running turn until the turn takes
// it at its next tool round (turn.steered), where the transcript then
// shows it as a user message.
func (m *Model) steerLiveRows(w int) []string {
	ps := m.s.PendingSteers()
	if len(ps) == 0 {
		return nil
	}
	var out []string
	for _, p := range ps {
		out = append(out, transcript.UserPrompt(p.Input, w, m.trOptions(), transcript.UserPromptStyle{Glyph: true, Dim: true, MaxLines: 2})...)
		out = append(out, m.th.Render(theme.Subtle, term.Truncate("  "+m.g.Gutter+"  Sent · read after the current step", w)))
	}
	return out
}

// queuedHint is the suffix of the "⎿  Queued" row: how to send now, when
// the daemon can steer a running turn.
func (m *Model) queuedHint() string {
	if !m.gate(string(daemonlink.GateSteer)) || m.s.ActiveTurn() == nil {
		return ""
	}
	ks := m.keys.KeysFor(keymap.Composer, keymap.ComposerSendNow)
	if len(ks) == 0 {
		return ""
	}
	return " · " + keymap.FormatKeys(ks[0]) + " to send now"
}

// queueRows renders the queued input under the running activity, as
// Claude Code 2.1.336 draws it: each queued prompt the way the
// transcript draws a sent one (`❯ text` on the user band, not dimmed), a
// queued command as `❯ /name args`, queued `!` input as `! command`, a
// blank row between them, and `⎿  Queued · ctrl+x ctrl+s to send now`
// under the last. While a queued prompt is selected (COMP-36) it carries
// the pointer in the selection colour and the others lose theirs and
// dim. The first prompt of a goal set during the turn (`Goal set:
// <condition>`, not editable) is listed after them.
func (m *Model) queueRows(w int) []string {
	refs := m.queuedRefs()
	goals := m.queuedGoalStarts()
	if len(refs) == 0 && len(goals) == 0 {
		return nil
	}
	sel := m.queueSelIndex()
	o := m.trOptions()
	var out []string
	add := func(rows []string) {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, rows...)
	}
	for i, r := range refs {
		if r.shell {
			add(m.queuedShellRows(strings.TrimPrefix(r.text, "!"), w))
			continue
		}
		st := transcript.UserPromptStyle{Glyph: sel < 0 || i == sel, Dim: sel >= 0 && i != sel, Selected: i == sel, MaxLines: 2}
		add(transcript.UserPrompt(r.text, w, o, st))
	}
	for _, g := range goals {
		add(transcript.UserPrompt(g, w, o, transcript.UserPromptStyle{Glyph: sel < 0, Dim: sel >= 0, MaxLines: 2}))
	}
	return append(out, m.th.Render(theme.Subtle, "  "+m.g.Gutter+"  Queued"+m.queuedHint()))
}

// queuedShellRows draws queued `!` input as the transcript draws a shell
// command: `! command`, the `!` in the shell colour.
func (m *Model) queuedShellRows(command string, w int) []string {
	lines := term.WrapIndent(term.Sanitize(command, term.Inline), w, "! ", "  ")
	if len(lines) > 2 {
		lines = lines[:2]
	}
	if len(lines) > 0 && strings.HasPrefix(lines[0], "!") {
		lines[0] = m.th.Render(theme.ShellBorder, "!") + lines[0][1:]
	}
	return lines
}

// queuedGoalStarts lists the first prompts of goals set while the turn
// runs that the daemon still holds ("Goal set: <condition>"): the
// running turn takes them at its next tool round.
func (m *Model) queuedGoalStarts() []string {
	var out []string
	for _, t := range m.s.QueuedTurns() {
		if t.Source() == "system" && t.Metadata["trigger"] == "goal_start" {
			cond := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(t.Input, "\n", 2)[0], "Work toward this goal and stop when it is met:"))
			out = append(out, "Goal set: "+cond)
		}
	}
	return out
}
