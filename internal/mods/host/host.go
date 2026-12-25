package host

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/modjs"
)

// Source is where a mod was loaded from; it picks the wording of the
// load, reload and failure rows.
type Source int

// Mod sources.
const (
	// SourceInstalled: an installed plugin (marketplace, scope).
	SourceInstalled Source = iota
	// SourcePluginDir: --plugin-dir or CLAUDE_CODE_PLUGIN_DIRS.
	SourcePluginDir
	// SourceDevMods: the session's dev-mods folder.
	SourceDevMods
	// SourceSkillsDir: a skills-folder plugin.
	SourceSkillsDir
	// SourceBuiltin: a mod the binary carries.
	SourceBuiltin
)

// ModSpec is one hooks module to load.
type ModSpec struct {
	Name       string
	Root       string // the plugin folder
	Module     string // the hooks module, absolute
	Tier       Tier
	Provenance string // "<name>@inline"
	Version    string
	Options    Value // register's options (userConfig with defaults)
	Source     Source
	// Parent is the --plugin-dir folder of plugins this one was found in
	// ("" when the folder was the plugin itself): "loaded (new in w2/)".
	Parent string
	// HotReload: the session hot-reloads this mod's folder, so its
	// failure rows are drawn in the transcript (else debug log only).
	HotReload bool
	// InlineCode, when set, is the script the mod loads from in place of
	// a hooks module on disk: a plugin written inline in a test
	// (`test(name, { plugins }, body)`). It evaluates to a Promise of
	// { register }. Nothing is scanned: there is no file.
	InlineCode string
	// prebuilt and prescan, when set, are the hooks module already built
	// and scanned (sxh plugin test loads one copy per test).
	prebuilt *modjs.Bundle
	prescan  *modjs.Report
}

// Config configures a Host.
type Config struct {
	Session SessionInfo
	Sink    Sink
	// Headless: a -p run; load failures go once to stderr.
	Headless bool
	// Hold, when set, is asked before a hooks module loads or reloads:
	// a reason keeps the module out (Claude Code's `gbt`: the hold of a
	// module under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG, HoldPersonal).
	Hold func(ModSpec) string
	// Watchdog unloads a mod whose job runs this long without yielding
	// ("it crashed the hooks worker"); 0 picks 45 s, or three heartbeats
	// of CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS.
	Watchdog time.Duration
	// MemoryLimit is the heap one job of a mod may grow by before the mod
	// is unloaded ("it crashed the hooks worker"); 0 picks
	// DefaultMemoryLimit, <0 turns the guard off.
	MemoryLimit int64
	// StoreDir holds $.store files; "" is <ConfigDir>/plugins/store.
	StoreDir string
	// OnStateSet hears every $.state write (redraw readers).
	OnStateSet func(ref StateRef)
	// OnChange hears the loaded set change (mods.changed).
	OnChange func()
	// Budget and Grace override the hook budget and the .catch grace
	// (tests).
	Budget, Grace time.Duration
	// Guard is the seated built-in guard (guard.go), nil when the
	// session has none.
	Guard *Guard
	// Nouns replaces the registered nouns of $ (sxh plugin test: every
	// call is answered by the test's stubs).
	Nouns []Noun
}

// Host is the mod host of one root session.
type Host struct {
	cfg      Config
	ctx      context.Context
	cancel   context.CancelFunc
	watchdog time.Duration

	budgetOverride, graceOverride time.Duration

	mu      sync.RWMutex
	mods    []*Mod
	seq     int
	chains  map[string][]*hook
	table   *nounTable
	started bool
	start   Value // the session.start input, for mods loaded later

	skipped sync.Map // "<plugin>\x00<event>\x00<kind>" -> shown once until reload
	idle    sync.Map // name -> Idle: the mods that did not load
	stderr  sync.Map // load failures already printed on stderr

	state *stateStore
	store *storeFiles

	sessMu sync.RWMutex // cfg.Session (SetSession)
}

