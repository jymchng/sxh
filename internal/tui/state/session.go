package state

import (
	"github.com/sxh-io/sxh/internal/ccprompt"
	"sort"
	"time"
)

// Session mirrors one daemon session. All mutation goes through Load,
// Apply, ApplyEphemeral and the connection setters; views read through
// the accessors. It is not safe for concurrent use: the bubbletea Update
// loop owns it.
type Session struct {
	info SessionInfo
	// beforePlan: see ModeBeforePlan.
	beforePlan string
	items      []*Item // ordered by Seq; stubs without Seq at the end
	itemIndex  map[string]*Item
	turns      map[string]*Turn
	turnOrder  []*Turn // creation order; the pointers are the map values
	approvals  map[string]*Approval
	apprOrder  []string
	workers    map[string]*Worker
	tools      map[string]*ToolState // by call id
	results    map[string]*Item      // tool_result items by call id
	calls      map[string]*Item      // tool_call items by call id
	streams    map[string]*Stream    // by turn id
	// callStart is when the model call of a turn that has sent nothing
	// yet began, by turn id: the turn's start or its last tool result
	// (see noteCallStart).
	callStart map[string]time.Time
	usage     Usage
	provider  string
	model     string
	cursor    int64
	pending   map[int64]Event // out-of-order durable events awaiting a gap fill
	conn      Conn
	rev       int64
	ext       map[string]any
	loaded    bool

	// Older history (older.go, PERF-HIST-05): olderFrom is the sequence
	// before which items are not loaded (0: everything is), older the
	// unloaded items events brought, histGen the history generation.
	olderFrom int64
	older     map[string]*Item
	histGen   int64
	// live counts the events that change an area a list request also
	// reads (live.go).
	live map[string]int64

	// journal records every change to items and turns (journal.go,
	// PERF-TUI-11): readers such as the transcript update what they
	// derive from the entries since their last read.
	journal []JournalEntry
	jbase   int64 // journal position of journal[0]
	// turnGen moves whenever a turn is added, touched or replaced (its
	// status may have changed): ActiveTurn's scan is cached per gen.
	turnGen     int64
	activeGen   int64
	activeCache *Turn
	queuedGen   int64
	queued      []*Turn
}

// New returns an empty session mirror.
func New() *Session {
	s := &Session{}
	s.reset()
	return s
}

func (s *Session) reset() {
	s.resetJournal()
	s.items = nil
	s.itemIndex = map[string]*Item{}
	s.turns = map[string]*Turn{}
	s.turnOrder = nil
	s.approvals = map[string]*Approval{}
	s.apprOrder = nil
	s.workers = map[string]*Worker{}
	s.tools = map[string]*ToolState{}
	s.results = map[string]*Item{}
	s.calls = map[string]*Item{}
	s.streams = map[string]*Stream{}
	s.pending = map[int64]Event{}
	s.usage = Usage{}
	s.olderFrom, s.older = 0, nil
	s.histGen++
	if s.ext == nil {
		s.ext = map[string]any{}
	}
}

// Snapshot is the initial state loaded on attach (and after a reconnect
// that could not be backfilled): the RPC results plus the event cursor
// captured before they were read.
type Snapshot struct {
	Session   SessionInfo
	Items     []Item
	Turns     []Turn
	Approvals []Approval
	Workers   []Worker
	Cursor    int64
	// HasMore: the items are a tail (session.snapshot {tail_items}) and
	// older items exist before FirstSeq, not loaded (older.go).
	HasMore  bool
	FirstSeq int64
}

// Load replaces the mirror with a snapshot. Extension data survives.
func (s *Session) Load(snap Snapshot) Change {
	s.reset()
	s.info = snap.Session
	if s.info.Config == nil {
		s.info.Config = map[string]string{}
	}
	s.cursor = snap.Cursor
	s.setOlder(snap.HasMore, snap.FirstSeq)
	for i := range snap.Turns {
		t := snap.Turns[i]
		s.putTurn(&t)
	}
	for i := range snap.Items {
		it := snap.Items[i]
		s.upsertItem(&it)
	}
	for i := range snap.Approvals {
		a := snap.Approvals[i]
		s.putApproval(&a)
	}
	for i := range snap.Workers {
		w := snap.Workers[i]
		s.workers[w.ID] = &w
	}
	if p := s.info.Config["provider"]; p != "" {
		s.provider = p
	}
	if m := s.info.Config["model"]; m != "" {
		s.model = m
	}
	s.loaded = true
	for _, fn := range loadHooks {
		fn(s, snap)
	}
	return Change{Session: true, Turns: true, Approvals: true, Workers: true, Reset: true}
}

