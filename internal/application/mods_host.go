package application

// The daemon wiring of mods (Claude Code's hooks modules; docs/mods/):
// one mod host per root session (internal/mods/host), opened on first
// use with the session's plugin sources, session.start awaited before
// the first prompt, session.end when the session ends, the file
// watchers held while a turn runs, and the transcript rows the host
// words. Child sessions (subagents) raise their events into their
// root's host, with agentId set to the child's session id (sxh-plan
// §6.1 decision 9).

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// ModsModuleName is the application module of the mods wiring.
const ModsModuleName = "mods"

// MetaModsHotReload is the session metadata key that keeps the answer
// about the mods Claude writes: "on" (they load and reload), "off"
// (Not now: nothing new loads until the session next starts).
const MetaModsHotReload = "mods_hot_reload"

// MetaModsHotReloadConfirmed keeps a "Turn them on" given to the
// organization's question (forceHotReloadPrompt), as Claude Code's guard
// stores hot-reload-yes:<session>; "Not now" is kept for the running
// session only.
const MetaModsHotReloadConfirmed = "mods_hot_reload_confirmed"

func init() {
	RegisterModule(ModsModuleName, func() Module { return &modsModule{} })
}

// modsModule holds the open mod hosts of this daemon's root sessions.
type modsModule struct {
	s *Services

	mu     sync.Mutex
	roots  map[string]*modRoot
	closed bool

	obsMu    sync.RWMutex
	onChange []func(sessionID string)
	onState  []func(sessionID string, ref host.StateRef)
}

// modRoot is one root session's mods: its host, its watchers and the
// state of the turns running in its tree.
type modRoot struct {
	m        *modsModule
	idMu     sync.RWMutex
	id       string // the root session (sid; /clear moves it, moveTo)
	ready    chan struct{}
	h        *host.Host
	ui       ModsUI // area 4's UI record: notices, panes, questions
	headless bool
	userDir  string
	devDir   string

	mu sync.Mutex
	// specs are the specs the host was opened with, by name (dev-mods
	// and plugin-dir discoveries join as they load).
	specs map[string]host.ModSpec
	w     *host.Watcher // --plugin-dir folders
	dev   *devWatcher   // the dev-mods folder
	// hot is the session's answer about the mods Claude writes ("",
	// "on", "off"); asking is set while the question is open.
	hot string
	// offNote waits for the typed plugin-authoring skill's first request
	// (hotReloadNotice).
	offNote string
	asking  bool
	// forceYes and forceAnswer are the answer to the organization's
	// question (forceHotReloadPrompt): stored yes, and this run's answer.
	forceYes    bool
	forceAnswer string
	// askForce asks it (tests replace it).
	askForce func(ctx context.Context) (string, error)
	// ctx ends when the mods close (hostCtx).
	ctx    context.Context
	cancel context.CancelFunc
	// lastModel and lastSystem are what the main loop last sent
	// ($.prompt.compose, $.model.fork).
	lastModel, lastSystem string
	// contextIn and contextOut keep prompt.context's last answer.
	contextIn, contextOut string
	// pendingNote is the notice turn's text when mods turned on while a
	// turn ran: it loads and starts when the turn ends.
	pendingNote string
	// running counts the turns running in the session's tree: the
	// watchers hold their reloads while it is above zero.
	running int
	// turns are the running turns by id (turn.start .. turn.complete).
	turns map[string]*modTurn
}

// curUI is the session's UI record (/clear replaces it, moveTo).
func (r *modRoot) curUI() ModsUI {
	r.idMu.RLock()
	defer r.idMu.RUnlock()
	return r.ui
}

// rootSink sends the host's rows to the root's current UI record.
type rootSink struct{ r *modRoot }

func (k rootSink) Notice(plugin, text string) { k.r.curUI().Sink().Notice(plugin, text) }
func (k rootSink) Debug(text string)          { k.r.curUI().Sink().Debug(text) }
func (k rootSink) Stderr(text string)         { k.r.curUI().Sink().Stderr(text) }

// sid is the root session's id.
func (r *modRoot) sid() string {
	r.idMu.RLock()
	defer r.idMu.RUnlock()
	return r.id
}

func (*modsModule) Name() string                  { return ModsModuleName }
func (*modsModule) Recover(context.Context) error { return nil }