// New makes a host for a session.
func New(cfg Config) *Host {
	h := &Host{cfg: cfg, chains: map[string][]*hook{}}
	h.ctx, h.cancel = context.WithCancel(context.Background())
	h.watchdog = cfg.Watchdog
	if h.watchdog == 0 {
		h.watchdog = 45 * time.Second
		if v := strings.TrimSpace(envx.Get("CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS")); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				h.watchdog = 3 * time.Duration(n) * time.Millisecond
			}
		}
	}
	h.budgetOverride, h.graceOverride = cfg.Budget, cfg.Grace
	h.state = newStateStore()
	dir := cfg.StoreDir
	if dir == "" && cfg.Session.ConfigDir != "" {
		dir = filepath.Join(cfg.Session.ConfigDir, "plugins", "store")
	}
	h.store = newStoreFiles(dir)
	h.table = h.baseTable()
	return h
}

// Session describes the host's session.
func (h *Host) Session() SessionInfo {
	h.sessMu.RLock()
	defer h.sessMu.RUnlock()
	return h.cfg.Session
}

// SetSession moves the host to another session: Claude Code's /clear
// keeps the mods loaded while the session id changes (Registry.Move).
func (h *Host) SetSession(s SessionInfo) {
	h.sessMu.Lock()
	h.cfg.Session = s
	h.sessMu.Unlock()
}

// Close unloads every mod.
func (h *Host) Close() {
	h.mu.Lock()
	mods := h.mods
	h.mods = nil
	h.chains = map[string][]*hook{}
	h.mu.Unlock()
	for _, m := range mods {
		m.stop()
	}
	h.cancel()
}

func (h *Host) debug(text string) {
	if h.cfg.Sink != nil {
		h.cfg.Sink.Debug(text)
	}
}

func (h *Host) notice(m *Mod, text string) {
	if h.cfg.Sink == nil {
		return
	}
	if m.spec.HotReload {
		h.cfg.Sink.Notice(m.info.Name, text)
	}
	h.cfg.Sink.Debug(m.info.Name + ": " + text)
}

// Mods lists the loaded mods in chain order.
func (h *Host) Mods() []*Mod {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return append([]*Mod(nil), h.mods...)
}

// Mod returns a loaded mod by name.
func (h *Host) Mod(name string) *Mod {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, m := range h.mods {
		if m.info.Name == name {
			return m
		}
	}
	return nil
}

func (h *Host) hooksChanged() {
	h.mu.Lock()
	h.chains = map[string][]*hook{}
	h.mu.Unlock()
}

// chain is the ordered hooks that select an event: by tier, then by the
// mods' load order, then in `on` call order.
func (h *Host) chain(event string) []*hook {
	h.mu.RLock()
	c, ok := h.chains[event]
	mods := h.mods
	h.mu.RUnlock()
	if ok {
		return c
	}
	var out []*hook
	for _, m := range mods {
		if m.crashed.Load() {
			continue
		}
		for _, hk := range m.hookList() {
			if hk.pattern.Selects(event) {
				out = append(out, hk)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].mod, out[j].mod
		if a.info.Tier != b.info.Tier {
			return a.info.Tier < b.info.Tier
		}
		if a.seq != b.seq {
			return a.seq < b.seq
		}
		return out[i].index < out[j].index
	})
	h.mu.Lock()
	h.chains[event] = out
	h.mu.Unlock()
	return out
}

// nounEvents lists the events of the nouns mods added (engine.create).
func (h *Host) nounEvents() []string {
	h.mu.RLock()
	t := h.table
	h.mu.RUnlock()
	if t == nil {
		return nil
	}
	return t.providedEvents()
}

