package hub

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the hub's dialog id.
const ID = "hub"

// PollEvery is the hub refresh cadence while it is visible (HUB-17).
const PollEvery = 2 * time.Second

// Spinner step of animating hub rows (HUB-15: 160 ms, one shared phase).
const spinStep = 160 * time.Millisecond

// freshFor is how long after its last activity a running row animates.
const freshFor = 5 * time.Second

// maxAnimating bounds the rows that spin at once (HUB-15).
const maxAnimating = 12

// Hub keymap context and actions (HUB-11). Printable keys (space, x) act
// only while the dispatch input is empty; otherwise they are text.
const (
	Context keymap.Context = "agentsHub"

	ActUp       keymap.Action = "hub:up"
	ActDown     keymap.Action = "hub:down"
	ActTop      keymap.Action = "hub:top"
	ActBottom   keymap.Action = "hub:bottom"
	ActGroupUp  keymap.Action = "hub:groupPrev"
	ActGroupDn  keymap.Action = "hub:groupNext"
	ActOpen     keymap.Action = "hub:open"
	ActAttach   keymap.Action = "hub:attach"
	ActPeek     keymap.Action = "hub:peek"
	ActStop     keymap.Action = "hub:stop"
	ActFork     keymap.Action = "hub:fork"
	ActRefresh  keymap.Action = "hub:refresh"
	ActDispOpen keymap.Action = "hub:dispatchOpen"
	ActBack     keymap.Action = "hub:back"
)

func init() {
	keymap.RegisterContext(Context, keymap.Global)
	for _, b := range []struct {
		a    keymap.Action
		desc string
		keys []string
	}{
		{ActUp, "Select the previous session", []string{"up"}},
		{ActDown, "Select the next session", []string{"down"}},
		{ActTop, "Select the first session", []string{"home", "pgup"}},
		{ActBottom, "Select the last session", []string{"end", "pgdown"}},
		{ActGroupUp, "Jump to the previous group", []string{"alt+up"}},
		{ActGroupDn, "Jump to the next group", []string{"alt+down"}},
		{ActOpen, "Attach to the session, or dispatch the typed task", []string{"enter"}},
		{ActAttach, "Attach to the selected session", []string{"right"}},
		{ActPeek, "Peek at the selected session", []string{"space"}},
		{ActStop, "Stop the turn; again within 2 s archives the session", []string{"x", "alt+x"}},
		{ActFork, "Fork the selected session", []string{"alt+f"}},
		{ActRefresh, "Refresh the list now", []string{"alt+l"}},
		{ActDispOpen, "Dispatch the typed task and attach", []string{"alt+enter"}},
		{ActBack, "Close the peek, clear the input, or leave the hub", []string{"esc"}},
	} {
		keymap.RegisterAction(keymap.ActionInfo{Name: b.a, Description: b.desc})
		for _, k := range b.keys {
			keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: k, Action: b.a})
		}
	}
}

// ---- intents (handled by the app) ----

type (
	// RefreshIntent asks for a new overview now.
	RefreshIntent struct{}
	// AttachIntent opens a session in the conversation view.
	AttachIntent struct{ SessionID string }
	// PeekIntent loads the peek data of a session.
	PeekIntent struct{ SessionID string }
	// DispatchIntent creates a session with a first turn (HUB-10).
	DispatchIntent struct {
		Text   string
		Attach bool
	}
	// ReplyIntent sends peek reply text: Mode is "steer" (running),
	// "queue" (busy, no steering) or "submit" (idle).
	ReplyIntent struct {
		SessionID, TurnID, Text, Mode string
	}
	// DecideIntent decides an approval from the peek (HUB-09).
	DecideIntent struct {
		SessionID, ApprovalID string
		Approve               bool
		Scope, Note           string
	}
	// StopIntent interrupts a session's active turn.
	StopIntent struct{ SessionID, TurnID string }
	// ArchiveIntent archives a session (reversible).
	ArchiveIntent struct{ SessionID string }
	// ForkIntent forks a session (HUB-20).
	ForkIntent struct{ SessionID string }
	// LeaveIntent closes the hub: back to the conversation, or quit when
	// the hub is the first screen.
	LeaveIntent struct{ Quit bool }
)

func emit(m tea.Msg) tea.Cmd { return func() tea.Msg { return m } }

// Options configure the hub.
type Options struct {
	Workspace     string // dispatch workspace (defaults line)
	Model         string // default model, when known
	Version       string
	DaemonVersion string
	CanSubmit     bool
	CanApprove    bool
	// CameFrom is the session the user left (selected and marked).
	CameFrom      string
	CameFromTitle string
	// Root is true when the hub is the first screen (sxh agents):
	// Esc quits instead of returning.
	Root bool
	// Live reports a global event feed; without it the hub polls and
	// says so (HUB-17).
	Live bool
	// Reduced motion: static glyphs (HUB-15).
	Motion anim.Motion
}

// PeekData is what the peek panel shows.
type PeekData struct {
	SessionID string
	Items     []state.Item     // last conversation items, oldest first
	Approvals []state.Approval // pending approvals, the session's own first
	Turn      *state.Turn      // latest turn
	Err       string
	// ChildTitles names the subagent sessions whose approvals are listed
	// (HUB-13: a child's request surfaces on its root row).
	ChildTitles map[string]string
}

// Hub is the agent hub screen.
type Hub struct {
	o       Options
	entries map[string]*Entry
	order   []string // visible row ids in display order (rebuilt per view)
	sel     string
	seen    map[string]bool
	// loading is true until the first overview arrives.
	loading bool
	err     string
	polled  time.Time
	fallbk  bool // overview built from session.list

	input []rune
	cur   int
	hint  string // one-line hint under the input (errors, results)

	peekOpen bool
	peekID   string
	peek     *PeekData
	reply    []rune
	result   string

	stopID string
	stopAt time.Time
	ctrlC  time.Time

	starting map[string]time.Time // dispatched sessions not yet in an overview
}

