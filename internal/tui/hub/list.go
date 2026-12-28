package hub

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// The hub list (HUB-03, HUB-06, HUB-11, HUB-13): sections (the Pinned
// group, then the state groups or one per workspace), each with a
// selectable header, its session rows in a stable order, and the child
// sessions of the rows expanded with Tab.

// Prefs are the hub choices kept between runs: pins and their order,
// manual order inside a section, collapsed sections, the grouping, and
// when a failure was looked at. The app stores them in sxhd's
// per-principal document (client.prefs, key "hub"; HUB-18) with
// $XDG_STATE_HOME/sxh/tui/hub.json as the local copy, and the grouping
// in fleetViewGroupMode of the global file, as Claude Code does.
type Prefs struct {
	Pinned    []string             `json:"pinned,omitempty"`
	Order     map[string][]string  `json:"order,omitempty"`
	Collapsed []string             `json:"collapsed,omitempty"`
	GroupBy   string               `json:"group_by,omitempty"` // "" (state) or "workspace"
	Seen      map[string]time.Time `json:"seen,omitempty"`     // session -> its last activity when looked at
	// Warned lists the workspaces the one-time "2 sessions edit the same
	// workspace" warning was shown for (HUB-10).
	Warned []string `json:"warned,omitempty"`
}

// clone copies the prefs for the app to store while the hub changes them.
func (p Prefs) clone() Prefs {
	c := Prefs{GroupBy: p.GroupBy}
	c.Pinned = append([]string(nil), p.Pinned...)
	c.Collapsed = append([]string(nil), p.Collapsed...)
	c.Warned = append([]string(nil), p.Warned...)
	if p.Order != nil {
		c.Order = map[string][]string{}
		for k, v := range p.Order {
			c.Order[k] = append([]string(nil), v...)
		}
	}
	if p.Seen != nil {
		c.Seen = map[string]time.Time{}
		for k, v := range p.Seen {
			c.Seen[k] = v
		}
	}
	return c
}

// GroupByWorkspace is Prefs.GroupBy for the workspace view (Alt+g).
const GroupByWorkspace = "workspace"

// Selection keys: a session row is its id; headers and child rows are
// prefixed so they never collide with an id.
const (
	headerKey = "§h:"
	childKey  = "§c:"
	pinnedSec = "pinned"
)

type rowKind int

const (
	rowSession rowKind = iota
	rowHeader
	rowChild
)

// listRow is one selectable line of the list.
type listRow struct {
	kind  rowKind
	key   string // selection key
	sec   string // section key
	label string // header label
	g     Group  // header: the state group (state view)
	e     *Entry // session or child
	depth int    // child depth (1 = direct child)
	root  string // child: its root row
	count int    // header: rows in the section
}

// section is one group of the list.
type section struct {
	key, label string
	g          Group
	state      bool // a state group (its help text and priority apply)
	rows       []*Entry
}

// markSeen records that the user looked at session id now.
func (h *Hub) markSeen(id string) {
	e := h.entries[id]
	if e == nil {
		return
	}
	if h.prefs.Seen == nil {
		h.prefs.Seen = map[string]time.Time{}
	}
	at := lastActive(e)
	if at.IsZero() {
		at = time.Unix(1, 0)
	}
	if old, ok := h.prefs.Seen[id]; ok && !at.After(old) {
		return
	}
	h.prefs.Seen[id] = at
	if e.Status == StatusFailed || e.Status == StatusInterrupted {
		h.prefsDirty = true
	}
}

func (h *Hub) groupOf(e *Entry) Group { return groupOf(e) }

// placeOf is the group a row is listed under: its own, except that the
// row armed by Ctrl+X stays in the group it had when armed until the arm
// ends (Claude Code 2.1.337: `deleteConfirm.arm(id, …, group, sortKey)`;
// a stopped row reads `stopped · ctrl+x again to remove` under Working
// and moves to Completed two seconds later).
func (h *Hub) placeOf(e *Entry) Group {
	if h.stopSec == "" && h.stopID == e.SessionID && h.armed_(h.now) {
		return h.stopGrp
	}
	return h.groupOf(e)
}

