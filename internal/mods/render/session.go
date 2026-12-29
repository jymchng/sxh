package render

import (
	"context"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Emitter publishes a session's events: the daemon's EventService
// (application.EventService has these two methods).
type Emitter interface {
	Durable(ctx context.Context, sessionID, typ string, payload map[string]any) error
	Ephemeral(ctx context.Context, sessionID, typ string, payload map[string]any)
}

// Attached, when set, replaces every session's own attachment check
// (SetAttached; tests). Nil: each session asks its daemon.
var Attached func(ctx context.Context, sessionID string) bool

// Session is the UI record of one root session's mod host.
type Session struct {
	ID string

	// KeyBound is how long the hooks of one key press may take together
	// (0: the package's KeyBound).
	KeyBound time.Duration

	// Ask is the core of $.ui.ask's tool.call of AskUserQuestion: the
	// engine's own question dialog. e is the tool.call input; it answers
	// the tool.call result ({result: {answers: {[question]: label}}}).
	// Nil: "no tool named "AskUserQuestion" in this session".
	Ask func(ctx context.Context, e host.Value) (host.Value, error)
	// Memory keeps the panes a person opened across sessions; nil: Bind
	// sets the global state file of the host's config home.
	Memory PaneMemory

	emit           Emitter
	debugf, errorf func(string)
	// isAttached reports whether a controller is attached to the session
	// (a client that draws and answers client calls), asked of the
	// session's own daemon (SetAttached); nil means "unknown", taken as
	// attached when the session has an emitter.
	isAttached func(ctx context.Context, sessionID string) bool

	// paneMu orders each change of s.panes with its mods.pane event
	// (taken before mu): concurrent mods.ui_event calls (a client's pane
	// report and the person's close) must not publish a state event after
	// the close of its pane, or a client would see the pane again.
	paneMu sync.Mutex

	mu        sync.Mutex
	h         *host.Host
	statuses  map[string]string
	panes     []*pane
	asked     map[string]bool
	placed    []dto.ModPlaced
	bar       []dto.ModToast
	theme     any
	instances map[string]*instance
	columns   int
	calls     map[string]chan reply
	callSeq   int64
	questions map[string]chan string
	mounts    map[string]*mount
	mountSeq  int64
	shipped   map[string]bool

	// ui.resolve's tables by plugin, surface and component (resolve.go).
	resolved     map[string]*jsrt.Object
	resolvedRefs []*host.FuncRef
	resolving    chan struct{}

	// Writes since a drawing began (render.go stale): gen counts
	// $.state writes and dropped instances, logged in sets; allGen counts
	// drops of every drawing.
	gen uint64
	// unboundChange: OnChange came before Bind.
	unboundChange bool
	allGen        uint64
	sets          []setRec

	invMu      sync.Mutex
	invLast    time.Time
	invPending bool
	invTimer   *time.Timer
}

// NewSession makes the UI record of a session. emit may be nil (tests,
// sxh plugin test); debugf and errorf receive the debug log and a
// headless run's stderr lines (nil: dropped).
func NewSession(id string, emit Emitter, debugf, errorf func(string)) *Session {
	return &Session{ID: id, emit: emit, debugf: debugf, errorf: errorf,
		statuses: map[string]string{}, asked: map[string]bool{}, instances: map[string]*instance{},
		calls: map[string]chan reply{}, questions: map[string]chan string{}, mounts: map[string]*mount{}}
}

var (
	regMu  sync.Mutex
	byHost = map[*host.Host]*Session{}
	byID   = map[string]*Session{}
)

// Bind ties the session to its host: the ui, theme and audio nouns find
// it from a call's host.
func (s *Session) Bind(h *host.Host) {
	regMu.Lock()
	byHost[h] = s
	if s.ID != "" {
		byID[s.ID] = s
	}
	regMu.Unlock()
	s.mu.Lock()
	s.h = h
	if s.Memory == nil {
		if dir := h.Session().ConfigDir; dir != "" {
			s.Memory = GlobalPaneMemory{Home: sxhhome.For(dir)}
		}
	}
	missed := s.unboundChange
	s.unboundChange = false
	s.mu.Unlock()
	// The host loaded its mods before it was bound (host.Sessions.Open
	// loads, then the caller binds): the change it reported then is
	// told now, with the sites the loaded hooks draw.
	if missed {
		s.OnChange()
	}
}

// Close forgets the session (its host closed).
func (s *Session) Close() {
	regMu.Lock()
	for h, x := range byHost {
		if x == s {
			delete(byHost, h)
		}
	}
	if byID[s.ID] == s {
		delete(byID, s.ID)
	}
	regMu.Unlock()
	s.mu.Lock()
	for _, in := range s.instances {
		in.release()
	}
	s.instances = map[string]*instance{}
	for id, ch := range s.calls {
		close(ch)
		delete(s.calls, id)
	}
	s.mu.Unlock()
}

// For is the session bound to a host; a host nobody bound (a test's)
// gets an unbound one.
func For(h *host.Host) *Session {
	regMu.Lock()
	defer regMu.Unlock()
	if s, ok := byHost[h]; ok {
		return s
	}
	s := NewSession(h.Session().ID, nil, nil, nil)
	s.h = h
	byHost[h] = s
	return s
}

// Get finds a session's UI record by session id: the bound one, else
// the one of the session's mod host (host.Sessions), else nil.
func Get(sessionID string) *Session {
	regMu.Lock()
	s := byID[sessionID]
	regMu.Unlock()
	if s != nil {
		return s
	}
	if h := host.Sessions.Get(sessionID); h != nil {
		return For(h)
	}
	return nil
}

// Host is the bound host (nil before Bind).
func (s *Session) Host() *host.Host {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.h
}

func (s *Session) durable(typ string, payload map[string]any) {
	if s.emit == nil {
		return
	}
	payload["session_id"] = s.ID
	_ = s.emit.Durable(context.Background(), s.ID, typ, payload)
}

func (s *Session) ephemeral(typ string, payload map[string]any) {
	if s.emit == nil {
		return
	}
	payload["session_id"] = s.ID
	s.emit.Ephemeral(context.Background(), s.ID, typ, payload)
}

func (s *Session) debug(text string) {
	if s.debugf != nil {
		s.debugf(text)
	}
}

// attached reports whether a client is there to draw or answer.
func (s *Session) attached(ctx context.Context) bool {
	if s.emit == nil {
		return false
	}
	if f := Attached; f != nil {
		return f(ctx, s.ID)
	}
	if s.isAttached == nil {
		return true
	}
	return s.isAttached(ctx, s.ID)
}

// SetAttached sets the session's check for an attached controller
// (before the session is used).
func (s *Session) SetAttached(f func(ctx context.Context, sessionID string) bool) { s.isAttached = f }

// Notice sends a durable `∷ <plugin>: <text>` row (mods.notice).
func (s *Session) Notice(plugin, text string) {
	s.durable(event.ModsNotice, map[string]any{"plugin": plugin, "text": text})
}

// Sink is the host's Sink for this session: Notice rows become
// mods.notice, Debug and Stderr go to the functions NewSession took.
func (s *Session) Sink() host.Sink { return sink{s} }

type sink struct{ s *Session }

func (k sink) Notice(plugin, text string) { k.s.Notice(plugin, text) }
func (k sink) Debug(text string)          { k.s.debug(text) }
func (k sink) Stderr(text string) {
	if k.s.errorf != nil {
		k.s.errorf(text)
	}
}

// OnStateSet is host.Config.OnStateSet: the drawings that read the
// value are dropped and their clients told (mods.invalidate).
func (s *Session) OnStateSet(ref host.StateRef) {
	key := refKey(ref)
	family := ref.Plugin + "." + ref.Key
	s.mu.Lock()
	s.logSet(setRec{key: key, family: family, whole: ref.ID == ""})
	var stale []*instance
	for k, in := range s.instances {
		if in.entry == nil {
			continue
		}
		if in.entry.reads[key] || (ref.ID == "" && in.entry.families[family]) {
			stale = append(stale, in)
			in.entry = nil
			_ = k
		}
	}
	s.mu.Unlock()
	for _, in := range stale {
		s.invalidated(in.plugin, in.component, in.requestID)
	}
}

func refKey(r host.StateRef) string { return r.String() }

// invalidated tells clients one drawing is stale.
func (s *Session) invalidated(plugin, component, requestID string) {
	p := map[string]any{}
	if plugin != "" {
		p["plugin"] = plugin
	}
	if component != "" {
		p["component"] = component
	}
	if requestID != "" {
		p["request_id"] = requestID
	}
	s.ephemeral(event.ModsInvalidate, p)
}

// InvalidateAll drops every cached drawing ($.ui.invalidate("ui.render"),
// a reload), at most ten times a second (thirty for the terminal's shown
// sites); sooner calls fold into one.
func (s *Session) InvalidateAll() {
	s.mu.Lock()
	s.allGen++
	for _, in := range s.instances {
		in.entry = nil
	}
	s.mu.Unlock()
	s.invMu.Lock()
	defer s.invMu.Unlock()
	const gap = time.Second / 30
	if since := time.Since(s.invLast); since >= gap && !s.invPending {
		s.invLast = time.Now()
		s.invalidated("", "", "")
		return
	}
	if s.invPending {
		return
	}
	s.invPending = true
	wait := gap - time.Since(s.invLast)
	if wait < 0 {
		wait = 0
	}
	s.invTimer = time.AfterFunc(wait, func() {
		s.invMu.Lock()
		s.invPending = false
		s.invLast = time.Now()
		s.invMu.Unlock()
		s.invalidated("", "", "")
	})
}

// OnChange is host.Config.OnChange: the loaded set changed. Drawings
// are dropped; a mod no longer loaded takes its status row, bar lines
// and panes with it; clients get mods.changed.
func (s *Session) OnChange() {
	h := s.Host()
	if h == nil {
		// Not bound yet: a list told now would name no mod (Bind
		// reports it).
		s.mu.Lock()
		s.unboundChange = true
		s.mu.Unlock()
		return
	}
	loaded := map[string]bool{}
	if h != nil {
		for _, m := range h.Mods() {
			loaded[m.Info().Name] = true
		}
	}
	s.paneMu.Lock()
	s.mu.Lock()
	for _, in := range s.instances {
		in.release()
	}
	s.instances = map[string]*instance{}
	s.allGen++
	var goneStatus []string
	for p := range s.statuses {
		if !loaded[p] {
			goneStatus = append(goneStatus, p)
			delete(s.statuses, p)
		}
	}
	var gonePanes []*pane
	keep := s.panes[:0]
	for _, p := range s.panes {
		if loaded[p.Plugin] {
			keep = append(keep, p)
		} else {
			gonePanes = append(gonePanes, p)
		}
	}
	s.panes = keep
	bar := s.bar[:0]
	for _, t := range s.bar {
		if loaded[t.Plugin] {
			bar = append(bar, t)
		}
	}
	s.bar = bar
	s.mu.Unlock()
	sort.Strings(goneStatus)
	for _, p := range goneStatus {
		s.ephemeral(event.ModsStatus, map[string]any{"plugin": p, "remove": true})
	}
	for _, p := range gonePanes {
		p.closed("", nil)
		s.ephemeral(event.ModsPane, map[string]any{"op": "close", "pane": p.dto()})
	}
	s.paneMu.Unlock()
	s.startResolve()
	l := s.List()
	s.ephemeral(event.ModsChanged, listPayload(l))
	s.invalidated("", "", "")
}

func listPayload(l *dto.ModsList) map[string]any {
	b, _ := jsonMarshal(l)
	var m map[string]any
	_ = jsonUnmarshal(b, &m)
	delete(m, "session_id")
	return m
}

// List is mods.list's answer.
func (s *Session) List() *dto.ModsList {
	out := &dto.ModsList{SessionID: s.ID, Mods: []dto.ModInfo{}, Sites: []dto.ModSite{}, Keys: []dto.ModKey{},
		PromptEvents: []string{}, Statuses: []dto.ModStatus{}, Panes: []dto.ModPane{}, Placed: []dto.ModPlaced{}, Bar: []dto.ModToast{}}
	h := s.Host()
	if h == nil {
		return out
	}
	out.Loaded = true
	// The seated built-in guard is listed first (it is outermost); it
	// is sxh's own code, so it hooks nothing a client draws.
	if h.Guard() != nil {
		out.Mods = append(out.Mods, dto.ModInfo{Name: host.GuardName, Tier: host.TierPrepend.String(), Provenance: host.GuardID,
			State: "loaded", Events: []string{}})
	}
	order := map[string]int{}
	for i, m := range h.Mods() {
		inf := m.Info()
		order[inf.Name] = i
		ev := m.EventsHooked()
		if ev == nil {
			ev = []string{}
		}
		out.Mods = append(out.Mods, dto.ModInfo{Name: inf.Name, Tier: inf.Tier.String(), Provenance: inf.Provenance,
			Version: inf.Version, Root: inf.Root, State: "loaded", Events: ev, Note: h.GuardNote(m)})
	}
	// The plugins whose hooks module is not running.
	for _, x := range h.NotRunning() {
		out.Mods = append(out.Mods, dto.ModInfo{Name: x.Name, Tier: host.TierUser.String(), Provenance: x.Provenance,
			State: "failed", Errors: []string{x.Reason}, Events: []string{}})
	}
	for _, hk := range h.Hooks("ui.render") {
		out.Sites = append(out.Sites, siteOf(hk)...)
	}
	for _, hk := range h.Hooks("ui.key") {
		k := dto.ModKey{Hook: hk.Plugin, Keys: patternStrings(hk.Matcher, "key"), Matcher: hk.Matcher.String()}
		if p, ok := hk.Matcher.Get("plugin"); ok {
			if ps, ok := p.(string); ok {
				k.Plugin = ps
			}
		}
		out.Keys = append(out.Keys, k)
	}
	for _, ev := range []string{"prompt.edit", "prompt.change", "prompt.autocomplete"} {
		if h.Hooked(ev) {
			out.PromptEvents = append(out.PromptEvents, ev)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for p, t := range s.statuses {
		out.Statuses = append(out.Statuses, dto.ModStatus{Plugin: p, Text: t})
	}
	sort.SliceStable(out.Statuses, func(i, j int) bool {
		a, b := out.Statuses[i].Plugin, out.Statuses[j].Plugin
		oa, ia := order[a]
		ob, ib := order[b]
		if ia && ib && oa != ob {
			return oa < ob
		}
		return a < b
	})
	for _, p := range s.panes {
		out.Panes = append(out.Panes, p.dto())
	}
	out.Placed = append(out.Placed, s.placed...)
	out.Bar = append(out.Bar, s.bar...)
	out.Theme = s.theme
	return out
}

// siteOf reads which sites a ui.render hook draws.
func siteOf(hk host.HookInfo) []dto.ModSite {
	comps := patternStrings(hk.Matcher, "component")
	plugin := hk.Plugin
	if hk.Matcher.Has("plugin") {
		ps := patternStrings(hk.Matcher, "plugin")
		if len(ps) == 1 {
			plugin = ps[0]
		} else {
			plugin = "*"
		}
	} else if hk.Event != "ui.render" {
		plugin = "*" // a glob with no matcher hears every plugin's
	}
	var out []dto.ModSite
	for _, c := range comps {
		out = append(out, dto.ModSite{Component: c, Plugin: plugin, Hook: hk.Plugin, Matcher: hk.Matcher.String()})
	}
	return out
}

// patternStrings lists the literal strings a matcher key names; "*"
// when it names none, or names them by a pattern.
func patternStrings(m *host.Matcher, key string) []string {
	v, ok := m.Get(key)
	if !ok {
		return []string{"*"}
	}
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return []string{"*"}
			}
			out = append(out, s)
		}
		if len(out) == 0 {
			return []string{"*"}
		}
		return out
	default:
		return []string{"*"}
	}
}