func (m *modsModule) Init(s *Services) error {
	m.s = s
	m.roots = map[string]*modRoot{}
	s.OnEvent(event.SessionArchived, m.onArchived)
	s.RegisterToolProvider(m.scanProvider)             // plugin-authoring's secret scan (mods_scan.go)
	s.RegisterSessionAgentProvider(m.registeredAgents) // $.agent.register (mods_more.go)
	// The rows $.ui.place put at the transcript's end go with the
	// transcript they were placed in.
	s.OnEvent(event.SessionRewound, m.resetPlaced)
	s.OnEvent(event.SessionCompacted, m.resetPlaced)
	m.subscribeState()
	s.AddHooks(m.loopHooks())
	s.RegisterTurnStartHook(m.turnStartContext)
	return nil
}

// Close ends every open host: the daemon stops (Claude Code's "other").
func (m *modsModule) Close(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	roots := m.roots
	m.roots = map[string]*modRoot{}
	m.mu.Unlock()
	for _, r := range roots {
		r.close(ctx, "other")
	}
	return nil
}

func (s *Services) modsMod() *modsModule {
	m, _ := s.Module(ModsModuleName).(*modsModule)
	return m
}

// OnModsChange registers a function told when a session's loaded mods
// change (area 4 publishes mods.changed from it). It also hears a host
// that opened.
func (s *Services) OnModsChange(fn func(sessionID string)) {
	if m := s.modsMod(); m != nil && fn != nil {
		m.obsMu.Lock()
		m.onChange = append(m.onChange, fn)
		m.obsMu.Unlock()
	}
}

// OnModsStateSet registers a function told of every $.state write of a
// session's mods (area 4 invalidates the drawings that read it).
func (s *Services) OnModsStateSet(fn func(sessionID string, ref host.StateRef)) {
	if m := s.modsMod(); m != nil && fn != nil {
		m.obsMu.Lock()
		m.onState = append(m.onState, fn)
		m.obsMu.Unlock()
	}
}

// ModHost returns the mod host of a session's tree (its root's), opening
// it on first use: the hooks modules load and session.start runs before
// it returns. agentID is the session's id when it is a child session (a
// subagent), "" for the root. A nil host means mods do not run for the
// session (the module is off, or the session is gone).
func (s *Services) ModHost(ctx context.Context, sessionID string) (h *host.Host, agentID string) {
	r, agentID := s.modRoot(ctx, sessionID, true)
	if r == nil {
		return nil, ""
	}
	return r.h, agentID
}

// ModHostIfOpen is ModHost without opening: nil when the tree's host is
// not open yet (an event no mod could hear).
func (s *Services) ModHostIfOpen(ctx context.Context, sessionID string) (h *host.Host, agentID string) {
	r, agentID := s.modRoot(ctx, sessionID, false)
	if r == nil {
		return nil, ""
	}
	return r.h, agentID
}

// modRoot finds (and with open, opens) the mods of a session's tree.
func (s *Services) modRoot(ctx context.Context, sessionID string, open bool) (*modRoot, string) {
	m := s.modsMod()
	if m == nil || sessionID == "" {
		return nil, ""
	}
	rootID := s.modsRootOf(ctx, sessionID)
	if rootID == "" {
		return nil, ""
	}
	agentID := ""
	if rootID != sessionID {
		agentID = sessionID
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ""
	}
	r := m.roots[rootID]
	if r == nil {
		if !open {
			m.mu.Unlock()
			return nil, ""
		}
		r = &modRoot{m: m, id: rootID, ready: make(chan struct{}), specs: map[string]host.ModSpec{}, turns: map[string]*modTurn{}}
		m.roots[rootID] = r
		m.mu.Unlock()
		r.open(context.WithoutCancel(ctx))
		return r, agentID
	}
	m.mu.Unlock()
	if !open {
		select {
		case <-r.ready:
			return r, agentID
		default:
			return nil, ""
		}
	}
	select {
	case <-r.ready:
	case <-ctx.Done():
		return nil, ""
	}
	if r.h == nil {
		return nil, ""
	}
	return r, agentID
}

// modsRootOf is the root of a session's tree (a subagent's top-level
// ancestor); "" when the session does not exist.
func (s *Services) modsRootOf(ctx context.Context, sessionID string) string {
	id := sessionID
	for depth := 0; depth < 32; depth++ {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), id)
		if err != nil {
			if depth == 0 {
				return ""
			}
			return id
		}
		if sess.ParentSessionID == "" || sess.Kind != session.KindSubagent {
			return sess.ID
		}
		id = sess.ParentSessionID
	}
	return id
}

