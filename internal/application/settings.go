package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// The settings module makes the layered settings files (docs/config.md)
// effective: it owns the settings.Store, decides which scopes load for a
// workspace (project and local only when the workspace is trusted), and
// feeds the merged values into the daemon:
//
//   - permissions.allow / ask / deny, defaultMode and
//     disableBypassPermissionsMode into the permission service
//     (permissions.SettingsSource), read at every policy evaluation;
//   - env into the environment of the shell tool, model and outputStyle
//     into the session defaults, additionalDirectories into the session's
//     extra roots, read when a turn (model: a model call) starts.
//
// It polls the files (SettingsPollInterval) and publishes
// settings.changed when one changes; an invalid file keeps its last valid
// values. Protocol routes live in internal/server/routes_settings.go.

// systemSettingsName names the system layer in snapshots and messages.
const systemSettingsName = "daemon settings (sxh-daemon --settings)"

// SettingsModuleName is the name of the settings module.
const SettingsModuleName = "settings"

// SettingsPollInterval is how often the settings files are checked for
// changes. Tests shorten it before starting a daemon.
var SettingsPollInterval = time.Second

// codeUntrustedWorkspace is the trust area's error code (trust.CodeUntrustedWorkspace).
const codeUntrustedWorkspace = -32006

func init() {
	RegisterModule(SettingsModuleName, func() Module { return &settingsModule{} })
}

type settingsModule struct {
	s     *Services
	store *settings.Store
	home  string

	stop chan struct{}
	done chan struct{}

	mu sync.Mutex
	// trust remembers the last trust answer per watched workspace, so a
	// trust change is reported as a settings change.
	trust      map[string]bool
	trustCache map[string]trustAnswer
	// trustGen counts the trust decisions seen (WorkspaceTrustChanged).
	trustGen uint64
	// sel caches the flag scope selection of sessions (profiles.go).
	sel map[string]selAnswer
	// selGen counts the drops of sel (forget): an answer read before a
	// drop is not kept after it.
	selGen uint64
	// last is the settings each session last read (and lastWS the
	// workspace it read them for); frozen holds those of a session whose
	// ConfigChange hooks are deciding on, or refused, an edit made to a
	// settings file outside sxh: the session keeps them until a change
	// it accepts (Claude Code 2.1.337 keeps the previous settings).
	last, frozen map[string]*settings.Snapshot
	lastWS       map[string]string
	// gen changes whenever what sessionSnapshot answers may change
	// without a write of a session row or a trust record: the files
	// reloaded or updated, a session held or released, the selection
	// or the trust answers dropped (callScope, PERF-DMN-11).
	gen atomic.Uint64
}

func (m *settingsModule) Name() string { return SettingsModuleName }

