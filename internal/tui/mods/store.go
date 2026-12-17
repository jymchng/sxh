package mods

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// ModInfo is one loaded mod as the daemon lists it (mods.list,
// mods.changed).
type ModInfo struct {
	Name       string   `json:"name"`
	Tier       string   `json:"tier,omitempty"`
	Provenance string   `json:"provenance,omitempty"`
	State      string   `json:"state,omitempty"` // loaded, failed, unloaded
	Errors     []string `json:"errors,omitempty"`
	Events     []string `json:"events,omitempty"`
	Builtin    bool     `json:"builtin,omitempty"`
	// Note names the events of the mod's hooks that the organization's
	// guard passes over.
	Note string `json:"note,omitempty"`
}

// SiteHook is one ui.render hook (docs/protocol/mods.md mods.list): the
// component it names ("*": any, or a pattern) and whose instances it
// hears (Plugin "*": every plugin's). The TUI asks the daemon only for
// covered sites.
type SiteHook struct {
	Component string `json:"component"`
	Plugin    string `json:"plugin,omitempty"`
	Hook      string `json:"hook,omitempty"`
	Matcher   string `json:"matcher,omitempty"`
}

// KeyHook is one ui.key hook and the keys its matcher names ("*": any).
type KeyHook struct {
	Hook    string   `json:"hook,omitempty"`
	Plugin  string   `json:"plugin,omitempty"`
	Keys    []string `json:"keys"`
	Matcher string   `json:"matcher,omitempty"`
}

// Changed is the hooked set (mods.changed, and mods.list's answer).
type Changed struct {
	// Loaded is false when the session has no mod host.
	Loaded       bool       `json:"loaded"`
	Mods         []ModInfo  `json:"mods"`
	Sites        []SiteHook `json:"sites,omitempty"`
	Keys         []KeyHook  `json:"keys,omitempty"`
	PromptEvents []string   `json:"prompt_events,omitempty"`
	// Statuses and Panes are the state a client attaching late needs.
	Statuses []StatusEntry `json:"statuses,omitempty"`
	Panes    []PaneSpec    `json:"panes,omitempty"`
	Placed   []Placed      `json:"placed,omitempty"`
	// Bar are the `place: 'bar'` toast lines on show.
	Bar []ToastSpec `json:"bar,omitempty"`
}

// Placed is a row a plugin placed in the transcript ($.ui.place).
type Placed struct {
	Plugin    string `json:"plugin"`
	ID        string `json:"id"`
	RequestID string `json:"request_id"`
}

// StatusEntry is a mod's status line ($.ui.status; Text "" removes it).
type StatusEntry struct {
	Plugin string `json:"plugin"`
	Text   string `json:"text,omitempty"`
	Remove bool   `json:"remove,omitempty"`
}

// ToastSpec is a mod's toast ($.ui.toast).
type ToastSpec struct {
	Plugin    string `json:"plugin"`
	Text      string `json:"text,omitempty"`
	Remove    bool   `json:"remove,omitempty"`
	Place     string `json:"place,omitempty"` // "" (the box) or "bar"
	Key       string `json:"key,omitempty"`
	Priority  string `json:"priority,omitempty"`
	TimeoutMs int    `json:"timeout_ms,omitempty"`
}

// PaneEvent is mods.pane: {op: open|close|state, pane}.
type PaneEvent struct {
	Op   string   `json:"op"`
	Pane PaneSpec `json:"pane"`
}

// PaneSpec is an open pane ($.ui.open).
type PaneSpec struct {
	Plugin        string `json:"plugin"`
	ID            string `json:"id"`
	Title         string `json:"title,omitempty"`
	Placement     string `json:"placement,omitempty"` // "" (the surface chooses), dock, inline, full
	Focus         bool   `json:"focus,omitempty"`
	CloseOnEscape bool   `json:"close_on_escape,omitempty"`
	HoldToasts    bool   `json:"hold_toasts,omitempty"`
	Rows          int    `json:"rows,omitempty"`
	Columns       int    `json:"columns,omitempty"`
	// Asked: the person opened this id from the plugin, now or in an
	// earlier session (the daemon's pluginPanes.asked record): unasked
	// opens of it seat from 110 columns instead of 144.
	Asked bool `json:"asked,omitempty"`
	// IsPlaced: the daemon seated it (an open the person asked for
	// seats at any width).
	IsPlaced bool `json:"is_placed,omitempty"`
	// IsShown: the daemon's record says it is on screen (mods.list).
	IsShown bool `json:"is_shown,omitempty"`
}