// ---- read accessors ----

// Loaded reports whether a snapshot was loaded.
func (s *Session) Loaded() bool { return s.loaded }

// Info returns the session record.
func (s *Session) Info() SessionInfo { return s.info }

// ID returns the session id.
func (s *Session) ID() string { return s.info.ID }

// Cursor is the highest durable sequence applied.
func (s *Session) Cursor() int64 { return s.cursor }

// Items returns the conversation items in order. Callers must not mutate.
func (s *Session) Items() []*Item { return s.items }

// Item returns one item by id.
func (s *Session) Item(id string) *Item { return s.itemIndex[id] }

// ToolCallItem returns the tool_call item for a call id.
func (s *Session) ToolCallItem(callID string) *Item { return s.calls[callID] }

// ToolResult returns the tool_result item for a call id, if any.
func (s *Session) ToolResult(callID string) *Item { return s.results[callID] }

// Tool returns live state for a call id (nil when none was observed).
func (s *Session) Tool(callID string) *ToolState { return s.tools[callID] }

// Turn returns one turn.
func (s *Session) Turn(id string) *Turn { return s.turns[id] }

// Turns returns turns in creation order.
func (s *Session) Turns() []*Turn {
	return append([]*Turn(nil), s.turnOrder...)
}

// TurnAfter returns the turn that follows turn id in the order (nil for
// the newest), and whether id is known. It searches from the newest turn
// without copying the order, so asking about a recent turn is O(1)
// (cache keys ask it for the last turn on every frame, PERF-TUI-13).
func (s *Session) TurnAfter(id string) (next *Turn, ok bool) {
	for i := len(s.turnOrder) - 1; i >= 0; i-- {
		if s.turnOrder[i].ID == id {
			if i+1 < len(s.turnOrder) {
				return s.turnOrder[i+1], true
			}
			return nil, true
		}
	}
	return nil, false
}

// LastTurn returns the newest turn that ran or may still run: a queued
// turn that ended without running (taken into the running turn as a
// prompt or a command sent now, or removed from the queue) is skipped,
// its input belongs to the turn before it.
func (s *Session) LastTurn() *Turn {
	for i := len(s.turnOrder) - 1; i >= 0; i-- {
		if t := s.turnOrder[i]; t.StartedAt != nil || t.Status != TurnCancelled {
			return t
		}
	}
	return nil
}

// ActiveTurn returns the running (or approval-blocked) turn, if any. The
// app asks on every message: without a current turn the newest active
// turn is searched once per change of the turns (turnGen), not per call.
func (s *Session) ActiveTurn() *Turn {
	if id := s.info.CurrentTurnID; id != "" {
		if t := s.turns[id]; t != nil && IsActiveTurn(t.Status) {
			return t
		}
	}
	if s.activeGen == s.turnGen && s.turnGen != 0 {
		return s.activeCache
	}
	s.activeGen, s.activeCache = s.turnGen, nil
	for i := len(s.turnOrder) - 1; i >= 0; i-- {
		if t := s.turnOrder[i]; t.Status == TurnRunning || t.Status == TurnWaitingForApproval || t.Status == TurnWaitingForInput {
			s.activeCache = t
			break
		}
	}
	return s.activeCache
}

// QueuedTurns returns daemon-queued turns by queue position. The app asks
// on every message (the composer's placeholder): the list is kept per
// change of the turns (turnGen), not searched per call.
func (s *Session) QueuedTurns() []*Turn {
	if s.queuedGen != s.turnGen || s.turnGen == 0 {
		s.queuedGen, s.queued = s.turnGen, s.queuedTurns()
	}
	if len(s.queued) == 0 {
		return nil
	}
	return append([]*Turn(nil), s.queued...)
}