func (m *settingsModule) Init(s *Services) error {
	m.s = s
	m.home, _ = os.UserHomeDir()
	m.trust = map[string]bool{}
	m.trustCache = map[string]trustAnswer{}
	m.sel = map[string]selAnswer{}
	var system []settings.SystemValue
	if mode := s.cfg.Permissions.DefaultMode; mode != "" {
		system = append(system, settings.SystemValue{Key: settings.KeyDefaultMode, Value: mode, File: systemSettingsName})
	}
	// The per-session keys of the daemon's own flag settings
	// (sxh-daemon --settings) are the lowest layer of every session.
	if raw := s.cfg.SystemSettings; len(raw) > 0 {
		f := settings.Parse(settings.ScopeSystem, systemSettingsName, raw)
		names := make([]string, 0, len(f.Values))
		for name := range f.Values {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			system = append(system, settings.SystemValue{Key: name, Value: f.Values[name], File: systemSettingsName})
		}
		for _, d := range f.Diagnostics {
			s.log.Warn("daemon settings: " + d.String())
		}
	}
	m.store = settings.NewStore(settings.ResolvePaths(), system, m.home)
	s.perms.SetSettingsSource(m.policy)
	s.RegisterConfigValidator(ConfigPermissionMode, m.validatePermissionMode)
	s.RegisterConfigValidator(ConfigProfile, m.validateProfile)
	s.RegisterConfigValidator(ConfigSettings, m.validateInline)
	s.RegisterConfigValidator(ConfigCLIPermissionRules, m.validateCLIRules)
	s.RegisterConfigValidator(ConfigSettingSources, m.validateSources)
	s.RegisterConfigValidator(ConfigManagedSettings, m.validateManaged)
	s.RegisterConfigValidator(ConfigModel, m.validateModel)
	s.registerConfigRoot(m.forget)
	// The non-interactive mark makes a print session load its local
	// settings (printTrusted): a selection read just before it must not
	// be kept. The extensions module vets the value.
	s.RegisterConfigValidator(ConfigNonInteractive, func(context.Context, ConfigCheck) error {
		m.forget()
		return nil
	})
	s.RegisterConfigValidator(ConfigIgnoreTrust, func(_ context.Context, c ConfigCheck) error {
		m.forget()
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf(`ignore_persisted_trust must be "true" or "false"`)
	})
	s.RegisterConfigValidator(ConfigDenySetting, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf(`deny_prompts_setting must be "true" or "false"`)
	})
	// permissions.additionalDirectories: providers run while a turn's
	// tool registry is built, before the workspace is shared, which is
	// when extra roots may be set.
	s.RegisterToolProvider(func(ws *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
		if ws != nil && info.SessionID != "" && info.WorkspacePath != "" {
			if dirs := m.dirs(info.SessionID, info.WorkspacePath); len(dirs) > 0 {
				ws.SetExtraRoots(append(ws.ExtraRoots(), dirs...))
			}
		}
		return nil, nil
	})
	// A deny rule on a whole tool ("Bash", no specifier) removes the tool
	// from what the model is offered, as in Claude Code.
	s.AddHooks(&agent.Hooks{ToolFilters: []agent.ToolFilter{m.filterDenied}})
	m.stop, m.done = make(chan struct{}), make(chan struct{})
	go m.poll(SettingsPollInterval)
	return nil
}

func (m *settingsModule) Recover(context.Context) error { return nil }

func (m *settingsModule) Close(context.Context) error {
	if m.stop != nil {
		close(m.stop)
		<-m.done
		m.stop = nil
	}
	return nil
}

// trusted asks the trust module whether project configuration of a
// workspace may load. Without a trust module nothing is trusted.
func (m *settingsModule) trusted(ctx context.Context, workspace string) bool {
	return m.trustOf(ctx, workspace).trusted
}

// inherited reports a workspace trusted only through a folder above it
// (settings.Request.Inherited).
func (m *settingsModule) inherited(ctx context.Context, workspace string) bool {
	a := m.trustOf(ctx, workspace)
	return a.trusted && a.inherited
}

func (m *settingsModule) trustOf(ctx context.Context, workspace string) trustAnswer {
	if workspace == "" {
		return trustAnswer{}
	}
	t, ok := m.s.Module("trust").(interface {
		Trusted(ctx context.Context, path string) (bool, error)
	})
	if !ok {
		return trustAnswer{}
	}
	// The answer is asked for at every policy evaluation (several database
	// reads each time): remember it briefly.
	m.mu.Lock()
	c, ok := m.trustCache[workspace]
	m.mu.Unlock()
	if ok && time.Since(c.at) < trustCacheTTL {
		return c
	}
	m.mu.Lock()
	gen := m.trustGen
	m.mu.Unlock()
	var a trustAnswer
	if how, ok := t.(interface {
		TrustedHow(ctx context.Context, path string) (bool, bool, error)
	}); ok {
		yes, inh, err := how.TrustedHow(ctx, workspace)
		a.trusted, a.inherited = err == nil && yes, err == nil && inh
	} else {
		yes, err := t.Trusted(ctx, workspace)
		a.trusted = err == nil && yes
	}
	a.at = time.Now()
	m.mu.Lock()
	if len(m.trustCache) > 1024 {
		m.trustCache = map[string]trustAnswer{}
	}
	// An answer read before a trust decision is not kept after it.
	if gen == m.trustGen {
		m.trustCache[workspace] = a
	}
	m.mu.Unlock()
	return a
}