// New builds the hub.
func New(o Options) *Hub {
	h := &Hub{o: o, entries: map[string]*Entry{}, seen: map[string]bool{}, loading: true, starting: map[string]time.Time{}}
	h.sel = o.CameFrom
	return h
}

// SetCameFrom marks the session the user just left.
func (h *Hub) SetCameFrom(id, title string) {
	h.o.CameFrom, h.o.CameFromTitle = id, title
	if id != "" {
		h.sel = id
	}
}

// Options returns the hub options.
func (h *Hub) Options() Options { return h.o }

// Polled is the time of the last overview.
func (h *Hub) Polled() time.Time { return h.polled }

// SetOverview replaces the rows with a fresh overview (err != "" keeps the
// previous rows and shows the error). fallback marks session.list data.
func (h *Hub) SetOverview(entries []Entry, err string, at time.Time, fallback bool) {
	h.polled = at
	if err != "" {
		h.err = err
		h.loading = false
		return
	}
	h.err, h.loading, h.fallbk = "", false, fallback
	next := make(map[string]*Entry, len(entries))
	for i := range entries {
		e := entries[i]
		if e.Status == StatusArchived || strings.EqualFold(e.SessionStatus, "ARCHIVED") {
			continue
		}
		if e.Kind == "subagent" {
			continue // children show on their root row (HUB-13)
		}
		delete(h.starting, e.SessionID)
		next[e.SessionID] = &e
	}
	for id, t := range h.starting {
		if old := h.entries[id]; old != nil {
			next[id] = old
		} else {
			next[id] = &Entry{SessionID: id, Status: StatusStarting, Activity: "starting", CreatedAt: t}
		}
	}
	h.entries = next
}

// Dispatched records a session created from the dispatch input; it shows
// in Running as `starting` until the next overview has it (HUB-10).
func (h *Hub) Dispatched(id, title string, at time.Time) {
	h.starting[id] = at
	h.entries[id] = &Entry{SessionID: id, Name: title, Status: StatusStarting, Activity: "starting", CreatedAt: at, LastActivityAt: at}
	h.sel = id
	h.input, h.cur, h.hint = nil, 0, ""
}

// DispatchFailed puts the text back with the error (HUB-10).
func (h *Hub) DispatchFailed(text, err string) {
	if len(h.input) == 0 {
		h.input = []rune(text)
		h.cur = len(h.input)
	}
	h.hint = "not dispatched: " + err
}

// SetPeek shows peek data (ignored when the peek moved on).
func (h *Hub) SetPeek(d PeekData) {
	if !h.peekOpen || d.SessionID != h.peekID {
		return
	}
	h.peek = &d
}

// ReplyDone reports the result of a reply or a decision from the peek.
func (h *Hub) ReplyDone(text string, err error, sentText string) {
	if err != nil {
		if len(h.reply) == 0 && sentText != "" {
			h.reply = []rune(sentText)
		}
		h.result = "not sent: " + err.Error()
		return
	}
	h.result = text
}

// Toast sets the hint line under the input.
func (h *Hub) Toast(s string) { h.hint = s }

// Selected returns the selected session id.
func (h *Hub) Selected() string { return h.sel }

// PeekOpen reports the peeked session ("" when closed).
func (h *Hub) PeekOpen() string {
	if !h.peekOpen {
		return ""
	}
	return h.peekID
}

// Entry returns a row.
func (h *Hub) Entry(id string) *Entry { return h.entries[id] }

// MarkSeen records that the user looked at a session (failures move from
// Needs you to Failed).
func (h *Hub) MarkSeen(id string) { h.seen[id] = true }

// Counts returns the group sizes.
func (h *Hub) Counts() (needYou, running, failed, idle int) {
	for _, e := range h.entries {
		switch groupOf(e, h.seen[e.SessionID]) {
		case GroupNeedsYou:
			needYou++
		case GroupRunning:
			running++
		case GroupFailed:
			failed++
		default:
			idle++
		}
	}
	return
}

// Animating reports whether a visible row spins at now (HUB-15).
func (h *Hub) Animating(now time.Time) bool {
	if h.o.Motion != anim.MotionFull {
		return false
	}
	for _, e := range h.entries {
		if e.Status == StatusRunning && !e.LastActivityAt.IsZero() && now.Sub(e.LastActivityAt) < freshFor {
			return true
		}
	}
	return false
}

// NextFrame is the next spinner boundary (zero when nothing animates).
func (h *Hub) NextFrame(now time.Time) time.Time {
	if !h.Animating(now) {
		return time.Time{}
	}
	return anim.NextBoundary(time.Time{}, now, spinStep)
}

// ---- Dialog ----

func (h *Hub) ID() string                                    { return ID }
func (h *Hub) Placement() dialogs.Placement                  { return dialogs.Screen }
func (h *Hub) Modal() bool                                   { return true }
func (h *Hub) Contexts() []keymap.Context                    { return []keymap.Context{Context} }
func (h *Hub) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }
func (h *Hub) Height(env dialogs.Env, w int) int             { return 0 }

func printableKey(key string) string {
	switch key {
	case "space":
		return " "
	case "x":
		return "x"
	}
	return ""
}