// RenderAnswer is mods.render's answer: {engine: true} (draw your own)
// or a tree, with refs (the props a hook passed the engine's node).
type RenderAnswer struct {
	Engine  bool                       `json:"engine,omitempty"`
	Tree    json.RawMessage            `json:"tree,omitempty"`
	Refs    map[string]json.RawMessage `json:"refs,omitempty"`
	Version int64                      `json:"version"`
}

// Answer is a decoded render answer.
type Answer struct {
	Tree   *Node
	Engine bool
	Refs   map[string]json.RawMessage
}

// DecodeAnswer decodes mods.render's answer.
func DecodeAnswer(a RenderAnswer) (*Answer, error) {
	out := &Answer{Engine: a.Engine, Refs: a.Refs}
	if !a.Engine && len(a.Tree) > 0 && string(a.Tree) != "null" {
		n, err := Decode(a.Tree)
		if err != nil {
			return nil, err
		}
		out.Tree = n
	}
	if out.Tree == nil {
		out.Engine = true
	}
	return out, nil
}

// Plugin is the plugin whose hook drew the tree's first marked element
// ("" when none is marked).
func (a *Answer) Plugin() string {
	if a == nil || a.Tree == nil {
		return ""
	}
	p := ""
	a.Tree.Walk(func(n *Node) {
		if p == "" && n.Plugin != "" {
			p = n.Plugin
		}
	})
	return p
}

// SiteKey names one cached drawing.
type SiteKey struct {
	Component string
	RequestID string
	Plugin    string
	Props     string // digest of props and viewport
}