func (h *Hub) pinned(id string) bool {
	for _, p := range h.prefs.Pinned {
		if p == id {
			return true
		}
	}
	return false
}

func (h *Hub) collapsed(sec string) bool {
	for _, c := range h.prefs.Collapsed {
		if c == sec {
			return true
		}
	}
	return false
}

// sections builds the list's groups: Pinned first, then the state groups
// (HUB-03 order) or one group per workspace (Alt+g), filtered by find.
func (h *Hub) sections() []section {
	f := parseFilter(h.filter)
	var pins []*Entry
	for _, id := range h.prefs.Pinned {
		if e := h.entries[id]; e != nil && f.match(e, h.groupOf(e), true) {
			pins = append(pins, e)
		}
	}
	var out []section
	if len(pins) > 0 {
		out = append(out, section{key: pinnedSec, label: "Pinned", rows: pins})
	}
	var rest []*Entry
	for _, e := range h.entries {
		if !h.pinned(e.SessionID) && f.match(e, h.groupOf(e), false) {
			rest = append(rest, e)
		}
	}
	if h.prefs.GroupBy == GroupByWorkspace {
		by := map[string][]*Entry{}
		for _, e := range rest {
			by[e.WorkspacePath] = append(by[e.WorkspacePath], e)
		}
		var keys []string
		for k := range by {
			keys = append(keys, k)
		}
		home := filepath.Clean(h.o.Workspace)
		sort.Slice(keys, func(i, j int) bool {
			hi, hj := filepath.Clean(keys[i]) == home, filepath.Clean(keys[j]) == home
			if hi != hj {
				return hi
			}
			return keys[i] < keys[j]
		})
		for _, k := range keys {
			rows := by[k]
			// Claude Code 2.1.358 (live): a directory's sessions in
			// the order they were started, whatever their state.
			sort.SliceStable(rows, func(i, j int) bool {
				if !rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
					return rows[i].CreatedAt.Before(rows[j].CreatedAt)
				}
				return rows[i].SessionID < rows[j].SessionID
			})
			key := "ws:" + k
			out = append(out, section{key: key, label: nonEmpty(k, "(no workspace)"), rows: h.ordered(key, rows)})
		}
		return out
	}
	for _, g := range []Group{GroupNeedsYou, GroupRunning, GroupIdle} {
		var rows []*Entry
		for _, e := range rest {
			if h.placeOf(e) == g {
				rows = append(rows, e)
			}
		}
		if len(rows) == 0 {
			continue
		}
		sortGroup(g, rows)
		key := g.key()
		out = append(out, section{key: key, label: g.String(), g: g, state: true, rows: h.ordered(key, rows)})
	}
	return out
}

// ordered applies the manual order of a section (Shift+↑/↓): rows the
// user placed come first in that order, the others follow in the
// default order.
func (h *Hub) ordered(sec string, rows []*Entry) []*Entry {
	order := h.prefs.Order[sec]
	if len(order) == 0 {
		return rows
	}
	pos := map[string]int{}
	for i, id := range order {
		pos[id] = i
	}
	out := append([]*Entry(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, oi := pos[out[i].SessionID]
		pj, oj := pos[out[j].SessionID]
		switch {
		case oi && oj:
			return pi < pj
		case oi != oj:
			return oi
		}
		return false
	})
	return out
}

// listRows flattens the sections into the selectable lines: a header per
// section, its rows unless collapsed, and the expanded children.
func (h *Hub) listRows() []listRow {
	if h.frame.on && h.frame.rows != nil {
		return h.frame.rows
	}
	out := h.buildRows()
	if h.frame.on {
		h.frame.rows = out
	}
	return out
}