// hookFailed reports a skipped hook: one row per plugin, event and kind
// until the mod reloads, and a debug line every time.
func (h *Host) hookFailed(m *Mod, event string, f *failure) {
	if f == nil || f.reason == "abandoned" {
		return
	}
	kind := f.kind
	h.debug(fmt.Sprintf("hook failed: %s: errorKind=%s errorChars=%d (%s; skipped; what is below it ran in its place)", m.info.Name, errorKind(f), len(f.message), event))
	key := m.info.Name + "\x00" + event + "\x00" + kind
	if _, seen := h.skipped.LoadOrStore(key, true); seen {
		return
	}
	h.notice(m, fmt.Sprintf("%s hook skipped: %s", event, f.reason))
}

func errorKind(f *failure) string {
	if f.kind == "timeout" {
		return "timeout"
	}
	r := strings.TrimPrefix(f.reason, "threw ")
	if i := strings.IndexByte(r, ':'); i > 0 && !strings.Contains(r[:i], " ") {
		return r[:i]
	}
	return "Error"
}

// crashed unloads a mod whose job never yielded.
func (h *Host) crashed(m *Mod) {
	if m.memoryRanAway() {
		h.debug(fmt.Sprintf("%s: a runaway plugin in the hooks worker: its heap grew past %d bytes", m.info.Name, h.memLimit()))
	} else {
		h.debug(fmt.Sprintf("%s: a runaway plugin in the hooks worker", m.info.Name))
	}
	h.removeMod(m)
	m.stop()
	if h.cfg.Sink != nil {
		h.cfg.Sink.Notice(m.info.Name, fmt.Sprintf("%s was unloaded: it crashed the hooks worker", m.info.Name))
	}
	h.changed()
}

func (h *Host) removeMod(m *Mod) {
	h.mu.Lock()
	for i, x := range h.mods {
		if x == m {
			h.mods = append(h.mods[:i:i], h.mods[i+1:]...)
			break
		}
	}
	h.chains = map[string][]*hook{}
	h.mu.Unlock()
}

func (h *Host) changed() {
	if h.cfg.OnChange != nil {
		h.cfg.OnChange()
	}
}

// LoadError is a module that did not load, with Claude Code's reason.
type LoadError struct {
	Name   string
	Reason string
	// Guard: the built-in guard left the module out (guard.go).
	Guard bool
}

func (e *LoadError) Error() string { return e.Name + ": hooks module did not load: " + e.Reason }

// prepare builds and starts a mod and runs its register: everything but
// joining the chain.
func (h *Host) prepare(spec ModSpec) (*Mod, error) {
	if spec.Provenance == "" {
		spec.Provenance = spec.Name + "@inline"
	}
	m := &Mod{host: h, spec: spec, info: ModInfo{
		Name: spec.Name, Root: spec.Root, Tier: spec.Tier, Provenance: spec.Provenance, Version: spec.Version,
	}}
	h.mu.Lock()
	h.seq++
	m.seq = h.seq
	m.info.ID = fmt.Sprintf("%s#%d", spec.Provenance, h.seq)
	h.mu.Unlock()
	if spec.InlineCode != "" {
		m.bundle = &modjs.Bundle{Code: spec.InlineCode, Entry: "<inline plugin " + spec.Name + ">"}
	} else if spec.prebuilt != nil {
		m.bundle, m.report = spec.prebuilt, spec.prescan
	} else {
		b, err := modjs.Build(modjs.Options{Root: spec.Root, Entry: spec.Module})
		if err != nil {
			return nil, &LoadError{Name: spec.Name, Reason: err.Error()}
		}
		rep := modjs.ScanFiles(spec.Root, b.Entry, b.Files)
		if len(rep.Issues) > 0 {
			return nil, &LoadError{Name: spec.Name, Reason: rep.Issues[0].String()}
		}
		m.report = rep
		m.bundle = b
	}
	if err := m.start(); err != nil {
		m.stop()
		return nil, &LoadError{Name: spec.Name, Reason: err.Error()}
	}
	// The module runs with the `$` built so far (no added nouns yet);
	// engine.create rebuilds it after register.
	if !m.do(func() { m.buildDollar(h.currentTable()) }) {
		m.stop()
		return nil, &LoadError{Name: spec.Name, Reason: "the hooks worker ended"}
	}
	if err := m.evaluate(); err != nil {
		m.stop()
		return nil, &LoadError{Name: spec.Name, Reason: err.Error()}
	}
	if err := m.runRegister(spec.Options); err != nil {
		m.stop()
		return nil, &LoadError{Name: spec.Name, Reason: err.Error()}
	}
	return m, nil
}