// WorkspaceTrustChanged forgets the remembered trust answers. The trust
// routes call it after a decision is recorded, so the settings of the
// workspace (and of the folders below it, which inherit the decision)
// follow at once: without it a session that evaluated its settings just
// before the decision kept the old answer for trustCacheTTL, and a write
// to the project scope right after trusting the workspace was refused.
//
// The trust observers (RegisterTrustObserver) are told before it
// returns, so the extensions a workspace loads follow at once too.
func (s *Services) WorkspaceTrustChanged() {
	s.ext.mu.RLock()
	obs := append([]func(){}, s.ext.trustObs...)
	s.ext.mu.RUnlock()
	for _, fn := range obs {
		fn()
	}
	m := s.settingsMod()
	if m == nil {
		return
	}
	m.mu.Lock()
	m.trustGen++
	m.trustCache = map[string]trustAnswer{}
	m.gen.Add(1)
	m.mu.Unlock()
}

// trustCacheTTL bounds how long a trust answer is reused: a trust change
// reaches the settings within this delay.
const trustCacheTTL = 200 * time.Millisecond

type trustAnswer struct {
	trusted, inherited bool
	at                 time.Time
}

func (m *settingsModule) snapshot(ctx context.Context, workspace string) *settings.Snapshot {
	trusted := m.trusted(ctx, workspace)
	if workspace != "" {
		m.mu.Lock()
		if _, seen := m.trust[workspace]; !seen {
			m.trust[workspace] = trusted
		}
		m.mu.Unlock()
	}
	return m.store.SnapshotFor(settings.Request{Workspace: workspace, Trusted: trusted, Inherited: m.inherited(ctx, workspace)})
}

// policy implements permissions.SettingsSource.
func (m *settingsModule) policy(ctx context.Context, sessionID, workspace string) permissions.SettingsView {
	snap := m.sessionSnapshot(ctx, sessionID, workspace)
	v := permissions.SettingsView{Rules: m.withCLIRules(ctx, sessionID, workspace, snap.Rules)}
	if mode, scope := snap.String(settings.KeyDefaultMode); mode != "" && scope != settings.ScopeSystem {
		// The system layer is the service's own default mode.
		if pm, err := permissions.ParseMode(mode); err == nil {
			v.DefaultMode = pm
		}
	}
	if d, _ := snap.String(settings.KeyDisableBypass); d == "disable" {
		v.DisableBypass = true
	}
	permissionSettings(snap, &v)
	if v.DenyInsteadOfPrompting && sessionID != "" {
		m.s.denySource(ctx, sessionID, &v)
	} else {
		v.DenyByPrintMode = false
	}
	// The local settings file of an untrusted workspace is not loaded:
	// a rule saved there would not apply. A print-mode session loads it
	// whole (Claude Code 2.1.351 offers addRules to localSettings there).
	trusted := m.trusted(ctx, workspace) || printTrusted(m.selection(ctx, sessionID))
	v.NoLocalRules = !trusted || !sourceOn(snap.Sources, "local")
	return v
}

// filterDenied drops the tools a settings deny rule without a specifier
// covers, and Monitor with Bash.
func (m *settingsModule) filterDenied(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	if info.WorkspacePath == "" {
		return defs
	}
	var whole []string
	snap := m.sessionSnapshot(ctx, info.SessionID, info.WorkspacePath)
	managedOnly, _ := snap.Bool(KeyManagedRulesOnlyPerm)
	for _, r := range m.withCLIRules(ctx, info.SessionID, info.WorkspacePath, snap.Rules) {
		if managedOnly && r.Scope != string(settings.ScopeManaged) && r.Scope != permissions.CLIScope {
			continue // ignored under allowManagedPermissionRulesOnly
		}
		if r.Effect == permissions.Deny && r.ResourcePattern == "" {
			whole = append(whole, r.ToolPattern)
		}
	}
	if len(whole) == 0 {
		return defs
	}
	matches := func(name string) bool {
		for _, pat := range whole {
			if ok, err := path.Match(pat, name); err == nil && ok {
				return true
			}
		}
		return false
	}
	// Monitor runs a shell command: a deny of the whole Bash tool removes
	// it too, as in Claude Code (BG-15).
	bashDenied := matches("Bash")
	out := make([]tools.Definition, 0, len(defs))
	for _, d := range defs {
		denied := matches(d.Name) || (bashDenied && d.Name == "Monitor")
		if !denied {
			out = append(out, d)
		}
	}
	return out
}