// HandleAction implements dialogs.Dialog.
func (h *Hub) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	inputActive := len(h.input) > 0 || (h.peekOpen && len(h.reply) > 0)
	if inputActive {
		if t := printableKey(key); t != "" {
			h.typeText(t)
			return true, nil
		}
	}
	switch a {
	case keymap.AppShortcuts:
		h.typeText("?")
		return true, nil
	case ActUp, ActDown:
		h.move(env, map[keymap.Action]int{ActUp: -1, ActDown: 1}[a])
		return true, h.peekFollow()
	case ActTop, ActBottom:
		rows := h.rows(env.Now)
		if len(rows) > 0 {
			if a == ActTop {
				h.sel = rows[0].SessionID
			} else {
				h.sel = rows[len(rows)-1].SessionID
			}
		}
		return true, h.peekFollow()
	case ActGroupUp, ActGroupDn:
		h.jumpGroup(env, a == ActGroupDn)
		return true, h.peekFollow()
	case ActOpen, ActDispOpen:
		if len(h.input) > 0 {
			return true, h.dispatch(a == ActDispOpen)
		}
		if h.peekOpen && len(h.reply) > 0 {
			return true, h.sendReply()
		}
		if h.peekOpen && h.peek != nil && len(h.peek.Approvals) > 0 {
			return true, nil // decide with a/s/r, or → to attach
		}
		return true, h.attach()
	case ActAttach:
		if len(h.input) > 0 || (h.peekOpen && len(h.reply) > 0) {
			h.moveCursor(1)
			return true, nil
		}
		return true, h.attach()
	case ActPeek:
		return true, h.togglePeek()
	case ActStop:
		return true, h.stop(env.Now)
	case ActFork:
		if h.sel == "" || !env.HasGate("fork") {
			h.hint = "forking needs daemon fork support"
			return true, nil
		}
		return true, emit(ForkIntent{SessionID: h.sel})
	case ActRefresh:
		return true, emit(RefreshIntent{})
	case ActBack, keymap.AppEscape:
		switch {
		case h.peekOpen && len(h.reply) > 0:
			h.reply = nil
		case h.peekOpen:
			h.peekOpen, h.peek, h.result = false, nil, ""
		case len(h.input) > 0:
			h.input, h.cur, h.hint = nil, 0, ""
		default:
			return true, emit(LeaveIntent{Quit: h.o.Root})
		}
		return true, nil
	}
	return false, nil
}

// Interrupt handles Ctrl+C in the hub (HUB-11): clear the input, then a
// double press leaves sxh.
func (h *Hub) Interrupt(env dialogs.Env) (bool, tea.Cmd) {
	switch {
	case h.peekOpen && len(h.reply) > 0:
		h.reply = nil
		return true, nil
	case len(h.input) > 0:
		h.input, h.cur = nil, 0
		return true, nil
	}
	if !h.ctrlC.IsZero() && env.Now.Sub(h.ctrlC) < 800*time.Millisecond {
		return true, emit(LeaveIntent{Quit: true})
	}
	h.ctrlC = env.Now
	h.hint = "Press Ctrl-C again to exit · sessions keep running in sxh-daemon"
	return true, nil
}

// HandleKey handles text input and the peek decision keys.
func (h *Hub) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	k := msg.Keystroke()
	inPeek := h.peekOpen && h.peek != nil
	if inPeek && len(h.reply) == 0 && len(h.input) == 0 && len(h.peek.Approvals) > 0 {
		if cmd, ok := h.decideKey(env, k); ok {
			return true, cmd
		}
	}
	switch k {
	case "backspace", "ctrl+h":
		h.backspace()
		return true, nil
	case "left":
		if len(h.input) == 0 && !(h.peekOpen && len(h.reply) > 0) {
			return true, nil
		}
		h.moveCursor(-1)
		return true, nil
	case "ctrl+u":
		if h.peekOpen {
			h.reply = nil
		} else {
			h.input, h.cur = nil, 0
		}
		return true, nil
	}
	if msg.Text != "" && !msg.Mod.Contains(tea.ModCtrl) && !msg.Mod.Contains(tea.ModAlt) {
		h.typeText(msg.Text)
		return true, nil
	}
	return true, nil // modal: swallow everything else
}

// Paste adds pasted text to the active input.
func (h *Hub) Paste(text string) bool {
	h.typeText(strings.ReplaceAll(text, "\n", " "))
	return true
}

func (h *Hub) typeText(t string) {
	t = term.Sanitize(t, term.Inline)
	if h.peekOpen {
		h.reply = append(h.reply, []rune(t)...)
		return
	}
	rs := []rune(t)
	h.input = append(h.input[:h.cur], append(rs, h.input[h.cur:]...)...)
	h.cur += len(rs)
	h.hint = ""
}

func (h *Hub) backspace() {
	if h.peekOpen {
		if n := len(h.reply); n > 0 {
			h.reply = h.reply[:n-1]
		}
		return
	}
	if h.cur > 0 {
		h.input = append(h.input[:h.cur-1], h.input[h.cur:]...)
		h.cur--
	}
}

func (h *Hub) moveCursor(d int) {
	if h.peekOpen {
		return
	}
	h.cur = min(max(h.cur+d, 0), len(h.input))
}

func (h *Hub) dispatch(attach bool) tea.Cmd {
	text := strings.TrimSpace(string(h.input))
	if len([]rune(text)) < 3 {
		h.hint = "a task needs at least 3 characters"
		return nil
	}
	if !h.o.CanSubmit {
		h.hint = "dispatching needs a controller role"
		return nil
	}
	h.hint = "dispatching…"
	return emit(DispatchIntent{Text: text, Attach: attach})
}

func (h *Hub) attach() tea.Cmd {
	if h.sel == "" || h.entries[h.sel] == nil {
		return nil
	}
	h.seen[h.sel] = true
	return emit(AttachIntent{SessionID: h.sel})
}

func (h *Hub) togglePeek() tea.Cmd {
	if h.peekOpen {
		h.peekOpen, h.peek, h.result, h.reply = false, nil, "", nil
		return nil
	}
	if h.sel == "" || h.entries[h.sel] == nil {
		return nil
	}
	h.peekOpen, h.peekID, h.peek, h.result = true, h.sel, nil, ""
	h.seen[h.sel] = true
	return emit(PeekIntent{SessionID: h.sel})
}