// modsUserDir is the config home the mods read and write under
// (<dir>/dev-mods, <dir>/plugins/store): the extensions' user folder.
func (s *Services) modsUserDir() string {
	if ext, ok := s.Module("extensions").(interface{ UserDir() string }); ok {
		return ext.UserDir()
	}
	if c := s.cfg; c != nil && c.Extensions.UserDir != "" {
		return c.Extensions.UserDir
	}
	if d := os.Getenv("SXH_EXTENSIONS_USER_DIR"); d != "" && filepath.IsAbs(d) {
		return d
	}
	if testing.Testing() {
		return ""
	}
	return sxhhome.Dir()
}

// sources lists where the session's hooks modules come from now.
func (r *modRoot) sources(ctx context.Context, sess *session.Session) host.Sources {
	s := r.m.s
	src := host.Sources{ConfigDir: r.userDir, SessionID: r.sid(), Interactive: !r.headless}
	safe := s.ReducedMode(ctx, r.sid()) != ""
	if s.cfg != nil && s.cfg.Extensions.Disabled {
		safe = true
	}
	if ext, ok := s.Module("extensions").(interface {
		ModPlugins(ctx context.Context, sessionID string) (installed, skillsDirs []*plugins.Plugin, off bool)
	}); ok {
		installed, skills, off := ext.ModPlugins(ctx, r.sid())
		src.Installed, src.SkillsDirs = installed, skills
		safe = safe || off
	}
	src.Safe = safe
	src.PluginDirs = append(splitLines(sess.Config["plugin_dirs"]), splitLines(sess.Config["plugin_dirs_no_mcp"])...)
	if snap := s.sessionSettings(ctx, r.sid(), sess.WorkspacePath); snap != nil {
		managed := func(sc settings.Scope) bool { return sc == settings.ScopeManaged }
		src.Prepend, _ = snap.StringsFrom("prependPlugins", managed)
		src.Append, _ = snap.StringsFrom("appendPlugins", managed)
		src.Options = pluginOptions(snap)
		if !s.restrictPersonal(ctx, sess) {
			// Claude Code drops CLAUDE_CODE_PLUGIN_DIRS of the user
			// settings' env under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG.
			src.PluginDirs = append(src.PluginDirs, settingsPluginDirs(snap)...)
		}
	}
	return src
}

// ModsReload re-reads the installed plugins of a session's open mod
// host, as Claude Code's /reload-plugins does: the hooks module of a
// plugin switched off or uninstalled is unloaded (it hears session.end
// with reason "unload"), one switched on or installed is loaded, and
// one whose files moved (a new version) is replaced. --plugin-dir and
// dev-mods folders have their own watchers. A session whose host is not
// open reads its plugins when it opens.
func (s *Services) ModsReload(ctx context.Context, sessionID string) {
	r, _ := s.modRoot(ctx, sessionID, false)
	if r == nil || r.h == nil {
		return
	}
	sess, err := s.SessionGet(ctx, r.sid())
	if err != nil {
		return
	}
	specs, _ := host.Collect(r.sources(ctx, sess))
	installed := func(sp host.ModSpec) bool {
		return sp.Source == host.SourceInstalled || sp.Source == host.SourceSkillsDir
	}
	now := map[string]host.ModSpec{}
	for _, sp := range specs {
		if installed(sp) {
			now[sp.Name] = sp
		}
	}
	r.mu.Lock()
	var gone []string
	var added, moved []host.ModSpec
	for name, old := range r.specs {
		if !installed(old) {
			continue
		}
		sp, ok := now[name]
		switch {
		case !ok:
			gone = append(gone, name)
			delete(r.specs, name)
		case sp.Root != old.Root || sp.Module != old.Module || sp.Version != old.Version:
			moved = append(moved, sp)
			r.specs[name] = sp
		}
	}
	for name, sp := range now {
		if _, ok := r.specs[name]; !ok {
			added = append(added, sp)
			r.specs[name] = sp
		}
	}
	r.mu.Unlock()
	sort.Strings(gone)
	sort.Slice(added, func(i, j int) bool { return added[i].Name < added[j].Name })
	for _, name := range gone {
		r.h.Unload(ctx, name)
	}
	for _, sp := range moved {
		r.h.Reload(ctx, sp)
	}
	if len(added) > 0 {
		r.h.Load(ctx, added)
	}
	if len(gone)+len(moved)+len(added) > 0 {
		r.watch()
		r.m.changed(r.sid())
	}
}