func (s *Session) queuedTurns() []*Turn {
	var out []*Turn
	for _, t := range s.turnOrder {
		if t.Status == TurnQueued {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].QueuePos != out[j].QueuePos {
			return out[i].QueuePos < out[j].QueuePos
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// QueuedUserTurns returns the daemon-queued turns the user submitted, by
// queue position. Inputs the daemon enqueued itself (a subagent's
// completion notice, monitor and process notices, wakeups, messages) wait
// in the same queue but are not the user's queued prompts: they are never
// listed, edited, removed or sent now from the composer.
func (s *Session) QueuedUserTurns() []*Turn {
	var out []*Turn
	for _, t := range s.QueuedTurns() {
		if t.FromUser() {
			out = append(out, t)
		}
	}
	return out
}

// Approval returns one approval.
func (s *Session) Approval(id string) *Approval { return s.approvals[id] }

// PendingApprovals returns undecided approvals, oldest first.
func (s *Session) PendingApprovals() []*Approval {
	var out []*Approval
	for _, id := range s.apprOrder {
		if a := s.approvals[id]; a.Pending() {
			out = append(out, a)
		}
	}
	return out
}

// Workers returns workers sorted by id.
func (s *Session) Workers() []*Worker {
	out := make([]*Worker, 0, len(s.workers))
	for _, w := range s.workers {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Stream returns the streaming overlay of a turn (nil when none).
func (s *Session) Stream(turnID string) *Stream { return s.streams[turnID] }

// Usage returns session usage totals (Known=false when never reported).
func (s *Session) Usage() Usage { return s.usage }

// Provider returns the provider the daemon last reported (agent.started,
// usage.recorded or session config); empty when unknown.
func (s *Session) Provider() string { return s.provider }

// Model returns the model the daemon last reported; empty when unknown.
func (s *Session) Model() string { return s.model }

// PermissionMode returns the daemon-reported permission mode, or "" when
// the daemon does not report modes (the footer then shows none).
// Cwd is the session's working directory: where its next shell command
// runs ("/cd" moves it), else its workspace.
func (s *Session) Cwd() string {
	if d := s.info.Config[ConfigShellCwd]; d != "" {
		return d
	}
	return s.info.WorkspacePath
}

func (s *Session) PermissionMode() string { return s.info.Config["permission_mode"] }

// ModeBeforePlan is the permission mode plan mode was entered from while
// this client was attached ("" when it was entered before).
func (s *Session) ModeBeforePlan() string { return s.beforePlan }

// Config returns a session config value ("" when unset).
func (s *Session) Config(key string) string { return s.info.Config[key] }

// Meta returns a session metadata value ("" when unset).
func (s *Session) Meta(key string) string { return s.info.Metadata[key] }

// Conn returns the connection state.
func (s *Session) Conn() Conn { return s.conn }

// SetConn records the connection state (from daemonlink).
func (s *Session) SetConn(c Conn) Change {
	if c.State != ConnConnected && s.conn.State == ConnConnected && c.Since.IsZero() {
		c.Since = time.Now()
	}
	if c.State != ConnConnected && c.Since.IsZero() {
		c.Since = s.conn.Since
	}
	s.conn = c
	return Change{Conn: true}
}

// Ext returns extension data stored by a registered reducer.
func (s *Session) Ext(key string) any { return s.ext[key] }

// SetExt stores extension data (for reducers registered outside this
// package, e.g. todos or background processes).
func (s *Session) SetExt(key string, v any) { s.ext[key] = v }

// LastUserItem returns the most recent user_message item.
func (s *Session) LastUserItem() *Item {
	for i := len(s.items) - 1; i >= 0; i-- {
		if s.items[i].Type == ItemUser {
			return s.items[i]
		}
	}
	return nil
}

// ---- internal mutation helpers (used by reducers in this package) ----

func (s *Session) nextRev() int64 { s.rev++; return s.rev }

// Touch bumps an item's revision so render caches refresh it, and
// records the change in the journal.
func (s *Session) Touch(it *Item) {
	if it != nil {
		it.Rev = s.nextRev()
		s.logItem(it, it.TurnID, -1)
	}
}

// touchTurn bumps a turn's revision (its record or status changed).
func (s *Session) touchTurn(t *Turn) {
	t.Rev = s.nextRev()
	s.logTurn(t.ID, false)
}

func (s *Session) putTurn(t *Turn) *Turn {
	// A person reads pasted text without its <pasted_content> tags.
	t.Input = ccprompt.UntagPastes(t.Input)
	if old, ok := s.turns[t.ID]; ok {
		// Keep derived fields.
		t.QueuePos, t.StatusReason = old.QueuePos, old.StatusReason
		if t.Provider == "" {
			t.Provider = old.Provider
		}
		if t.Model == "" {
			t.Model = old.Model
		}
		if !t.Usage.Known {
			t.Usage = old.Usage
		}
		*old = *t
		s.touchTurn(old)
		return old
	}
	s.touchTurn(t)
	s.turns[t.ID] = t
	s.turnOrder = append(s.turnOrder, t)
	if n := len(s.turnOrder); n > 1 && turnBefore(t, s.turnOrder[n-2]) {
		// Out of order: re-sort. Turns arriving in creation order (a
		// snapshot load, live turns) skip this, so loading n turns is
		// O(n), not O(n² log n).
		sort.SliceStable(s.turnOrder, func(i, j int) bool { return turnBefore(s.turnOrder[i], s.turnOrder[j]) })
	}
	return t
}

// turnBefore orders turns by creation time; a turn without one keeps its
// place.
func turnBefore(a, b *Turn) bool {
	if a.CreatedAt.IsZero() || b.CreatedAt.IsZero() {
		return false
	}
	return a.CreatedAt.Before(b.CreatedAt)
}

// ensureTurn returns the turn, creating a stub when the event names a
// turn the mirror has not seen.
func (s *Session) ensureTurn(id string, at time.Time) *Turn {
	if t := s.turns[id]; t != nil {
		return t
	}
	return s.putTurn(&Turn{ID: id, SessionID: s.info.ID, CreatedAt: at, UpdatedAt: at})
}

func (s *Session) putApproval(a *Approval) *Approval {
	if old, ok := s.approvals[a.ID]; ok {
		if len(a.Input) == 0 {
			a.Input = old.Input
		}
		if a.CallID == "" {
			a.CallID = old.CallID
		}
		if a.Summary == "" {
			a.Summary = old.Summary
		}
		if a.Resource == "" {
			a.Resource = old.Resource
		}
		if a.Tool == "" {
			a.Tool = old.Tool
		}
		if a.TurnID == "" {
			a.TurnID = old.TurnID
		}
		if a.CreatedAt.IsZero() {
			a.CreatedAt = old.CreatedAt
		}
		if a.ExpiresAt.IsZero() {
			a.ExpiresAt = old.ExpiresAt
		}
		a.ApprovalPrompt = old.ApprovalPrompt.merge(a.ApprovalPrompt)
		*old = *a
		s.linkApproval(old)
		return old
	}
	s.approvals[a.ID] = a
	s.apprOrder = append(s.apprOrder, a.ID)
	s.linkApproval(a)
	return a
}

// SandboxNetworkTool is the tool name of the sandbox proxy's question
// about a host (the daemon's permissions.SandboxNetworkTool).
const SandboxNetworkTool = "SandboxNetworkAccess"

// WorktreeTrustTool is the tool name of EnterWorktree's question before
// it uses a worktree of a repository that is not trusted (the daemon's
// permissions.WorktreeTrustTool); its input is {path, repository}.
const WorktreeTrustTool = "WorktreeTrust"

// linkApproval associates an approval with its tool call: by call_id when
// the daemon sends one, else with the newest unresolved call of the same
// tool in the same turn (design §2.4.1). The sandbox's question about a
// host is not the call's approval: the command already runs, and a
// refused host leaves it running (Claude Code draws the call as running,
// then with its result).
func (s *Session) linkApproval(a *Approval) {
	if a.Tool == SandboxNetworkTool {
		return
	}
	call := s.calls[a.CallID]
	if call == nil && a.CallID == "" {
		call = s.latestOpenCall(a.TurnID, a.Tool)
	}
	if call == nil {
		return
	}
	cid, _, _ := call.ToolCall()
	if a.CallID == "" {
		a.CallID = cid
	}
	ts := s.tool(cid)
	ts.ApprovalID = a.ID
	s.Touch(call)
}

func (s *Session) latestOpenCall(turnID, tool string) *Item {
	for i := len(s.items) - 1; i >= 0; i-- {
		it := s.items[i]
		if it.Type != ItemToolCall || (turnID != "" && it.TurnID != turnID) {
			continue
		}
		cid, name, _ := it.ToolCall()
		if tool != "" && name != tool {
			continue
		}
		if s.results[cid] == nil {
			return it
		}
	}
	return nil
}

func (s *Session) tool(callID string) *ToolState {
	ts := s.tools[callID]
	if ts == nil {
		ts = &ToolState{CallID: callID}
		s.tools[callID] = ts
	}
	return ts
}

// upsertItem inserts or replaces an item (idempotent by id) and maintains
// tool call/result links. It reports whether anything changed.
func (s *Session) upsertItem(it *Item) bool {
	if old, ok := s.itemIndex[it.ID]; ok {
		if !old.Missing && string(old.Content) == string(it.Content) && old.Seq == it.Seq {
			return false
		}
		seqChanged := old.Seq != it.Seq
		prevTurn := old.TurnID
		*old = *it
		old.Rev = s.nextRev()
		old.decodeEager()
		if seqChanged {
			s.sortItems()
			s.resetJournal() // the order changed: readers start over
		} else {
			s.logItem(old, prevTurn, -1)
		}
		s.linkItem(old)
		return true
	}
	if s.stashOlder(it) {
		// Older than the loaded range: kept for its page (older.go).
		return false
	}
	it.Rev = s.nextRev()
	it.decodeEager()
	s.itemIndex[it.ID] = it
	// Insert in Seq order: the list is always sorted (by Seq, stubs
	// without one last, ties in arrival order), so the item goes after
	// every item with a sequence not above its own and before the stubs.
	// Appending is the common case; an item arriving after local notices
	// goes before them without sorting the whole list.
	pos := len(s.items)
	if it.Seq != 0 {
		for pos > 0 && (s.items[pos-1].Seq == 0 || s.items[pos-1].Seq > it.Seq) {
			pos--
		}
	}
	s.items = append(s.items, nil)
	copy(s.items[pos+1:], s.items[pos:])
	s.items[pos] = it
	s.logItem(it, "", pos)
	s.linkItem(it)
	return true
}

func (s *Session) sortItems() {
	sort.SliceStable(s.items, func(i, j int) bool {
		a, b := s.items[i].Seq, s.items[j].Seq
		if a == 0 {
			return false
		}
		if b == 0 {
			return true
		}
		return a < b
	})
}

func (s *Session) linkItem(it *Item) {
	switch it.Type {
	case ItemToolCall:
		cid, _, _ := it.ToolCall()
		if cid != "" {
			s.calls[cid] = it
			// An approval may have arrived before its call.
			for _, id := range s.apprOrder {
				if a := s.approvals[id]; a.CallID == cid || (a.CallID == "" && a.Pending() && a.TurnID == it.TurnID) {
					s.linkApproval(a)
				}
			}
		}
	case ItemToolResult:
		cid, _, isErr := it.ToolResult()
		if cid == "" {
			return
		}
		s.results[cid] = it
		ts := s.tool(cid)
		ts.Running = false
		if isErr {
			ts.Failed = true
		}
		if call := s.calls[cid]; call != nil {
			s.Touch(call)
		}
	case ItemUser:
		if t := s.turns[it.TurnID]; t != nil && t.Input == "" {
			t.Input = it.Text()
		}
	}
}

func (s *Session) stream(turnID string) *Stream {
	st := s.streams[turnID]
	if st == nil {
		st = &Stream{TurnID: turnID}
		s.streams[turnID] = st
	}
	return st
}

// noteCallStart records that a model call of the turn begins at at: the
// turn started or a tool result came in. Claude Code 2.1.358 (live:
// a reply held back 3 s reads `Thought for 3s`, one held back 1.2 s
// after a 4 s command `Thought for 1s`) counts a thought from the
// request, not from its first reasoning text.
func (s *Session) noteCallStart(turnID string, at time.Time) {
	if turnID == "" || at.IsZero() {
		return
	}
	if s.callStart == nil {
		s.callStart = map[string]time.Time{}
	}
	s.callStart[turnID] = at
}

// takeCallStart returns the start of the turn's model call for its
// first output and forgets it (zero for later output of the call).
func (s *Session) takeCallStart(turnID string) time.Time {
	at := s.callStart[turnID]
	delete(s.callStart, turnID)
	return at
}

// endTurn clears ephemeral state when a turn reaches a terminal status.
func (s *Session) endTurn(t *Turn, at time.Time) {
	delete(s.streams, t.ID)
	delete(s.callStart, t.ID)
	for _, it := range s.items {
		if it.TurnID != t.ID || it.Type != ItemToolCall {
			continue
		}
		cid, _, _ := it.ToolCall()
		if ts := s.tools[cid]; ts != nil && ts.Running {
			ts.Running = false
			ts.EndedAt = at
			s.Touch(it)
		}
	}
	if s.info.CurrentTurnID == t.ID {
		s.info.CurrentTurnID = ""
	}
}

// PutLocalItem adds an item the client builds from an event (a notice
// line at its place in the conversation); it is idempotent by id.
func (s *Session) PutLocalItem(it *Item) Change {
	from := s.JournalPos()
	if !s.upsertItem(it) {
		return Change{}
	}
	return s.typed(Change{Items: []string{it.ID}}, from)
}