// peekFollow moves the peek with the selection (↑/↓ peek adjacent rows).
func (h *Hub) peekFollow() tea.Cmd {
	if !h.peekOpen || h.sel == h.peekID || h.sel == "" {
		return nil
	}
	h.peekID, h.peek, h.result, h.reply = h.sel, nil, "", nil
	h.seen[h.sel] = true
	return emit(PeekIntent{SessionID: h.sel})
}

func (h *Hub) sendReply() tea.Cmd {
	e := h.entries[h.peekID]
	text := strings.TrimSpace(string(h.reply))
	if e == nil || text == "" {
		return nil
	}
	if strings.HasPrefix(text, "/") {
		return h.replyCommand(e, text)
	}
	if !h.o.CanSubmit {
		h.result = "replying needs a controller role"
		return nil
	}
	mode := "submit"
	switch groupOf(e, true) {
	case GroupRunning:
		mode = "steer"
	case GroupNeedsYou:
		if e.PendingInteractions > 0 {
			h.result = "answer the question in the session: → to attach"
			return nil
		}
		if e.PendingApprovals > 0 || e.ChildrenNeedingInput > 0 {
			h.result = "a reply never decides an approval: use a, s or r"
			return nil
		}
	}
	h.reply = nil
	h.result = "sending…"
	return emit(ReplyIntent{SessionID: e.SessionID, TurnID: e.TurnID, Text: text, Mode: mode})
}

// replyCommand runs a hub command typed in the peek reply (HUB-08).
func (h *Hub) replyCommand(e *Entry, text string) tea.Cmd {
	name, _, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
	h.reply = nil
	switch strings.ToLower(name) {
	case "interrupt", "stop":
		if e.TurnID == "" {
			h.result = "no turn is running"
			return nil
		}
		return emit(StopIntent{SessionID: e.SessionID, TurnID: e.TurnID})
	case "archive":
		return emit(ArchiveIntent{SessionID: e.SessionID})
	case "fork":
		return emit(ForkIntent{SessionID: e.SessionID})
	}
	h.result = "unknown hub command /" + name + " (use /interrupt, /archive or /fork)"
	return nil
}

// decideKey maps a/s/r/digits to a decision on the first pending
// approval. Decisions need the whole subject visible (HUB-09).
func (h *Hub) decideKey(env dialogs.Env, k string) (tea.Cmd, bool) {
	ap := h.peek.Approvals[0]
	scopeOffered := func(sc string) bool {
		for _, s := range ap.Scopes {
			if s == sc {
				return true
			}
		}
		return false
	}
	switch k {
	case "a", "1", "s", "2", "r", "3":
	default:
		return nil, false
	}
	if !h.o.CanApprove {
		h.result = "deciding needs the approver role"
		return nil, true
	}
	if !subjectFits(ap) {
		h.result = "the request is too long to decide here: → to attach and inspect"
		return nil, true
	}
	d := DecideIntent{SessionID: ap.SessionID, ApprovalID: ap.ID}
	switch k {
	case "a", "1":
		d.Approve = true
	case "s", "2":
		if !scopeOffered("session") || !env.HasGate("permission_grants") {
			h.result = "approve for the session is not offered for this request"
			return nil, true
		}
		d.Approve, d.Scope = true, "session"
	default:
		d.Note = "rejected from the agent hub"
	}
	h.result = "sending decision…"
	return emit(d), true
}

// subjectFits reports whether the peek shows the whole request subject.
func subjectFits(a state.Approval) bool {
	subj := approvalSubject(a)
	return strings.Count(subj, "\n") < 8 && len(subj) < 600
}

func (h *Hub) stop(now time.Time) tea.Cmd {
	e := h.entries[h.sel]
	if e == nil {
		return nil
	}
	if h.stopID == e.SessionID && now.Sub(h.stopAt) < 2*time.Second {
		h.stopID = ""
		h.hint = ""
		return emit(ArchiveIntent{SessionID: e.SessionID})
	}
	running := e.TurnID != "" && (e.Status == StatusRunning || e.Status == StatusNeedsInput || e.Status == StatusQueued)
	if e.SessionID == h.o.CameFrom {
		// The session the user left stays attached, so it cannot be
		// archived from here: never promise a second x that is refused.
		h.stopID = ""
		if running {
			h.hint = ""
			return emit(StopIntent{SessionID: e.SessionID, TurnID: e.TurnID})
		}
		h.hint = "cannot archive the session you are attached to"
		return nil
	}
	h.stopID, h.stopAt = e.SessionID, now
	if running {
		h.hint = "x again to archive"
		return emit(StopIntent{SessionID: e.SessionID, TurnID: e.TurnID})
	}
	h.hint = "x again to archive " + term.Sanitize(e.Title(), term.Inline)
	return nil
}

func (h *Hub) move(env dialogs.Env, d int) {
	rows := h.rows(env.Now)
	if len(rows) == 0 {
		return
	}
	i := h.indexOf(rows)
	if i < 0 {
		h.sel = rows[0].SessionID
		return
	}
	i = min(max(i+d, 0), len(rows)-1)
	h.sel = rows[i].SessionID
}

func (h *Hub) jumpGroup(env dialogs.Env, next bool) {
	rows := h.rows(env.Now)
	i := h.indexOf(rows)
	if i < 0 {
		if len(rows) > 0 {
			h.sel = rows[0].SessionID
		}
		return
	}
	g := groupOf(rows[i], h.seen[rows[i].SessionID])
	if next {
		for j := i + 1; j < len(rows); j++ {
			if groupOf(rows[j], h.seen[rows[j].SessionID]) != g {
				h.sel = rows[j].SessionID
				return
			}
		}
		return
	}
	// Previous group: the first row of the group before the current one.
	j := i
	for j > 0 && groupOf(rows[j-1], h.seen[rows[j-1].SessionID]) == g {
		j--
	}
	if j == 0 {
		h.sel = rows[0].SessionID
		return
	}
	pg := groupOf(rows[j-1], h.seen[rows[j-1].SessionID])
	for j > 0 && groupOf(rows[j-1], h.seen[rows[j-1].SessionID]) == pg {
		j--
	}
	h.sel = rows[j].SessionID
}