// validatePermissionMode refuses bypassPermissions where a settings file
// disables it.
func (m *settingsModule) validatePermissionMode(ctx context.Context, c ConfigCheck) error {
	if c.Value != string(permissions.ModeBypass) || c.Session == nil {
		return nil
	}
	snap := m.sessionSnapshot(ctx, c.Session.ID, c.Session.WorkspacePath)
	if d, scope := snap.String(settings.KeyDisableBypass); d == "disable" {
		return NewCodedError(codeDenied, "denied",
			fmt.Sprintf("bypassPermissions is disabled by the %s settings (permissions.disableBypassPermissionsMode)", scope))
	}
	return nil
}

func (m *settingsModule) poll(interval time.Duration) {
	defer close(m.done)
	if interval <= 0 {
		interval = time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
			m.tick()
		}
	}
}

// tick publishes settings.changed for files that changed on disk and for
// workspaces whose trust changed.
func (m *settingsModule) tick() {
	ctx := context.Background()
	// The sessions the changed files concern keep the settings they last
	// read until their ConfigChange hooks accept the change (publish).
	// They are held in the same critical section as the reload: a
	// session must never read the new files first and then, while its
	// hooks decide, the old ones again (sessionSnapshot). Before, the
	// hold came later, in publish, and a read that had started before
	// it could still return the new files: the permission view of a
	// session then saw a newly managed disableBypassPermissionsMode
	// while the session.configure validator, reading the held settings,
	// still accepted bypassPermissions.
	m.mu.Lock()
	changes := m.store.Refresh()
	held := m.holdLocked(changes)
	if len(changes) > 0 {
		m.gen.Add(1)
	}
	m.mu.Unlock()
	handled := map[string]bool{}
	for _, c := range changes {
		if c.Errors > 0 {
			m.s.log.Warn("settings: file has errors; invalid values keep their last valid value", "file", c.Path, "errors", c.Errors)
		}
		for _, id := range m.publish(ctx, c.Workspace, settingsChange{
			Scopes: []string{string(c.Scope)}, Files: []string{c.Path}, Keys: c.Keys, Errors: c.Errors, Reason: "file",
			Profile: c.Profile,
		}) {
			handled[id] = true
		}
	}
	// A held session that no change reached (another workspace, another
	// profile) reads the files again.
	m.mu.Lock()
	for id, snap := range held {
		if !handled[id] && m.frozen[id] == snap {
			delete(m.frozen, id)
			m.gen.Add(1)
		}
	}
	m.mu.Unlock()
	watched := m.store.Workspaces()
	m.mu.Lock()
	known := make(map[string]bool, len(m.trust))
	for ws, v := range m.trust {
		known[ws] = v
	}
	m.mu.Unlock()
	live := map[string]bool{}
	for _, ws := range watched {
		live[ws] = true
		now := m.trusted(ctx, ws)
		was, seen := known[ws]
		m.mu.Lock()
		m.trust[ws] = now
		m.mu.Unlock()
		if seen && was != now {
			m.gen.Add(1)
			m.publish(ctx, ws, settingsChange{
				Scopes: []string{string(settings.ScopeLocal), string(settings.ScopeProject)},
				Files:  []string{settings.LocalPath(ws), settings.ProjectPath(ws)}, Reason: "trust",
			})
		}
	}
	m.mu.Lock()
	for ws := range m.trust {
		if !live[ws] {
			delete(m.trust, ws)
		}
	}
	m.mu.Unlock()
}