func (h *Host) currentTable() *nounTable {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.table
}

// Load loads hooks modules: each is built, registered, admitted by the
// plugin.register hooks of the set, then $ is folded by engine.create,
// and, when the session has started, session.start runs for it. It
// returns the mods that did not load.
func (h *Host) Load(ctx context.Context, specs []ModSpec) []*LoadError {
	var fails []*LoadError
	var ready []*Mod
	for _, s := range specs {
		if h.Mod(s.Name) != nil {
			fails = append(fails, &LoadError{Name: s.Name, Reason: "another plugin of that name loads first"})
			continue
		}
		if h.guardRefuses(s) {
			fails = append(fails, h.guardLeaveOut(s))
			continue
		}
		if why := h.held(s); why != "" {
			fails = append(fails, &LoadError{Name: s.Name, Reason: why})
			continue
		}
		if why := h.guardHotReload(ctx, s); why != "" {
			fails = append(fails, &LoadError{Name: s.Name, Reason: why})
			continue
		}
		m, err := h.prepare(s)
		if err != nil {
			fails = append(fails, asLoadError(s.Name, err))
			continue
		}
		ready = append(ready, m)
	}
	ready, refused := h.admit(ctx, ready)
	fails = append(fails, refused...)
	h.mu.Lock()
	h.mods = append(h.mods, ready...)
	h.chains = map[string][]*hook{}
	started := h.started
	h.mu.Unlock()
	h.fold(ctx)
	for _, m := range ready {
		h.debug(fmt.Sprintf("hooks module %s loaded (worker, environment %d, tier %s); events: %s", m.info.Provenance, m.seq, m.info.Tier, strings.Join(m.EventsHooked(), ",")))
	}
	if started {
		for _, m := range ready {
			h.startOne(ctx, m)
		}
	}
	for _, m := range ready {
		h.idle.Delete(m.info.Name)
	}
	for _, f := range fails {
		if h.Mod(f.Name) == nil {
			h.idle.Store(f.Name, Idle{Name: f.Name, Provenance: specByName(specs, f.Name).Provenance, Reason: f.Reason})
		}
		if f.Guard {
			continue // the guard's refusal is in the debug log only
		}
		h.loadFailed(specByName(specs, f.Name), f)
	}
	if len(ready) > 0 || len(fails) > 0 {
		h.changed()
	}
	return fails
}

// Idle is a plugin whose hooks module is not running, with the reason
// (/plugin's `mod off` mark and its Errors row).
type Idle struct {
	Name, Provenance, Reason string
}