func (h *Hub) indexOf(rows []*Entry) int {
	for i, r := range rows {
		if r.SessionID == h.sel {
			return i
		}
	}
	return -1
}

// rows returns every row in display order: groups in HUB-03 order.
func (h *Hub) rows(now time.Time) []*Entry {
	var out []*Entry
	for _, g := range []Group{GroupNeedsYou, GroupRunning, GroupFailed, GroupIdle} {
		out = append(out, h.group(g)...)
	}
	return out
}

func (h *Hub) group(g Group) []*Entry {
	var rows []*Entry
	for _, e := range h.entries {
		if groupOf(e, h.seen[e.SessionID]) == g {
			rows = append(rows, e)
		}
	}
	sortGroup(g, rows)
	return rows
}

// ---- view ----

// Cursor places the terminal cursor in the active input.
func (h *Hub) Cursor(env dialogs.Env, w, hgt int) (int, int, bool) {
	if h.peekOpen {
		return 0, 0, false
	}
	x := 2 + term.Width(string(h.input[:h.cur]))
	if x >= w {
		x = w - 1
	}
	return x, max(min(h.inputRow(hgt), hgt-1), 0), true
}

// inputRow is the screen row of the input line: View ends with a rule,
// the input, a rule, an optional hint row and the footer.
func (h *Hub) inputRow(hgt int) int {
	below := 3 // rule, footer, and the input's own row counted from 1
	if h.hint != "" {
		below++
	}
	return hgt - below
}

// View implements dialogs.Dialog.
func (h *Hub) View(env dialogs.Env, w, hgt int) []string {
	th, g := env.Theme, env.Glyphs
	now := env.Now
	// Bottom: rule, input, rule, footer (+ hint row when set).
	bottom := []string{
		th.Render(theme.Rule, layout.Rule(w, g.Rule)),
		h.inputLine(env, w),
		th.Render(theme.Rule, layout.Rule(w, g.Rule)),
		h.footer(env, w),
	}
	if h.hint != "" {
		bottom = append(bottom[:3], "  "+th.Render(theme.Subtle, term.Truncate(arrows(g, term.Sanitize(h.hint, term.Inline)), w-2)), bottom[3])
	}
	head := h.header(env, w, hgt)
	var peek []string
	if h.peekOpen {
		maxPeek := hgt * 2 / 5
		if hgt < 24 {
			maxPeek = hgt - len(bottom) - len(head)
		}
		peek = h.peekView(env, w, max(maxPeek, 5))
	}
	room := hgt - len(head) - len(bottom) - len(peek)
	var list []string
	if !(h.peekOpen && hgt < 24) {
		list = h.listView(env, w, room, now)
	}
	out := append([]string{}, head...)
	out = append(out, list...)
	for len(out) < hgt-len(bottom)-len(peek) {
		out = append(out, "")
	}
	out = append(out, peek...)
	out = append(out, bottom...)
	return layout.Fit(out, w, hgt)
}

// header renders the product, defaults and counts lines by size (HUB-16).
func (h *Hub) header(env dialogs.Env, w, hgt int) []string {
	th, g := env.Theme, env.Glyphs
	sep := " " + g.Sep + " "
	counts := h.countsLine()
	if h.err != "" {
		counts += sep + "sxh-daemon unreachable: " + h.err
	} else if !h.o.Live && !h.loading {
		counts += sep + "refreshing every 2s"
	}
	defaults := "new: " + nonEmpty(h.o.Model, "default model") + sep + term.ElidePath(nonEmpty(h.o.Workspace, "."), max(w/2, 10))
	product := "sxh agents"
	if h.o.Version != "" {
		product += sep + "sxh v" + strings.TrimPrefix(h.o.Version, "v")
	}
	if h.o.DaemonVersion != "" {
		product += sep + "sxh-daemon v" + strings.TrimPrefix(h.o.DaemonVersion, "v")
	}
	var lines []string
	switch {
	case hgt >= 30 && w >= 100:
		lines = []string{th.Render(theme.TextStrong, product), th.Render(theme.Subtle, defaults), th.Render(theme.Subtle, counts)}
	case hgt >= 22:
		lines = []string{th.Render(theme.Subtle, counts), th.Render(theme.Subtle, defaults)}
	default:
		lines = []string{th.Render(theme.Subtle, counts)}
	}
	for i, l := range lines {
		lines[i] = term.Truncate(l, w)
	}
	if h.o.CameFrom != "" && hgt >= 16 {
		title := term.Sanitize(nonEmpty(h.o.CameFromTitle, h.o.CameFrom), term.Inline)
		b := "left " + title
		if e := h.entries[h.o.CameFrom]; e != nil && groupOf(e, true) == GroupRunning {
			b += " — still running"
		}
		b += sep + "enter returns"
		if !h.o.Root {
			b += sep + "esc returns"
		}
		lines = append(lines, th.Render(theme.Subtle, term.Truncate(b, w)))
	}
	return append(lines, "")
}

// countsLine is `2 need you · 3 running · 1 failed · 12 idle` (HUB-04).
func (h *Hub) countsLine() string {
	if h.loading {
		return "refreshing…"
	}
	n, r, f, i := h.Counts()
	var parts []string
	if n > 0 {
		parts = append(parts, itoa(n)+" need you")
	}
	if r > 0 {
		parts = append(parts, itoa(r)+" running")
	}
	if f > 0 {
		parts = append(parts, itoa(f)+" failed")
	}
	if i > 0 {
		parts = append(parts, itoa(i)+" idle")
	}
	if n == 0 && r == 0 {
		parts = append([]string{"nothing running"}, parts...)
	}
	return strings.Join(parts, " · ")
}