// holdLocked freezes, at the settings they last read, the sessions that
// the changed files may concern (a user or managed file concerns every
// session; a project or local file the sessions of its workspace). A
// session already frozen keeps its older settings. It returns the
// sessions it froze. m.mu is held.
func (m *settingsModule) holdLocked(changes []settings.Change) map[string]*settings.Snapshot {
	if len(changes) == 0 || len(m.last) == 0 {
		return nil
	}
	all := false
	ws := map[string]bool{}
	for _, c := range changes {
		if c.Workspace == "" {
			all = true
		}
		ws[c.Workspace] = true
	}
	held := map[string]*settings.Snapshot{}
	for id, snap := range m.last {
		if _, frozen := m.frozen[id]; frozen || snap == nil || (!all && !ws[m.lastWS[id]]) {
			continue
		}
		if m.frozen == nil {
			m.frozen = map[string]*settings.Snapshot{}
		}
		m.frozen[id] = snap
		held[id] = snap
		m.gen.Add(1)
	}
	return held
}

type settingsChange struct {
	Scopes []string
	Files  []string
	Keys   []string
	Errors int
	Reason string
	By     string
	// Profile limits the event to the sessions whose active profile has
	// this name; Session to one session.
	Profile string
	Session string
	// Gated is the session whose ConfigChange hooks already ran for this
	// change (settings.update's gate).
	Gated string
}

// publish sends settings.changed to the live sessions of the affected
// workspace ("" = every watched workspace: a user or managed file). It
// returns the sessions it reached.
func (m *settingsModule) publish(ctx context.Context, workspace string, c settingsChange) []string {
	targets := []string{workspace}
	if workspace == "" {
		targets = m.store.Workspaces()
	}
	if c.Keys == nil {
		c.Keys = []string{}
	}
	var reached []string
	for _, ws := range targets {
		sessions, err := m.s.SessionListFiltered(ctx, SessionFilter{
			WorkspacePath: ws, Limit: 500,
			Statuses: []string{string(session.Created), string(session.Active), string(session.Idle), string(session.Paused), string(session.Interrupted)},
		})
		if err != nil {
			continue
		}
		for _, sess := range sessions {
			if c.Session != "" && sess.ID != c.Session {
				continue
			}
			active := m.selection(ctx, sess.ID).profile
			if c.Profile != "" && active != c.Profile {
				continue
			}
			reached = append(reached, sess.ID)
			payload := map[string]any{
				"profile":    active,
				"session_id": sess.ID, "workspace_path": ws, "scopes": c.Scopes, "files": c.Files,
				"keys": c.Keys, "errors": c.Errors, "reason": c.Reason,
			}
			if c.By != "" {
				payload["by"] = c.By
			}
			cc := ConfigChange{SessionID: sess.ID, Workspace: ws, Scopes: c.Scopes, Files: c.Files, Reason: c.Reason,
				Gated: c.Gated != "" && c.Gated == sess.ID}
			if c.Reason == "file" {
				// An edit made outside sxh: the session's ConfigChange
				// hooks may refuse it, and the session then keeps the
				// settings it had.
				// The session reads its prior settings while the hooks
				// decide (they may take a while, and the hook's own
				// events arrive before the answer).
				// (tick froze the session already, with the reload.)
				m.mu.Lock()
				prior := m.frozen[sess.ID]
				if prior == nil {
					prior = m.last[sess.ID]
					if prior != nil {
						if m.frozen == nil {
							m.frozen = map[string]*settings.Snapshot{}
						}
						m.frozen[sess.ID] = prior
						m.gen.Add(1)
					}
				}
				m.mu.Unlock()
				if blocked, reason := m.s.gateConfigChange(ctx, cc); blocked && prior != nil {
					payload["blocked_by_hook"] = true
					payload["reason"] = "blocked"
					payload["message"] = reason
					m.s.events.Ephemeral(ctx, sess.ID, event.SettingsChanged, payload)
					continue
				}
				cc.Gated = true // the hooks ran
			}
			m.mu.Lock()
			delete(m.frozen, sess.ID)
			m.gen.Add(1)
			m.mu.Unlock()
			m.s.events.Ephemeral(ctx, sess.ID, event.SettingsChanged, payload)
			m.s.notifyConfigChange(cc)
		}
	}
	return reached
}

func (s *Services) settingsMod() *settingsModule {
	m, _ := s.Module(SettingsModuleName).(*settingsModule)
	return m
}