// open loads the root session's hooks modules and runs session.start.
func (r *modRoot) open(ctx context.Context) {
	defer close(r.ready)
	s := r.m.s
	sess, err := s.SessionGet(ctx, r.sid())
	if err != nil {
		return
	}
	r.headless = sess.Config[ConfigEntrypoint] == EntrypointHeadless
	r.userDir = s.modsUserDir()
	r.devDir = plugins.DevModsDir(r.userDir, r.sid())
	r.hot = sess.Metadata[MetaModsHotReload]

	src := r.sources(ctx, sess)
	specs, probs := host.Collect(src)
	sink := &modsSink{s: s, root: r, headless: r.headless}
	guard, guardLine := modsGuard(s.sessionSettings(ctx, r.sid(), sess.WorkspacePath), sess.Config[ConfigManagedSettings])
	sink.Debug(guardLine)
	if guard != nil && guard.ForceHotReloadPrompt {
		r.forceYes = sess.Metadata[MetaModsHotReloadConfirmed] == "yes"
		guard.ConfirmHotReload = r.confirmHotReload
	}
	ui := s.newModsUI(r.sid(), sink)
	ui.SetAsk(func(ctx context.Context, e host.Value) (host.Value, error) { return s.modsAsk(ctx, r.sid(), e) })
	r.idMu.Lock()
	r.ui = ui
	r.idMu.Unlock()
	cfg := host.Config{
		Session: host.SessionInfo{
			ID: r.sid(), Cwd: sess.WorkspacePath, IsInteractive: !r.headless, ConfigDir: r.userDir,
		},
		Sink:     rootSink{r},
		Headless: r.headless,
		Guard:    guard,
		Hold:     s.modsHold(r.sid()),
		OnChange: func() { r.curUI().OnChange(); r.m.changed(r.sid()); r.m.s.BumpPromptState() },
		OnStateSet: func(ref host.StateRef) {
			r.curUI().OnStateSet(ref)
			r.m.stateSet(r.sid(), ref)
		},
	}
	if !r.headless {
		cfg.Session.Surface = "terminal"
	}
	h, _ := host.Sessions.Open(ctx, r.sid(), cfg, specs)
	r.h = h
	ui.Bind(h)
	for _, p := range probs {
		sink.problem(ui, p, src.PluginDirs, r.devDir)
	}
	r.mu.Lock()
	for _, sp := range specs {
		r.specs[sp.Name] = sp
	}
	r.mu.Unlock()
	_ = h.Start(ctx)
	r.watch()
	r.m.changed(r.sid())
}

// guardOptionsOf reads the guard's two options from a settings tree's
// pluginConfigs["cc-plugin-sec-default@builtin"].options.
func guardOptionsOf(pluginConfigs any) (managedOnly, overrideDeny bool) {
	if raw, ok := pluginConfigs.(json.RawMessage); ok {
		var v any
		if json.Unmarshal(raw, &v) != nil {
			return false, false
		}
		pluginConfigs = v
	}
	all, _ := pluginConfigs.(map[string]any)
	entry, _ := all[host.GuardID].(map[string]any)
	opts, _ := entry["options"].(map[string]any)
	managedOnly, _ = opts["allowManagedModsOnly"].(bool)
	overrideDeny, _ = opts["allowModsToOverrideDenyRules"].(bool)
	return managedOnly, overrideDeny
}

// managedMCPFile reports whether the machine has a managed MCP server
// file. A test reads only the folder CLAUDE_CODE_MANAGED_SETTINGS_PATH
// names, never the machine's.
func managedMCPFile() bool {
	dir := ""
	if _, d, ok := config.ManagedSettingsOverride(); ok {
		dir = d
	} else if !testing.Testing() {
		dir = mcp.ManagedDir()
	}
	if dir == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, mcp.ManagedFileName))
	return err == nil && st.Mode().IsRegular()
}