// Digest is a stable digest of a site's input.
func Digest(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

type cached struct {
	a     *Answer
	stale bool
	// asked: a request is in flight.
	asked bool
	gen   uint64
}

// Pane is an open pane on this client.
type Pane struct {
	PaneSpec
	// Seated: drawn. A pane the mod opened on its own waits until the
	// person has opened it once (pluginPanes.asked) or the terminal is
	// wide enough.
	Seated bool
	Scroll int
	// Opened is when it was opened (newest pane first in the dock).
	Opened time.Time
}

// Toast is a toast on screen or waiting.
type Toast struct {
	ToastSpec
	Until time.Time
	shown bool
}

// DefaultToast is a toast's time on screen ($.ui.toast's 4000 ms).
const DefaultToast = 4 * time.Second

// Store is the client's mirror of the session's mods: the hooked set,
// status lines, toasts, panes, the band's fold, the focus, and the
// drawings answered so far.
type Store struct {
	// BuiltinOff are the built-in features switched off.
	BuiltinOff   map[string]bool
	Mods         []ModInfo
	Sites        []SiteHook
	Keys         []KeyHook
	PromptEvents []string
	statuses     []StatusEntry
	toasts       []*Toast
	Panes        []*Pane
	// Collapsed: the band is folded (ctrl+x ctrl+a, the `[-]` mark).
	Collapsed bool
	Focus     Focus
	cache     map[SiteKey]*cached
	gen       uint64
	// Gen counts changes that need a redraw of drawn sites.
	Gen uint64
}

// Focus is where the keys go: the prompt (Area ""), the band, or a pane.
type Focus struct {
	Area string // "", "band", "pane"
	Pane string // the pane's id
	Key  string // the focused control's key
	// Field state of the focused control.
	Value      string
	Cursor     int
	Highlight  int
	SelectOpen bool
	Editing    bool
}

// NewStore returns an empty store.
func NewStore() *Store { return &Store{cache: map[SiteKey]*cached{}} }

// Apply takes the daemon's hooked set.
func (s *Store) Apply(c Changed) {
	s.Mods, s.Sites, s.Keys, s.PromptEvents = c.Mods, c.Sites, c.Keys, c.PromptEvents
	if c.Statuses != nil {
		s.statuses = nil
		for _, st := range c.Statuses {
			s.SetStatus(st.Plugin, st.Text)
		}
	}
	if c.Panes != nil {
		// A pane the list names first (it can come before its mods.pane
		// event) is seated as an open is: placed by the daemon, or later
		// by Reseat at the terminal's current width, never at once.
		for _, p := range c.Panes {
			if s.Pane(p.ID) == nil {
				s.Panes = append(s.Panes, &Pane{PaneSpec: p, Seated: Seat(p, 0)})
			}
		}
	}
	// Statuses and panes of unloaded mods go with them.
	loaded := map[string]bool{}
	for _, m := range c.Mods {
		if m.State == "" || m.State == "loaded" {
			loaded[m.Name] = true
		}
	}
	keep := s.statuses[:0]
	for _, st := range s.statuses {
		if loaded[st.Plugin] {
			keep = append(keep, st)
		}
	}
	s.statuses = keep
	var panes []*Pane
	for _, p := range s.Panes {
		if loaded[p.Plugin] {
			panes = append(panes, p)
		}
	}
	s.Panes = panes
	s.InvalidateAll()
}

// Active lists the loaded mods' names in order.
func (s *Store) Active() []string {
	var out []string
	for _, m := range s.Mods {
		if (m.State == "" || m.State == "loaded") && !m.Builtin && m.Tier != "builtin" && m.Tier != "core" && m.Provenance != GuardID {
			out = append(out, m.Name)
		}
	}
	return out
}

// NotRunning are the plugins whose hooks module is not running (state
// "failed").
func (s *Store) NotRunning() []ModInfo {
	var out []ModInfo
	for _, m := range s.Mods {
		if m.State == "failed" {
			out = append(out, m)
		}
	}
	return out
}

// GuardID is the built-in guard as mods.list names it while it is
// seated (Claude Code's cc-plugin-sec-default@builtin).
const GuardID = "cc-plugin-sec-default@builtin"

// Guarded reports whether the built-in guard is seated.
func (s *Store) Guarded() bool {
	for _, m := range s.Mods {
		if m.Provenance == GuardID {
			return true
		}
	}
	return false
}

// HooksEvent reports whether a loaded mod hooks the event (mods.list
// events), e.g. "ui.offer".
func (s *Store) HooksEvent(name string) bool {
	for _, m := range s.Mods {
		if m.State != "" && m.State != "loaded" {
			continue
		}
		for _, e := range m.Events {
			if e == name {
				return true
			}
		}
	}
	return false
}

// Hooked reports a hooked render site.
func (s *Store) Hooked(component string) bool {
	for _, h := range s.Sites {
		if h.Component == component || h.Component == "*" {
			return true
		}
	}
	return false
}

// HookedFor reports a hooked site whose matcher can hear requestID (a
// Pane hook matches by requestId).
func (s *Store) HookedFor(component, requestID string) bool {
	for _, h := range s.Sites {
		if h.Component != component && h.Component != "*" {
			continue
		}
		if rid, ok := matcherField(h.Matcher, "requestId"); ok && requestID != "" && rid != requestID {
			continue
		}
		return true
	}
	return false
}

// SetStatus sets or removes a plugin's status line, keeping load order.
func (s *Store) SetStatus(plugin, text string) {
	for i, st := range s.statuses {
		if st.Plugin == plugin {
			if text == "" {
				s.statuses = append(s.statuses[:i], s.statuses[i+1:]...)
			} else {
				s.statuses[i].Text = text
			}
			return
		}
	}
	if text != "" {
		s.statuses = append(s.statuses, StatusEntry{Plugin: plugin, Text: text})
		order := map[string]int{}
		for i, m := range s.Mods {
			order[m.Name] = i + 1
		}
		sort.SliceStable(s.statuses, func(i, j int) bool {
			a, b := order[s.statuses[i].Plugin], order[s.statuses[j].Plugin]
			if a == 0 || b == 0 {
				return false
			}
			return a < b
		})
	}
}

// Statuses are the status lines in load order.
func (s *Store) Statuses() []StatusEntry { return s.statuses }

// Toast queues a toast. A toast with the key of one waiting or on
// screen replaces it.
func (s *Store) Toast(t ToastSpec, now time.Time) {
	d := DefaultToast
	if t.TimeoutMs > 0 {
		d = time.Duration(t.TimeoutMs) * time.Millisecond
	}
	nt := &Toast{ToastSpec: t, Until: now.Add(d)}
	for i, o := range s.toasts {
		if t.Key != "" && o.Key == t.Key && o.Plugin == t.Plugin {
			s.toasts[i] = nt
			return
		}
	}
	s.toasts = append(s.toasts, nt)
}

// Toasts returns the box toast on screen (nil: none) and drops expired
// ones. A pane with holdToasts that is showing holds them.
func (s *Store) CurrentToast(now time.Time, place string) *Toast {
	if s.holding() {
		return nil
	}
	keep := s.toasts[:0]
	var cur *Toast
	for _, t := range s.toasts {
		if t.shown && !now.Before(t.Until) {
			continue
		}
		keep = append(keep, t)
	}
	s.toasts = keep
	for _, t := range s.toasts {
		if (t.Place == "bar") != (place == "bar") {
			continue
		}
		if !t.shown {
			// Its time starts when it shows.
			t.shown, t.Until = true, now.Add(t.timeout())
		}
		cur = t
		break
	}
	return cur
}

func (t *Toast) timeout() time.Duration {
	if t.TimeoutMs > 0 {
		return time.Duration(t.TimeoutMs) * time.Millisecond
	}
	return DefaultToast
}

// NextToastChange is when the toasts next change (zero: never).
func (s *Store) NextToastChange() time.Time {
	var at time.Time
	for _, t := range s.toasts {
		if t.shown && (at.IsZero() || t.Until.Before(at)) {
			at = t.Until
		}
	}
	return at
}

func (s *Store) holding() bool {
	for _, p := range s.Panes {
		if p.Seated && p.HoldToasts {
			return true
		}
	}
	return false
}

// Pane returns the open pane with id.
func (s *Store) Pane(id string) *Pane {
	for _, p := range s.Panes {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// Seat decides whether a pane opened at terminal width w is drawn: the
// daemon placed it, or the terminal is wide enough for an unasked open
// (144 columns, 110 for an id the person opened before).
func Seat(p PaneSpec, w int) bool {
	if p.IsPlaced || p.Placement == "full" {
		return true
	}
	if p.Asked {
		return w >= DockMinWidth
	}
	return w >= UnaskedMinWidth
}

// Open records an opened pane; it returns the pane and whether it is
// seated now.
func (s *Store) Open(p PaneSpec, w int, now time.Time) *Pane {
	if old := s.Pane(p.ID); old != nil {
		old.PaneSpec = p
		if !old.Seated {
			old.Seated = Seat(p, w)
		}
		s.Gen++
		return old
	}
	np := &Pane{PaneSpec: p, Seated: Seat(p, w), Opened: now}
	s.Panes = append([]*Pane{np}, s.Panes...)
	s.Gen++
	return np
}

// Close drops a pane; the focus goes back to the prompt if it was there.
func (s *Store) Close(id string) bool {
	for i, p := range s.Panes {
		if p.ID == id {
			s.Panes = append(s.Panes[:i], s.Panes[i+1:]...)
			if s.Focus.Area == "pane" && s.Focus.Pane == id {
				s.Focus = Focus{}
			}
			s.Gen++
			return true
		}
	}
	return false
}

// Reseat seats waiting panes the terminal is now wide enough for.
func (s *Store) Reseat(w int) {
	for _, p := range s.Panes {
		if !p.Seated && Seat(p.PaneSpec, w) {
			p.Seated = true
			s.Gen++
		}
	}
}

// Seated lists the panes drawn, newest first.
func (s *Store) Seated() []*Pane {
	var out []*Pane
	for _, p := range s.Panes {
		if p.Seated {
			out = append(out, p)
		}
	}
	return out
}

// Answer returns the cached drawing of a site, whether it is fresh, and
// whether a request should be sent now (none in flight).
func (s *Store) Answer(k SiteKey) (a *Answer, fresh, ask bool) {
	c := s.cache[k]
	if c == nil || c.a == nil {
		// A drawing of the same site with other props stands in until the
		// new one arrives (asked or not yet), so the site does not blink
		// out and keeps its focus stop.
		for ok, oc := range s.cache {
			if ok != k && ok.Component == k.Component && ok.RequestID == k.RequestID && ok.Plugin == k.Plugin && oc.a != nil {
				a = oc.a
			}
		}
		if c == nil {
			return a, false, true
		}
		return a, false, !c.asked
	}
	return c.a, !c.stale, !c.asked && c.stale
}

// Asked marks a request in flight.
func (s *Store) Asked(k SiteKey) {
	c := s.cache[k]
	if c == nil {
		c = &cached{}
		s.cache[k] = c
	}
	c.asked = true
	c.gen = s.gen
}

// Put stores an answer.
func (s *Store) Put(k SiteKey, a *Answer) {
	c := s.cache[k]
	if c == nil {
		c = &cached{}
		s.cache[k] = c
	}
	// An invalidation since the request was sent leaves it stale.
	stale := c.asked && c.gen != s.gen
	c.a, c.asked, c.stale = a, false, stale
	// Older drawings of the site with other props are dropped.
	for ok := range s.cache {
		if ok != k && ok.Component == k.Component && ok.RequestID == k.RequestID && ok.Plugin == k.Plugin && !s.cache[ok].asked {
			delete(s.cache, ok)
		}
	}
	s.Gen++
}

// Failed clears a request that got no answer; the engine's drawing
// stands.
func (s *Store) Failed(k SiteKey) {
	if c := s.cache[k]; c != nil {
		c.asked = false
		if c.a == nil {
			c.a = &Answer{Engine: true}
		}
	}
	s.Gen++
}

// Invalidate marks a plugin's drawings stale (mods.invalidate);
// component and requestID narrow it.
func (s *Store) Invalidate(plugin, component, requestID string) {
	s.gen++
	for k, c := range s.cache {
		if component != "" && k.Component != component {
			continue
		}
		if requestID != "" && k.RequestID != requestID {
			continue
		}
		if plugin != "" && c.a != nil && !answerFrom(c.a, plugin) && k.Plugin != plugin && !c.a.Engine {
			continue
		}
		c.stale = true
	}
	s.Gen++
}

func answerFrom(a *Answer, plugin string) bool {
	found := false
	if a.Tree != nil {
		a.Tree.Walk(func(n *Node) { found = found || n.Plugin == plugin })
	}
	return found
}

// InvalidateAll marks every drawing stale.
func (s *Store) InvalidateAll() { s.Invalidate("", "", "") }

// Reset forgets drawings and session-scoped state (a new session).
func (s *Store) Reset() {
	s.cache = map[SiteKey]*cached{}
	s.Focus = Focus{}
	s.Gen++
}

// EventHooked reports an event some loaded mod hooks (a glob counts).
func (s *Store) EventHooked(ev string) bool {
	for _, m := range s.Mods {
		for _, e := range m.Events {
			if e == ev || e == "*" {
				return true
			}
			if p, ok := strings.CutSuffix(e, ".*"); ok && strings.HasPrefix(ev, p+".") {
				return true
			}
		}
	}
	return false
}

// Rotate brings the next (step 1) or previous (-1) seated pane to the
// front.
func (s *Store) Rotate(step int) {
	var seated []int
	for i, p := range s.Panes {
		if p.Seated {
			seated = append(seated, i)
		}
	}
	if len(seated) < 2 {
		return
	}
	panes := make([]*Pane, len(s.Panes))
	copy(panes, s.Panes)
	n := len(seated)
	for k, i := range seated {
		j := seated[((k+step)%n+n)%n]
		s.Panes[i] = panes[j]
	}
	s.Gen++
}

// matcherField reads `name=value` from a matcher as mods.list spells it
// ("{component=Pane, requestId=files}").
func matcherField(m, name string) (string, bool) {
	m = strings.Trim(strings.TrimSpace(m), "{}")
	for _, part := range strings.Split(m, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(k) == name {
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			if strings.ContainsAny(v, "*/|[") {
				return "", false // a pattern: let the daemon decide
			}
			return v, true
		}
	}
	return "", false
}