// pluginOf is the name of the mod making a call.
func pluginOf(c *host.Call) string { return c.Mod.Name }

// isPersonAct reports whether the call answers the person's own input (a
// command, a press, a prompt): a pane it opens is "asked".
func isPersonAct(c *host.Call) bool {
	switch c.Dispatch.Event {
	case "command.run", "ui.press", "ui.input", "ui.select", "prompt.submit", "ui.key":
		return true
	}
	return false
}

func str(v host.Value) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func field(v host.Value, k string) host.Value {
	x, _ := jsrt.Field(v, k)
	return x
}

func trimTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func lower(s string) string { return strings.ToLower(s) }

// setRec is one write a drawing in flight may have read.
type setRec struct {
	gen         uint64
	key, family string
	whole       bool   // a write of the whole family (no id)
	instance    string // a dropped instance
}

const maxSets = 512

// logSet records a write (s.mu held).
func (s *Session) logSet(r setRec) {
	s.gen++
	r.gen = s.gen
	s.sets = append(s.sets, r)
	if len(s.sets) > maxSets {
		s.sets = append(s.sets[:0:0], s.sets[len(s.sets)-maxSets/2:]...)
	}
}

// staleSince reports whether a drawing begun at gen0/all0 that read rd
// (refs) and fam (families) for instance key missed a write (s.mu held).
func (s *Session) staleSince(gen0, all0 uint64, key string, rd, fam map[string]bool) bool {
	if s.allGen != all0 {
		return true
	}
	if s.gen == gen0 {
		return false
	}
	if len(s.sets) == 0 || s.sets[0].gen > gen0+1 {
		return true // the log no longer reaches back: assume the worst
	}
	for _, r := range s.sets {
		if r.gen <= gen0 {
			continue
		}
		if r.instance == key || rd[r.key] || (r.whole && fam[r.family]) {
			return true
		}
	}
	return false
}