// modsGuard decides whether the built-in guard
// (cc-plugin-sec-default@builtin) is seated for a session, as Claude
// Code 2.1.346 does, and returns it with the debug line that says why.
//
// It is seated outermost on a machine with managed settings or a
// managed MCP server file (a Team or Enterprise login also seats it in
// Claude Code; sxh has no such login), unless managed prependPlugins is
// set: then the organization lists it there or not. An embedding app
// also seats it by switching allowManagedModsOnly on in
// --managed-settings (Claude Code 2.1.328); other inline managed
// settings do not seat it. Its options come from managed settings only.
func modsGuard(snap *settings.Snapshot, inline string) (*host.Guard, string) {
	g := &host.Guard{}
	hasManaged := false
	var prepend []string
	prependSet := false
	if snap != nil {
		// The administrator's files, highest first; the inline layer of
		// --managed-settings is not one of them.
		var onlySet, overSet, forceSet bool
		for _, f := range snap.Files {
			if f.File == nil || f.Scope != settings.ScopeManaged || !f.Exists || !f.Loaded || f.Path == settings.ParentPath {
				continue
			}
			hasManaged = true
			all, _ := f.Tree["pluginConfigs"].(map[string]any)
			entry, _ := all[host.GuardID].(map[string]any)
			opts, _ := entry["options"].(map[string]any)
			if v, ok := opts["allowManagedModsOnly"].(bool); ok && !onlySet {
				g.ManagedOnly, onlySet = v, true
			}
			if v, ok := opts["allowModsToOverrideDenyRules"].(bool); ok && !overSet {
				g.OverrideDeny, overSet = v, true
			}
			// Claude Code: on for any value but false.
			if v, ok := opts["forceHotReloadPrompt"]; ok && v != nil && !forceSet {
				g.ForceHotReloadPrompt, forceSet = v != false, true
			}
		}
		prepend, prependSet = snap.StringsFrom("prependPlugins", func(sc settings.Scope) bool { return sc == settings.ScopeManaged })
	}
	// --managed-settings: the embedding app's switch. An admin's own
	// managed settings still win.
	embedded := false
	if inline != "" && !g.ManagedOnly {
		var tree map[string]any
		if json.Unmarshal([]byte(inline), &tree) == nil {
			if on, _ := guardOptionsOf(tree["pluginConfigs"]); on {
				g.ManagedOnly, embedded = true, true
			}
		}
	}
	id := host.GuardID
	switch {
	case hasManaged && prependSet && len(prepend) > 0:
		for i, p := range prepend {
			if p == id || p == "sec-default@builtin" {
				g.Why = "seated by managed prependPlugins at position " + strconv.Itoa(i)
				return g, id + " " + g.Why
			}
		}
		return nil, id + " not seated: managed prependPlugins does not list it"
	case hasManaged || embedded:
		g.Why = "seated outermost: this machine has managed settings"
	case managedMCPFile():
		g.Why = "seated outermost: this machine has a managed MCP server file"
	default:
		return nil, id + " not seated: no managed settings and not a Team or Enterprise organization (none)"
	}
	return g, id + " " + g.Why
}

// watch (re)starts the --plugin-dir watcher and the dev-mods watcher.
func (r *modRoot) watch() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.w != nil {
		r.w.Close()
		r.w = nil
	}
	var hot []host.ModSpec
	folders := map[string]func() []host.ModSpec{}
	for _, sp := range r.specs {
		if sp.HotReload && sp.Source != host.SourceDevMods {
			hot = append(hot, sp)
		}
		if sp.Source == host.SourcePluginDir && sp.HotReload && sp.Parent != "" && !plugins.IsPluginFolder(sp.Parent) {
			dir := sp.Parent
			folders[dir] = func() []host.ModSpec { return r.discoverPluginDir(dir) }
		}
	}
	if len(hot) > 0 || len(folders) > 0 {
		if w, err := r.h.Watch(hot, folders); err == nil {
			r.w = w
			if r.running > 0 {
				w.Hold()
			}
		}
	}
	if r.dev == nil && r.devDir != "" {
		if st, err := os.Stat(r.devDir); err == nil && st.IsDir() {
			r.dev = newDevWatcher(r)
		}
	}
}