// Title is the terminal title (HUB-04).
func (h *Hub) Title() string {
	n, _, _, _ := h.Counts()
	if n > 0 {
		return itoa(n) + " need you · sxh agents"
	}
	return "sxh agents"
}

var groupHelp = map[Group]string{
	GroupNeedsYou: "Sessions waiting for an approval, an answer, or a look at a failure",
	GroupRunning:  "Sessions at work; they keep running in sxh-daemon after you leave",
	GroupIdle:     "Finished sessions, ready for the next prompt",
}

// listView renders the groups into room rows, keeping Needs you and
// Running before Failed and folding Idle into `… N more` (HUB-16).
func (h *Hub) listView(env dialogs.Env, w, room int, now time.Time) []string {
	th := env.Theme
	if room <= 0 {
		return nil
	}
	if len(h.entries) == 0 {
		return h.emptyView(env, w, room)
	}
	type section struct {
		g    Group
		rows []*Entry
	}
	var secs []section
	for _, g := range []Group{GroupNeedsYou, GroupRunning, GroupFailed, GroupIdle} {
		if rows := h.group(g); len(rows) > 0 {
			secs = append(secs, section{g, rows})
		}
	}
	if h.sel == "" || h.entries[h.sel] == nil {
		h.sel = secs[0].rows[0].SessionID
	}
	// Budget: each section needs header + rows + blank; Idle folds.
	need := 0
	for _, s := range secs {
		need += 2 + len(s.rows)
	}
	animated := 0
	var out []string
	for si, s := range secs {
		rows := s.rows
		left := room - len(out)
		if left < 2 {
			break
		}
		// Rows still needed by later, higher-priority sections.
		reserve := 0
		for _, t := range secs[si+1:] {
			if t.g <= GroupFailed {
				reserve += 2 + min(len(t.rows), 2)
			}
		}
		maxRows := left - 1 - reserve
		if s.g <= GroupRunning {
			maxRows = max(maxRows, min(len(rows), left-1))
		}
		maxRows = max(maxRows, 1)
		out = append(out, "  "+th.Render(theme.TextStrong, s.g.String()))
		shown := rows
		more := 0
		if len(rows) > maxRows {
			// Keep the selected row visible.
			start := 0
			if idx := indexIn(rows, h.sel); idx >= maxRows-1 {
				start = idx - (maxRows - 2)
			}
			shown = rows[start : start+maxRows-1]
			more = len(rows) - len(shown)
		}
		for _, e := range shown {
			anim := false
			if e.Status == StatusRunning && !e.LastActivityAt.IsZero() && now.Sub(e.LastActivityAt) < freshFor && animated < maxAnimating {
				anim = true
				animated++
			}
			out = append(out, h.rowView(env, e, w, now, anim))
		}
		if more > 0 {
			out = append(out, "    "+th.Render(theme.Subtle, env.Glyphs.Ellipsis+" "+itoa(more)+" more"))
		}
		if len(out) < room {
			out = append(out, "")
		}
	}
	_ = need
	if len(out) > room {
		out = out[:room]
	}
	return out
}

func indexIn(rows []*Entry, id string) int {
	for i, r := range rows {
		if r.SessionID == id {
			return i
		}
	}
	return -1
}

// emptyView explains the hub (HUB-16 empty state), dropping lines from
// the bottom as the height shrinks.
func (h *Hub) emptyView(env dialogs.Env, w, room int) []string {
	th := env.Theme
	var out []string
	for _, g := range []Group{GroupNeedsYou, GroupRunning, GroupIdle} {
		out = append(out, "  "+th.Render(theme.TextStrong, g.String()))
		for _, l := range term.Wrap(groupHelp[g], max(w-4, 10)) {
			out = append(out, "  "+th.Render(theme.Subtle, l))
		}
		out = append(out, "")
	}
	expl := "Start a task below and it runs in its own session in sxh-daemon. Sessions keep working after you leave; the ones that need you are listed first."
	if h.loading {
		expl = "Loading sessions from sxh-daemon…"
	}
	for _, l := range term.Wrap(expl, max(w-4, 10)) {
		out = append(out, "  "+th.Render(theme.Subtle, l))
	}
	if len(out) > room {
		// Drop the explanation first, then the group descriptions.
		out = out[:room]
	}
	return out
}

// rowView renders one row (HUB-05).
func (h *Hub) rowView(env dialogs.Env, e *Entry, w int, now time.Time, animate bool) string {
	th, g := env.Theme, env.Glyphs
	grp := groupOf(e, h.seen[e.SessionID])
	marker := "  "
	if e.SessionID == h.sel {
		marker = th.Render(theme.Suggestion, g.Prompt) + " "
	}
	glyph, tok := rowGlyph(e, grp, g, h.o.Motion, now, animate)
	titleW := min(28, w*2/5)
	title := term.Sanitize(e.Title(), term.Inline)
	if e.ForkedFrom != "" || e.Kind == "fork" {
		title += " " + g.Fork
	}
	title = term.PadRight(term.TruncateWith(title, titleW, g.Ellipsis), titleW)
	if e.SessionID == h.o.CameFrom {
		title = th.RenderMerged(title, theme.TextStrong)
	}
	age := rowAge(e, grp, now)
	// Right part: chip, children, age.
	var right []string
	if grp == GroupNeedsYou {
		if c := reasonChip(e); c != "" {
			right = append(right, th.Render(theme.Warning, c))
		}
	}
	if e.Children > 0 {
		kids := "↳" + itoa(e.Children)
		if e.ChildrenRunning > 0 {
			kids += " (" + itoa(e.ChildrenRunning) + " running)"
		}
		right = append(right, th.Render(theme.Subtle, kids))
	}
	if w > 100 && e.SubtreeUsage != nil && e.SubtreeUsage.Total() > 0 {
		right = append(right, th.Render(theme.Subtle, anim.FormatTokens(e.SubtreeUsage.Total())+" tok"))
	}
	right = append(right, th.Render(theme.Subtle, term.PadLeft(age, 4)))
	rightS := strings.Join(right, "  ")
	left := marker + th.Render(tok, glyph) + " " + title + "  "
	avail := w - term.Width(left) - term.Width(rightS) - 2
	act := activityText(e, grp)
	activity := ""
	if avail >= 12 || (avail > 0 && w >= 80) {
		activity = th.Render(theme.Subtle, term.TruncateWith(term.Sanitize(act, term.Inline), avail, g.Ellipsis))
	}
	pad := w - term.Width(left) - term.Width(activity) - term.Width(rightS)
	if pad < 1 {
		return term.Truncate(left+activity, w-term.Width(rightS)-1) + " " + rightS
	}
	return left + activity + strings.Repeat(" ", pad) + rightS
}