// frameMemo holds what one View call computes once: the rows of the
// list are the same for every reader within a frame, and sorting them
// again for each (the selection, the list, the footer, the natural
// height) made a frame's cost grow four times as fast with the number
// of sessions (OWN-121, BenchmarkHubView300).
type frameMemo struct {
	on   bool
	rows []listRow
}

// rowBuilds counts buildRows calls (the frame guard's measure,
// TestHubFrameWorkDoesNotRepeat).
var rowBuilds int

// buildRows lists the rows: sections, their sessions, expanded children.
func (h *Hub) buildRows() []listRow {
	rowBuilds++
	var out []listRow
	for _, s := range h.sections() {
		out = append(out, listRow{kind: rowHeader, key: headerKey + s.key, sec: s.key, label: s.label, g: s.g, count: len(s.rows)})
		if h.collapsed(s.key) {
			continue
		}
		for _, e := range s.rows {
			out = append(out, listRow{kind: rowSession, key: e.SessionID, sec: s.key, e: e})
			if h.expanded[e.SessionID] {
				for _, c := range h.trees[e.SessionID] {
					out = append(out, listRow{kind: rowChild, key: childKey + c.e.SessionID, sec: s.key, e: c.e, depth: c.depth, root: e.SessionID})
				}
			}
		}
	}
	return out
}

// rowAt returns the listed row with key (nil when not listed).
func rowAt(rows []listRow, key string) *listRow {
	for i := range rows {
		if rows[i].key == key {
			return &rows[i]
		}
	}
	return nil
}

// selRow is the selected listed row, or nil.
func (h *Hub) selRow() *listRow { return rowAt(h.syncSel(), h.sel) }

// selEntry is the selected session (a root row; nil on a header or a
// child row).
func (h *Hub) selEntry() *Entry {
	if r := h.selRow(); r != nil && r.kind == rowSession {
		return r.e
	}
	return nil
}

// ---- children (Tab, HUB-13) ----

// childRow is one subagent session under an expanded row.
type childRow struct {
	e     *Entry
	depth int
}

// SetTree installs the subagent tree of a root row (session.tree) for its
// expanded children.
func (h *Hub) SetTree(rootID string, root state.TreeNode) {
	var rows []childRow
	var walk func(n *state.TreeNode, depth int)
	walk = func(n *state.TreeNode, depth int) {
		for i := range n.Children {
			c := &n.Children[i]
			e := &Entry{SessionID: c.SessionID, Name: c.Name, Kind: c.Kind, ParentSessionID: c.ParentSessionID, RootSessionID: rootID,
				Depth: depth, Description: c.Description, SubagentType: c.SubagentType, Activity: c.Activity,
				PendingApprovals: c.PendingApprovals, Usage: c.Usage, SubtreeUsage: c.SubtreeUsage,
				CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, LastActivityAt: c.UpdatedAt, Status: treeStatus(c)}
			if e.PendingApprovals > 0 {
				e.NeedsInput = true
			}
			rows = append(rows, childRow{e: e, depth: depth})
			walk(c, depth+1)
		}
	}
	walk(&root, 1)
	h.trees[rootID] = rows
	h.treeErr[rootID] = ""
}

// TreeFailed reports a tree that could not be read.
func (h *Hub) TreeFailed(rootID, err string) { h.treeErr[rootID] = err }

func treeStatus(c *state.TreeNode) string {
	switch {
	case c.PendingApprovals > 0:
		return StatusNeedsInput
	case c.Status == state.AgentRunning:
		return StatusRunning
	case c.Status == state.AgentFailed:
		return StatusFailed
	case c.Status == state.AgentCancelled || c.Status == state.AgentInterrupted:
		return StatusInterrupted
	}
	return StatusIdle
}

// ---- find (Ctrl+f, HUB-11) ----