// discoverPluginDir lists the mods of a folder of plugins given with
// --plugin-dir, for the watcher's new-folder loads.
func (r *modRoot) discoverPluginDir(dir string) []host.ModSpec {
	list, _ := plugins.PluginDirPlugins(dir, "session")
	refs, _ := plugins.ModuleRefs(list, plugins.ModulePluginDir, true)
	var out []host.ModSpec
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ref := range refs {
		sp := host.SpecFrom(ref, "user")
		if old, ok := r.specs[sp.Name]; ok {
			sp.Tier = old.Tier
		} else {
			r.specs[sp.Name] = sp
		}
		out = append(out, sp)
	}
	return out
}

// close ends the host: session.end with the reason, then gone.
func (r *modRoot) close(ctx context.Context, reason string) {
	<-r.ready
	r.mu.Lock()
	if r.cancel != nil {
		r.cancel()
	}
	if r.w != nil {
		r.w.Close()
		r.w = nil
	}
	if r.dev != nil {
		r.dev.close()
		r.dev = nil
	}
	r.mu.Unlock()
	if r.h != nil {
		host.Sessions.Close(ctx, r.sid(), reason)
	}
	dropRegistered(r.sid())
	if r.curUI() != nil {
		r.curUI().Close()
	}
}

// resetPlaced drops the rows $.ui.place put at the end of a transcript
// that was rewound or compacted.
func (m *modsModule) resetPlaced(_ context.Context, env events.Envelope) {
	m.mu.Lock()
	r := m.roots[env.SessionID]
	m.mu.Unlock()
	if r == nil {
		return
	}
	select {
	case <-r.ready:
	default:
		return
	}
	if r.curUI() != nil {
		r.curUI().ResetPlaced()
	}
}

// onArchived ends the host of an archived root session (session.end
// with session.archive's reason, after its SessionEnd settings hooks).
func (m *modsModule) onArchived(ctx context.Context, env events.Envelope) {
	m.mu.Lock()
	r := m.roots[env.SessionID]
	delete(m.roots, env.SessionID)
	m.mu.Unlock()
	if r == nil {
		return
	}
	var p struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(env.Payload, &p)
	if p.Reason == "" {
		p.Reason = "other"
	}
	r.close(ctx, p.Reason)
}

func (m *modsModule) changed(sessionID string) {
	m.obsMu.RLock()
	fns := append([]func(string){}, m.onChange...)
	m.obsMu.RUnlock()
	for _, fn := range fns {
		fn(sessionID)
	}
}

func (m *modsModule) stateSet(sessionID string, ref host.StateRef) {
	m.obsMu.RLock()
	fns := append([]func(string, host.StateRef){}, m.onState...)
	m.obsMu.RUnlock()
	for _, fn := range fns {
		fn(sessionID, ref)
	}
}

// pluginOptions reads settings pluginConfigs[<id>].options by plugin
// name (Collect's Options).
func pluginOptions(snap *settings.Snapshot) map[string]map[string]any {
	v, ok := snap.Lookup("pluginConfigs")
	if !ok {
		return nil
	}
	all, _ := v.(map[string]any)
	out := map[string]map[string]any{}
	for id, c := range all {
		cm, _ := c.(map[string]any)
		opts, _ := cm["options"].(map[string]any)
		if opts == nil {
			continue
		}
		name := id
		if i := strings.IndexByte(id, '@'); i > 0 {
			name = id[:i]
		}
		out[name] = opts
	}
	return out
}

// settingsPluginDirs is CLAUDE_CODE_PLUGIN_DIRS (SXH_PLUGIN_DIRS) from
// the env of the user's settings (the launcher passes the process
// environment's as plugin_dirs).
func settingsPluginDirs(snap *settings.Snapshot) []string {
	env := map[string]string{}
	for _, l := range snap.EnvLayers() {
		if l.Label != string(settings.ScopeUser) {
			continue
		}
		for k, v := range l.Values {
			env[k] = v
		}
	}
	if len(env) == 0 {
		return nil
	}
	v, ok := envx.Aliased(envx.Map(env))("CLAUDE_CODE_PLUGIN_DIRS")
	if !ok {
		return nil
	}
	var out []string
	for _, d := range filepath.SplitList(v) {
		if d = strings.TrimSpace(d); d == "" {
			continue
		}
		if d == "~" || strings.HasPrefix(d, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				d = filepath.Join(home, strings.TrimPrefix(d, "~"))
			}
		}
		if filepath.IsAbs(d) {
			out = append(out, filepath.Clean(d))
		}
	}
	return out
}