// ErrSettingsUnavailable is returned when the daemon runs without the
// settings module.
var ErrSettingsUnavailable = errors.New("application: settings are not enabled in this daemon")

// Settings returns the merged settings of a workspace path ("" = the
// user and managed scopes only).
func (s *Services) Settings(ctx context.Context, workspace string) (*settings.Snapshot, error) {
	m := s.settingsMod()
	if m == nil {
		return nil, ErrSettingsUnavailable
	}
	if workspace != "" {
		if !filepath.IsAbs(workspace) {
			return nil, fmt.Errorf("%w: workspace_path must be absolute", ErrInvalidConfig)
		}
		workspace = filepath.Clean(workspace)
	}
	return m.snapshot(ctx, workspace), nil
}

// SettingsForSession returns the merged settings of a session's
// workspace.
func (s *Services) SettingsForSession(ctx context.Context, sessionID string) (*settings.Snapshot, error) {
	m := s.settingsMod()
	if m == nil {
		return nil, ErrSettingsUnavailable
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return m.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath), nil
}

// SettingsUpdateRequest is one settings.update call. The caller is
// authorised by the route (approver on SessionID).
type SettingsUpdateRequest struct {
	SessionID string
	Scope     string
	Key       string
	Op        string
	Value     json.RawMessage
	By        string
}

// SettingsUpdate writes one key of a scope file through a session of the
// workspace and returns the result with the new merged settings.
//
// Refusals: the managed scope is read-only (denied); the project and
// local scopes of an untrusted workspace (untrusted_workspace: the files
// would not load; a print-mode session may write its local file); permissions.defaultMode = bypassPermissions without
// the right to select that mode (denied). Unknown keys and invalid
// values are ErrInvalidConfig; a file with syntax errors is ErrConflict.
func (s *Services) SettingsUpdate(ctx context.Context, req SettingsUpdateRequest) (*settings.UpdateResult, *settings.Snapshot, error) {
	m := s.settingsMod()
	if m == nil {
		return nil, nil, ErrSettingsUnavailable
	}
	sess, err := s.SessionGet(ctx, req.SessionID)
	if err != nil {
		return nil, nil, err
	}
	scope, err := settings.ParseScope(req.Scope)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if scope == settings.ScopeManaged {
		return nil, nil, NewCodedError(codeDenied, "denied", "the managed settings are read-only: they are set by the machine's administrator in "+m.store.Paths().Managed)
	}
	ws := sess.WorkspacePath
	// A print-mode session loads its folder's local file whole: a rule
	// it saves there applies (Claude Code 2.1.351's localSettings).
	localOK := scope == settings.ScopeLocal && printTrusted(m.selection(ctx, sess.ID))
	if (scope == settings.ScopeProject || scope == settings.ScopeLocal) && !m.trusted(ctx, ws) && !localOK {
		return nil, nil, NewCodedError(codeUntrustedWorkspace, "untrusted_workspace", map[string]any{"path": ws})
	}
	op := settings.Op(req.Op)
	key, _, err := settings.SplitKey(req.Key)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if key.Name == settings.KeyDefaultMode && op == settings.OpSet {
		var mode string
		if json.Unmarshal(req.Value, &mode) == nil && mode == string(permissions.ModeBypass) {
			caller, _ := CallerFrom(ctx)
			if !s.BypassAllowed(caller.Role) {
				return nil, nil, NewCodedError(codeDenied, "denied",
					"making bypassPermissions the default mode requires an admin attachment or the permissions.allow_bypass configuration")
			}
		}
	}
	// ConfigChange hooks run before the change is written and may veto
	// it (Claude Code parity, EXT-01).
	gate := ConfigChange{SessionID: sess.ID, Workspace: ws, Scopes: []string{string(scope)},
		Files: []string{scopeFile(m.store.Paths(), ws, scope)}, Reason: "update"}
	if blocked, reason := s.gateConfigChange(ctx, gate); blocked {
		return nil, nil, NewCodedError(codeDenied, "blocked by a ConfigChange hook: "+reason,
			map[string]any{"reason": "blocked_by_hook", "hook_event": "ConfigChange", "message": reason})
	}
	res, err := m.store.Update(ws, scope, req.Key, op, req.Value)
	m.gen.Add(1)
	if err != nil {
		switch {
		case errors.Is(err, settings.ErrReadOnly):
			return nil, nil, NewCodedError(codeDenied, "denied", err.Error())
		case errors.Is(err, settings.ErrUnknownKey), errors.Is(err, settings.ErrInvalid), errors.Is(err, settings.ErrNoScope):
			return nil, nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		case errors.Is(err, settings.ErrBrokenFile):
			return nil, nil, fmt.Errorf("%w: %v", ErrConflict, err)
		}
		return nil, nil, err
	}
	if res.Changed {
		target := ws
		if scope == settings.ScopeUser {
			target = ""
		}
		m.publish(ctx, target, settingsChange{
			Scopes: []string{string(scope)}, Files: []string{res.Path}, Keys: []string{key.Name},
			Errors: countErrors(res.File), Reason: "update", By: req.By, Gated: sess.ID,
		})
		s.log.Info("settings: updated", "scope", scope, "file", res.Path, "key", req.Key, "op", req.Op, "by", req.By, "session", sess.ID)
	}
	return res, m.sessionSnapshot(ctx, sess.ID, ws), nil
}