// rowGlyph is the state glyph (HUB-05, HUB-15).
func rowGlyph(e *Entry, grp Group, g *term.GlyphSet, motion anim.Motion, now time.Time, animate bool) (string, theme.Token) {
	switch grp {
	case GroupNeedsYou:
		if g.ASCII {
			return "!", theme.Warning
		}
		return "▲", theme.Warning
	case GroupFailed:
		return g.Cross, theme.Error
	case GroupRunning:
		if e.Status == StatusQueued || e.Status == StatusStarting {
			if g.ASCII {
				return "-", theme.Subtle
			}
			return "◇", theme.Subtle
		}
		if motion != anim.MotionFull {
			if g.ASCII {
				return "*", theme.Accent
			}
			return "•", theme.Accent
		}
		if !animate {
			if g.ASCII {
				return "~", theme.Subtle
			}
			return "◐", theme.Subtle
		}
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		if g.ASCII {
			frames = []string{"-", "\\", "|", "/"}
		}
		i := int(now.UnixNano()/int64(spinStep)) % len(frames)
		return frames[i], theme.Accent
	}
	if g.ASCII {
		return "o", theme.Subtle
	}
	return "○", theme.Subtle
}

// activityText is the literal activity of a row (HUB-05).
func activityText(e *Entry, grp Group) string {
	if e.WaitDetail != "" && grp == GroupNeedsYou {
		return e.WaitDetail
	}
	if e.Activity != "" {
		return e.Activity
	}
	switch {
	case e.Status == StatusFailed:
		return "failed"
	case e.Status == StatusInterrupted:
		return "interrupted"
	case e.ForkedFrom != "" || e.Kind == "fork":
		return "send a prompt to start"
	case grp == GroupIdle:
		return "idle"
	}
	return e.Status
}

// rowAge is the right-aligned age (server timestamps; HUB-05).
func rowAge(e *Entry, grp Group, now time.Time) string {
	var since time.Time
	switch grp {
	case GroupNeedsYou:
		since = waitStart(e)
	case GroupRunning:
		since = e.CreatedAt
	default:
		since = lastActive(e)
	}
	if since.IsZero() {
		return ""
	}
	return FormatAge(now.Sub(since))
}

// FormatAge is the compact age: 41s, 5m, 2h, 3d.
func FormatAge(d time.Duration) string {
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return itoa(int(d/time.Hour)) + "h"
	}
	return itoa(int(d/(24*time.Hour))) + "d"
}

func (h *Hub) inputLine(env dialogs.Env, w int) string {
	th, g := env.Theme, env.Glyphs
	if len(h.input) == 0 {
		ph := "start a task in a new session " + g.Sep + " @ and ! are not available yet"
		return th.Render(theme.Suggestion, g.Prompt) + " " + th.Render(theme.Subtle, term.Truncate(ph, w-2))
	}
	txt := string(h.input)
	if term.Width(txt) > w-3 {
		txt = term.Truncate(txt, w-3)
	}
	return th.Render(theme.Suggestion, g.Prompt) + " " + txt
}

// footer is the key hint row for the current selection (HUB-11).
func (h *Hub) footer(env dialogs.Env, w int) string {
	th := env.Theme
	var parts []string
	switch {
	case len(h.input) > 0:
		parts = []string{"enter to dispatch", "alt+enter to dispatch and open", "esc to clear"}
	case h.peekOpen:
		parts = []string{"enter to open", "space to close", "x to stop"}
		if h.peek != nil && len(h.peek.Approvals) > 0 {
			parts = []string{"a to approve", "r to reject", "→ to attach", "space to close"}
		}
	case h.sel != "" && h.entries[h.sel] != nil:
		parts = []string{"enter to open", "space to peek", "x to stop", "alt+↑/↓ for groups"}
		if h.o.Root {
			parts = append(parts, "esc to quit")
		} else {
			parts = append(parts, "esc to return")
		}
	default:
		parts = []string{"type a task and press enter"}
		if h.o.Root {
			parts = append(parts, "esc to quit")
		} else {
			parts = append(parts, "esc to return")
		}
	}
	return "  " + th.Render(theme.Subtle, term.TruncateWith(arrows(env.Glyphs, strings.Join(parts, " "+env.Glyphs.Sep+" ")), w-2, env.Glyphs.Ellipsis))
}

// arrows spells the arrow keys out for ASCII terminals.
func arrows(g *term.GlyphSet, s string) string {
	if !g.ASCII {
		return s
	}
	return strings.NewReplacer("↑/↓", "up/down", "↑", "up", "↓", "down", "→", "right", "←", "left").Replace(s)
}