func splitLines(v string) []string {
	var out []string
	for _, l := range strings.Split(v, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// modsSink carries the lines area 4's render session does not: the
// debug log, and a -p run's one-time load failure (a system item with
// stderr true, which the print client writes on stderr).
type modsSink struct {
	s        *Services
	root     *modRoot
	headless bool
}

// SubtypeModNotice marks the system item of a -p run's mod load failure
// (content {text, level: glyph_notice, subtype, plugin, stderr: true}).
const SubtypeModNotice = "mod_notice"

func (k *modsSink) row(plugin, text string) { k.appendRow(plugin, text, true) }

// notice is a transcript row of a daemon with no ModsUI registered.
func (k *modsSink) notice(plugin, text string) {
	if k.headless {
		k.Debug(plugin + ": " + text)
		return
	}
	k.appendRow(plugin, text, false)
}

func (k *modsSink) appendRow(plugin, text string, stderr bool) {
	content := map[string]any{
		"text": plugin + ": " + text, "level": "glyph_notice", "subtype": SubtypeModNotice, "plugin": plugin,
	}
	if stderr {
		content["stderr"] = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := k.s.AppendHookRow(ctx, k.root.sid(), "", content); err != nil {
		k.s.log.Warn("mods: transcript row", "session", k.root.sid(), "err", err)
	}
}

func (k *modsSink) Debug(text string) { k.s.log.Debug("mods: " + text) }

func (k *modsSink) Stderr(text string) {
	plugin, rest := text, ""
	if i := strings.Index(text, ": "); i > 0 {
		plugin, rest = text[:i], text[i+2:]
	}
	k.row(plugin, rest)
}

// problem shows a module Collect left out: a hot-reloaded source's
// (--plugin-dir, dev-mods) as a transcript row, every one in the debug
// log; a -p run prints a --plugin-dir one on stderr.
func (k *modsSink) problem(ui ModsUI, p plugins.Problem, pluginDirs []string, devDir string) {
	k.Debug(p.Message)
	name, text := "", p.Message
	if i := strings.Index(p.Message, ": "); i > 0 {
		name, text = p.Message[:i], p.Message[i+2:]
	}
	inside := func(dir string) bool {
		if dir == "" {
			return false
		}
		rel, err := filepath.Rel(dir, p.Path)
		return err == nil && !strings.HasPrefix(rel, "..")
	}
	hot := inside(devDir)
	for _, d := range pluginDirs {
		hot = hot || inside(d)
	}
	if !hot || name == "" {
		return
	}
	if k.headless {
		k.row(name, text)
		return
	}
	ui.Notice(name, text)
}

// modsHold is the hold of hooks modules in a session under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (Claude Code 2.1.337 `gbt`,
// `mbt`, `Nke`): a person's module that is "not verified as turned on
// by you or installed by your organization" does not load. Held:
//
//   - an installed plugin that counts as the person's own (`S`: one
//     whose install was typed in a restricted session, `Tmn`);
//   - the --plugin-dir plugin named anthropic-skills (`S`, `bwr`);
//   - a module with no plugin record, which Claude Code holds whenever
//     the restriction is on: in sxh the session's dev-mods folder.
//
// Claude Code lets a held plugin through when its organization
// installed it (a record of the account's organization, which sxh does
// not have): here nothing lifts the hold. The organization's tier and
// the built-in mods are never held.
func (s *Services) modsHold(sessionID string) func(host.ModSpec) string {
	return func(sp host.ModSpec) string {
		if sp.Tier != host.TierUser || sp.Source == host.SourceBuiltin {
			return ""
		}
		if !s.RestrictPersonalConfig(context.Background(), sessionID) {
			return ""
		}
		switch sp.Source {
		case host.SourceDevMods:
			return host.HoldPersonal
		case host.SourcePluginDir:
			if sp.Name == "anthropic-skills" {
				return host.HoldPersonal
			}
		case host.SourceInstalled:
			id := sp.Provenance
			i := strings.LastIndex(id, "@")
			if i <= 0 || hooks.OfficialMarketplace(id[i+1:]) {
				return ""
			}
			if (&market.Market{Settings: market.NewFileSettings("")}).TypedInstall(id) {
				return host.HoldPersonal
			}
		}
		return ""
	}
}