// NotRunning lists the mods that did not load, by name.
func (h *Host) NotRunning() []Idle {
	var out []Idle
	h.idle.Range(func(_, v any) bool {
		x := v.(Idle)
		if x.Provenance == "" {
			x.Provenance = x.Name + "@inline"
		}
		out = append(out, x)
		return true
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func specByName(specs []ModSpec, name string) ModSpec {
	for _, s := range specs {
		if s.Name == name {
			return s
		}
	}
	return ModSpec{Name: name}
}

func asLoadError(name string, err error) *LoadError {
	var le *LoadError
	if errors.As(err, &le) {
		return le
	}
	return &LoadError{Name: name, Reason: err.Error()}
}

// loadFailed shows a first load's failure.
func (h *Host) loadFailed(spec ModSpec, f *LoadError) {
	text := "hooks module did not load: " + f.Reason
	if h.cfg.Sink == nil {
		return
	}
	h.cfg.Sink.Debug(f.Name + ": " + text)
	if spec.HotReload || spec.Source == SourcePluginDir || spec.Source == SourceDevMods {
		h.cfg.Sink.Notice(f.Name, text)
	}
	if h.cfg.Headless && (spec.Source == SourcePluginDir || spec.Source == SourceDevMods) {
		if _, done := h.stderr.LoadOrStore(f.Name+"\x00"+f.Reason, true); !done {
			h.cfg.Sink.Stderr(f.Name + ": " + text)
		}
	}
}

// admit runs plugin.register for each new mod through the set's chain
// (the new set built, nothing swapped in yet).
func (h *Host) admit(ctx context.Context, ready []*Mod) ([]*Mod, []*LoadError) {
	if len(ready) == 0 {
		return nil, nil
	}
	h.mu.RLock()
	set := append(append([]*Mod(nil), h.mods...), ready...)
	h.mu.RUnlock()
	var hooks []*hook
	for _, m := range set {
		for _, hk := range m.hookList() {
			if hk.pattern.Selects("plugin.register") {
				hooks = append(hooks, hk)
			}
		}
	}
	if len(hooks) == 0 {
		return ready, nil
	}
	var ok []*Mod
	var refused []*LoadError
	for _, m := range ready {
		d := &dispatch{h: h, ev: Event{Name: "plugin.register"}, origin: EngineOrigin}
		d.spec, _ = Spec("plugin.register")
		for _, hk := range orderHooks(hooks) {
			if hk.mod != m {
				d.links = append(d.links, hk)
			}
		}
		d.ev.Core = func(context.Context, Value) (Value, error) { return jsrt.NewObject("allow", true), nil }
		e := jsrt.NewObject("name", m.info.Name, "tier", m.info.Tier.String(), "root", m.info.Root)
		if m.info.Version != "" {
			e.Set("version", m.info.Version)
		}
		e.Set("provenance", m.info.Provenance)
		uses := m.uses()
		e.Set("uses", uses)
		e.Set("provides", jsrt.NewObject())
		e.Set("unread", []any{})
		e.Set("hosts", []any{})
		r, err := d.from(ctx, 0, e)
		if err != nil {
			refused = append(refused, &LoadError{Name: m.info.Name, Reason: err.Error()})
			m.stop()
			continue
		}
		if reason := jsrt.StringField(r, "refuse"); reason != "" {
			refused = append(refused, &LoadError{Name: m.info.Name, Reason: "hooks module left out by a plugin.register hook: " + reason})
			m.stop()
			continue
		}
		if a, _ := jsrt.Field(r, "allow"); a == false {
			refused = append(refused, &LoadError{Name: m.info.Name, Reason: "hooks module left out by a plugin.register hook"})
			m.stop()
			continue
		}
		ok = append(ok, m)
	}
	return ok, refused
}

func orderHooks(hs []*hook) []*hook {
	out := append([]*hook(nil), hs...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].mod, out[j].mod
		if a.info.Tier != b.info.Tier {
			return a.info.Tier < b.info.Tier
		}
		if a.seq != b.seq {
			return a.seq < b.seq
		}
		return out[i].index < out[j].index
	})
	return out
}

// Start raises session.start ({cwd, surface, isInteractive}) for every
// loaded mod; mods loaded later get theirs at load.
func (h *Host) Start(ctx context.Context) error {
	h.mu.Lock()
	h.started = true
	mods := append([]*Mod(nil), h.mods...)
	h.mu.Unlock()
	for _, m := range mods {
		h.startOne(ctx, m)
	}
	return nil
}

func (h *Host) startInput() *jsrt.Object {
	s := h.Session()
	surface := s.Surface
	e := jsrt.NewObject("cwd", s.Cwd)
	if surface != "" {
		e.Set("surface", surface)
	} else {
		e.Set("surface", "terminal")
	}
	e.Set("isInteractive", s.IsInteractive)
	return e
}

// startOne runs session.start through one mod's hooks alone (each mod's
// start is its own; a reload re-runs only its own).
func (h *Host) startOne(ctx context.Context, m *Mod) {
	d := &dispatch{h: h, ev: Event{Name: "session.start"}, origin: EngineOrigin}
	d.spec, _ = Spec("session.start")
	for _, hk := range m.hookList() {
		if hk.pattern.Selects("session.start") {
			d.links = append(d.links, hk)
		}
	}
	if len(d.links) == 0 {
		return
	}
	cwd := h.Session().Cwd
	d.ev.Core = func(context.Context, Value) (Value, error) { return jsrt.NewObject("cwd", cwd), nil }
	_, _ = d.from(ctx, 0, h.startInput())
}

// End raises session.end ({reason, sessionId, resume}) under its one
// wall-clock bound.
func (h *Host) End(ctx context.Context, reason string) {
	id := h.Session().ID
	e := jsrt.NewObject("reason", reason, "sessionId", id, "resume", false)
	_, _ = h.Dispatch(ctx, Event{Name: "session.end", Input: e, Core: func(context.Context, Value) (Value, error) {
		return jsrt.NewObject("sessionId", id), nil
	}})
}

// Unload removes a mod (turned off or uninstalled): it hears session.end
// with reason "unload" first.
func (h *Host) Unload(ctx context.Context, name string) bool {
	m := h.Mod(name)
	if m == nil {
		if _, was := h.idle.LoadAndDelete(name); was {
			h.changed()
		}
		return false
	}
	d := &dispatch{h: h, ev: Event{Name: "session.end"}, origin: EngineOrigin}
	d.spec, _ = Spec("session.end")
	for _, hk := range m.hookList() {
		if hk.pattern.Selects("session.end") {
			d.links = append(d.links, hk)
		}
	}
	if len(d.links) > 0 {
		cctx, cancel := context.WithTimeout(ctx, SessionEndBound)
		_, _ = d.from(cctx, 0, jsrt.NewObject("reason", "unload", "sessionId", h.Session().ID, "resume", false))
		cancel()
	}
	h.removeMod(m)
	m.stop()
	h.forget(name)
	h.fold(ctx)
	h.changed()
	return true
}

// forget clears the once-per-reload rows of a mod.
func (h *Host) forget(name string) {
	h.skipped.Range(func(k, _ any) bool {
		if strings.HasPrefix(k.(string), name+"\x00") {
			h.skipped.Delete(k)
		}
		return true
	})
}

// Reload replaces a mod by a fresh copy of its files. A copy that does
// not load leaves the previous version loaded. It reports whether the
// new copy loaded.
func (h *Host) Reload(ctx context.Context, spec ModSpec) bool {
	old := h.Mod(spec.Name)
	if h.guardRefuses(spec) {
		le := h.guardLeaveOut(spec)
		if old == nil {
			h.idle.Store(spec.Name, Idle{Name: spec.Name, Provenance: spec.Provenance, Reason: le.Reason})
		}
		return false
	}
	if why := h.held(spec); why != "" {
		// A held module does not come back; a copy loaded before the
		// hold stays as it is.
		if old == nil {
			h.idle.Store(spec.Name, Idle{Name: spec.Name, Provenance: spec.Provenance, Reason: why})
		}
		return false
	}
	var m *Mod
	var err error
	if why := h.guardHotReload(ctx, spec); why != "" {
		err = &LoadError{Name: spec.Name, Reason: why}
	} else {
		m, err = h.prepare(spec)
	}
	if err == nil {
		var refused []*LoadError
		var ok []*Mod
		ok, refused = h.admit(ctx, []*Mod{m})
		if len(refused) > 0 {
			err = refused[0]
		} else {
			m = ok[0]
		}
	}
	if err != nil {
		le := asLoadError(spec.Name, err)
		if old == nil {
			h.idle.Store(spec.Name, Idle{Name: spec.Name, Provenance: spec.Provenance, Reason: le.Reason})
		}
		h.reloadFailed(spec, old, le)
		return false
	}
	h.idle.Delete(spec.Name)
	h.mu.Lock()
	replaced := false
	for i, x := range h.mods {
		if x == old {
			m.seq = old.seq
			h.mods[i] = m
			replaced = true
			break
		}
	}
	if !replaced {
		h.mods = append(h.mods, m)
	}
	h.chains = map[string][]*hook{}
	started := h.started
	h.mu.Unlock()
	if old != nil {
		old.stop()
	}
	h.forget(spec.Name)
	h.fold(ctx)
	h.reloaded(spec, m, old != nil)
	if started {
		h.startOne(ctx, m)
	}
	h.changed()
	return true
}

// reloaded logs the line for a copy that loaded (debug log only).
func (h *Host) reloaded(spec ModSpec, m *Mod, had bool) {
	var text string
	switch {
	case spec.Source == SourceDevMods && had:
		text = "This mod reloaded after a change to its files."
	case spec.Source == SourceDevMods:
		text = "This mod is now loaded."
	case had:
		ev := m.EventsHooked()
		text = fmt.Sprintf("reloaded (%d %s: %s)", len(ev), plural(len(ev), "hook", "hooks"), strings.Join(ev, ", "))
	case spec.Parent != "":
		text = fmt.Sprintf("loaded (new in %s/)", filepath.Base(spec.Parent))
	default:
		text = "loaded"
	}
	h.debug(fmt.Sprintf("hooks module %s loaded (worker, environment %d, tier %s); events: %s", m.info.Provenance, m.seq, m.info.Tier, strings.Join(m.EventsHooked(), ",")))
	// Claude Code 2.1.347 keeps routine lines (loads, reloads) out of the
	// transcript; failures still show (reloadFailed, loadFailed, Drop).
	h.debug(spec.Name + ": " + text)
}

// reloadFailed shows the row for a copy that did not load.
func (h *Host) reloadFailed(spec ModSpec, old *Mod, le *LoadError) {
	reason := le.Reason
	var text string
	switch {
	case spec.Source == SourceDevMods && old != nil:
		var rt *errRegisterThrew
		if strings.HasPrefix(reason, "register threw") || errors.As(error(le), &rt) {
			text = "This mod's change didn't load, so the earlier version is still running: register threw."
		} else {
			text = "This mod's change didn't load, so the earlier version is still running: " + strings.TrimSuffix(reason, ".") + "."
		}
	case spec.Source == SourceDevMods:
		text = "This mod didn't load: " + strings.TrimSuffix(reason, ".") + "."
	case old != nil:
		text = "reload failed, the previous version stays loaded: " + reason
	default:
		text = "hooks module did not load: " + reason
	}
	if h.cfg.Sink != nil {
		h.cfg.Sink.Debug(spec.Name + ": " + text)
		if spec.HotReload || spec.Source == SourceDevMods || spec.Source == SourcePluginDir {
			h.cfg.Sink.Notice(spec.Name, text)
		}
	}
}

// Drop unloads a mod whose files no longer load, after a full reload
// ("; the version loaded before is unloaded").
func (h *Host) Drop(spec ModSpec, reason string) {
	m := h.Mod(spec.Name)
	if m == nil {
		return
	}
	h.removeMod(m)
	m.stop()
	h.forget(spec.Name)
	text := "hooks module did not load: " + reason + "; the version loaded before is unloaded"
	if spec.Source == SourceDevMods {
		text = "This mod didn't load, and the earlier version is no longer running: " + strings.TrimSuffix(reason, ".") + "."
	}
	if h.cfg.Sink != nil {
		h.cfg.Sink.Debug(spec.Name + ": " + text)
		h.cfg.Sink.Notice(spec.Name, text)
	}
	h.changed()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