// filter is a parsed find query: `state:`, `name:`, `ws:`, `agent:`,
// `tag:` tokens and free words (matched against the title, activity and
// workspace).
type filter struct {
	states, names, ws, agents, tags, words []string
}

func parseFilter(q string) filter {
	var f filter
	q = strings.ToLower(q)
	// Claude Code's prefix (`n:`, `s:`, `a:`) names the field of the
	// words that follow it; sxh's own tokens stay usable after it.
	var field *[]string
	var plain []string
	if findPrefixed(q) {
		switch q[0] {
		case 'n':
			field = &f.names
		case 's':
			field = &f.states
		case 'a':
			field = &f.agents
		}
		q = q[2:]
	}
	for _, tok := range strings.Fields(q) {
		k, v, ok := strings.Cut(tok, ":")
		if (!ok || v == "") && field != nil {
			plain = append(plain, tok)
			continue
		}
		if !ok || v == "" {
			f.words = append(f.words, tok)
			continue
		}
		switch k {
		case "state", "s":
			f.states = append(f.states, v)
		case "name", "n":
			f.names = append(f.names, v)
		case "ws", "workspace":
			f.ws = append(f.ws, v)
		case "agent", "a":
			f.agents = append(f.agents, v)
		case "tag", "t":
			f.tags = append(f.tags, v)
		default:
			f.words = append(f.words, tok)
		}
	}
	if len(plain) > 0 {
		// One value: `n:fix the` finds the names that hold "fix the".
		*field = append(*field, strings.Join(plain, " "))
	}
	return f
}

func (f filter) empty() bool {
	return len(f.states)+len(f.names)+len(f.ws)+len(f.agents)+len(f.tags)+len(f.words) == 0
}

// stateWords are the names `state:` accepts for each group.
var stateWords = map[Group][]string{
	GroupNeedsYou: {"needs", "need", "needs-input", "input", "awaiting", "waiting", "approval", "question"},
	GroupRunning:  {"working", "running", "run", "queued", "starting"},
	GroupIdle:     {"completed", "done", "idle", "interrupted"},
}

func (f filter) match(e *Entry, g Group, pinned bool) bool {
	if f.empty() {
		return true
	}
	anyOf := func(vals []string, fn func(string) bool) bool {
		if len(vals) == 0 {
			return true
		}
		for _, v := range vals {
			if fn(v) {
				return true
			}
		}
		return false
	}
	has := func(s, sub string) bool { return strings.Contains(strings.ToLower(s), sub) }
	if !anyOf(f.states, func(v string) bool {
		if v == "pinned" || v == "pin" {
			return pinned
		}
		for _, w := range stateWords[g] {
			if strings.HasPrefix(w, v) {
				return true
			}
		}
		if strings.HasPrefix(StatusStopped, v) && stopped(e) {
			return true
		}
		return strings.HasPrefix(strings.ToLower(e.Status), v)
	}) {
		return false
	}
	if !anyOf(f.names, func(v string) bool { return has(e.Title(), v) || strings.HasPrefix(strings.ToLower(e.SessionID), v) }) {
		return false
	}
	if !anyOf(f.ws, func(v string) bool { return has(e.WorkspacePath, v) }) {
		return false
	}
	if !anyOf(f.agents, func(v string) bool { return has(e.SubagentType, v) || has(e.Kind, v) }) {
		return false
	}
	if !anyOf(f.tags, func(v string) bool {
		for k, val := range e.Metadata {
			if has(k, v) || has(val, v) {
				return true
			}
		}
		return false
	}) {
		return false
	}
	for _, w := range f.words {
		if !has(e.Title(), w) && !has(e.Activity, w) && !has(e.WorkspacePath, w) {
			return false
		}
	}
	return true
}

// SetPrefs replaces the hub's choices with a stored document that
// another client of the same user changed (client.prefs.changed); the
// selection follows its row.
func (h *Hub) SetPrefs(p Prefs) {
	h.prefs = p.clone()
	h.prefsDirty = false
}