// peekView is the bordered peek panel (HUB-07).
func (h *Hub) peekView(env dialogs.Env, w, maxH int) []string {
	th, g := env.Theme, env.Glyphs
	e := h.entries[h.peekID]
	inner := max(w-4, 10)
	var body []string
	add := func(tok theme.Token, s string) {
		for _, l := range term.Wrap(term.Sanitize(s, term.Prose), inner) {
			body = append(body, th.Render(tok, l))
		}
	}
	if e == nil {
		add(theme.Subtle, "This session is no longer listed.")
	} else {
		grp := groupOf(e, true)
		add(theme.TextStrong, e.Title()+" · "+activityText(e, grp))
		switch {
		case h.peek == nil:
			add(theme.Subtle, "loading…")
		case h.peek.Err != "":
			add(theme.Error, h.peek.Err)
		default:
			body = append(body, h.peekBody(env, e, inner)...)
		}
		if e.Children > 0 {
			kids := itoa(e.ChildrenRunning) + " running"
			if e.ChildrenNeedingInput > 0 {
				kids += " · " + itoa(e.ChildrenNeedingInput) + " need input"
			}
			kids += " · " + itoa(e.Children) + " subagents"
			add(theme.Subtle, kids)
		}
		if e.QueuedMessages > 0 {
			add(theme.Subtle, "queued "+itoa(e.QueuedMessages)+" message(s)")
		}
	}
	if h.result != "" {
		add(theme.Subtle, arrows(env.Glyphs, h.result))
	}
	reply := th.Render(theme.Subtle, "reply")
	if len(h.reply) > 0 {
		reply = term.Truncate(string(h.reply), inner-2) + "▏"
	}
	if e != nil && groupOf(e, true) == GroupRunning {
		if len(h.reply) == 0 {
			reply = th.Render(theme.Subtle, "steer — the agent reads it at its next step")
		}
	}
	body = append(body, "", th.Render(theme.Suggestion, g.Prompt)+" "+reply)
	room := maxH - 2
	if len(body) > room {
		body = append(body[:1], body[len(body)-(room-1):]...)
	}
	out := []string{g.RoundTL + strings.Repeat(g.BoxH, w-2) + g.RoundTR}
	for _, l := range body {
		out = append(out, g.BoxV+" "+term.PadRight(term.Truncate(l, w-4), w-4)+" "+g.BoxV)
	}
	out = append(out, g.RoundBL+strings.Repeat(g.BoxH, w-2)+g.RoundBR)
	return out
}

func (h *Hub) peekBody(env dialogs.Env, e *Entry, inner int) []string {
	th := env.Theme
	var out []string
	add := func(tok theme.Token, s string) {
		for _, l := range term.Wrap(term.Sanitize(s, term.Prose), inner) {
			out = append(out, th.Render(tok, l))
		}
	}
	d := h.peek
	if len(d.Approvals) > 0 {
		a := d.Approvals[0]
		add(theme.Warning, "approve "+a.Tool+":")
		subj := approvalSubject(a)
		lines := strings.Split(term.Sanitize(subj, term.Subject), "\n")
		for i, l := range lines {
			if i == 8 {
				add(theme.Subtle, "… (attach to see the whole request)")
				break
			}
			out = append(out, "  "+term.Truncate(l, inner-2))
		}
		wait := ""
		if !a.CreatedAt.IsZero() {
			wait = "waiting " + FormatAge(env.Now.Sub(a.CreatedAt))
		}
		if !a.ExpiresAt.IsZero() && a.ExpiresAt.After(env.Now) {
			wait += " · expires in " + anim.FormatElapsed(a.ExpiresAt.Sub(env.Now).Truncate(time.Second))
		}
		if a.SessionID != "" && a.SessionID != e.SessionID {
			if t := d.ChildTitles[a.SessionID]; t != "" {
				wait += " · from " + t
			} else {
				wait += " · from a subagent"
			}
		}
		if wait != "" {
			add(theme.Subtle, strings.TrimPrefix(wait, " · "))
		}
		opts := "a approve · r reject"
		for _, sc := range a.Scopes {
			if sc == "session" && env.HasGate("permission_grants") {
				opts = "a approve · s approve for this session · r reject"
			}
		}
		if len(d.Approvals) > 1 {
			opts += " · " + itoa(len(d.Approvals)-1) + " more after this"
		}
		add(theme.Subtle, opts)
		return out
	}
	if d.Turn != nil && d.Turn.Status == state.TurnFailed && d.Turn.Error != "" {
		add(theme.Error, "failed: "+d.Turn.Error)
	}
	// Last messages, newest last: up to three items.
	var shown []string
	for i := len(d.Items) - 1; i >= 0 && len(shown) < 3; i-- {
		it := d.Items[i]
		switch it.Type {
		case state.ItemAssistant:
			if t := strings.TrimSpace(it.Text()); t != "" {
				shown = append(shown, "● "+firstLines(t, 3))
			}
		case state.ItemUser:
			if t := strings.TrimSpace(it.Text()); t != "" {
				shown = append(shown, "❯ "+firstLines(t, 2))
			}
		case state.ItemToolCall:
			_, name, _ := it.ToolCall()
			shown = append(shown, "● "+name)
		}
	}
	for i := len(shown) - 1; i >= 0; i-- {
		add(theme.Text, shown[i])
	}
	if len(shown) == 0 && (d.Turn == nil || d.Turn.Error == "") {
		add(theme.Subtle, "no messages yet")
	}
	return out
}

// approvalSubject is the text a human approves.
func approvalSubject(a state.Approval) string {
	var in struct {
		Command string `json:"command"`
		Path    string `json:"path"`
	}
	_ = json.Unmarshal(a.Input, &in)
	switch {
	case in.Command != "":
		return in.Command
	case in.Path != "":
		return in.Path
	case a.Summary != "":
		return a.Summary
	case a.Resource != "":
		return a.Resource
	}
	return a.Tool
}

func firstLines(s string, n int) string {
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = append(ls[:n], "…")
	}
	return strings.Join(ls, " ")
}

func nonEmpty(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}