// scopeFile is the file of a writable scope for a workspace.
func scopeFile(p settings.Paths, ws string, scope settings.Scope) string {
	switch scope {
	case settings.ScopeUser:
		return p.User
	case settings.ScopeProject:
		return settings.ProjectPath(ws)
	case settings.ScopeLocal:
		return settings.LocalPath(ws)
	}
	return ""
}

func countErrors(f *settings.File) int {
	n := 0
	if f == nil {
		return 0
	}
	for _, d := range f.Diagnostics {
		if d.Severity == settings.SeverityError {
			n++
		}
	}
	return n
}

// settingsDefault returns the settings-file default of a session config
// key ("" when no scope sets it): model, effort and output_style.
func (s *Services) settingsDefault(sess *session.Session, key string) string {
	m := s.settingsMod()
	if m == nil || sess == nil {
		return ""
	}
	var name string
	switch key {
	case ConfigModel:
		name = settings.KeyModel
	case ConfigOutputStyle:
		name = settings.KeyOutputStyle
	case ConfigEffort:
		name = settings.KeyEffort
	default:
		return ""
	}
	v, _ := m.sessionSnapshot(context.Background(), sess.ID, sess.WorkspacePath).String(name)
	return v
}

// settingsEnv returns the env settings of a session's workspace as
// NAME=value entries, sorted.
func (s *Services) settingsEnv(sess *session.Session) []string {
	m := s.settingsMod()
	if m == nil || sess == nil {
		return nil
	}
	env := m.sessionSnapshot(context.Background(), sess.ID, sess.WorkspacePath).Map(settings.KeyEnv)
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// dirs returns permissions.additionalDirectories of a workspace as
// absolute paths ("~/" is the home directory, a relative path is relative
// to the workspace root).
func (m *settingsModule) dirs(sessionID, workspacePath string) []string {
	var out []string
	for _, d := range m.sessionSnapshot(context.Background(), sessionID, workspacePath).Strings(settings.KeyAdditionalDir) {
		switch {
		case d == "~" || strings.HasPrefix(d, "~/"):
			if m.home == "" {
				continue
			}
			d = filepath.Join(m.home, strings.TrimPrefix(d, "~"))
		case !filepath.IsAbs(d):
			d = filepath.Join(workspacePath, d)
		}
		out = append(out, filepath.Clean(d))
	}
	return out
}

// sessionSettings returns the merged settings of a session, or nil when
// the daemon runs without the settings module (tests). A nil snapshot
// answers every accessor as "unset".
func (s *Services) sessionSettings(ctx context.Context, sessionID, workspace string) *settings.Snapshot {
	m := s.settingsMod()
	if m == nil {
		return nil
	}
	return m.sessionSnapshot(ctx, sessionID, workspace)
}
