package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
)

// Profiles and the flag scope (docs/config.md, "Profiles";
// docs/protocol/profiles.md).
//
// A session's flag scope is the settings its client gave it ("--settings",
// stored as JSON text under ConfigSettings) above its active profile (a
// named settings file, ConfigProfile). It ranks between the managed
// policy and the local file. A session without either key of its own
// inherits them from its parent session (subagents, forks).

// Session configuration keys of the flag scope.
const (
	// ConfigProfile is the active profile name ("" = none).
	ConfigProfile = "profile"
	// ConfigSettings is the inline settings object as JSON text.
	ConfigSettings = "settings"
	// ConfigSettingSources limits the user, project and local settings
	// files that load for the session ("--setting-sources"): a
	// comma-separated list of user, project, local, or "none".
	ConfigSettingSources = "setting_sources"
	// ConfigIgnoreTrust ("true") is Claude Code's
	// --ignore-persisted-trust: the session reads its workspace's
	// settings files as a session that cannot show a trust dialog in a
	// folder nobody trusted, whatever the stored decision. Feature
	// "ignore_persisted_trust".
	ConfigIgnoreTrust = "ignore_persisted_trust"
	// ConfigManagedSettings is the session's inline managed settings as
	// JSON text ("--managed-settings"): Claude Code's SDK parent tier,
	// filtered to what restricts and governed by the managed files'
	// parentSettingsBehavior (internal/settings/parent.go).
	ConfigManagedSettings = "managed_settings"
)

// maxInlineSettings bounds a session's inline settings.
const maxInlineSettings = 256 << 10

// selCacheTTL bounds how long a session's selection is reused; a change
// through session.configure drops the cached answer at once.
const selCacheTTL = 200 * time.Millisecond

type sessionSel struct {
	profile     string
	inline      string
	sources     string
	managed     string
	ignoreTrust bool
	// nonInteractive: a -p session (ConfigNonInteractive), which reads
	// an undecided folder as Claude Code's print mode does.
	nonInteractive bool
	configRoot     string
	cliRules       string
}

type selAnswer struct {
	sel sessionSel
	at  time.Time
}

// add takes from a session's configuration what sel does not have yet.
func (sel *sessionSel) add(config map[string]string) {
	if sel.profile == "" {
		sel.profile = config[ConfigProfile]
	}
	if sel.inline == "" {
		sel.inline = config[ConfigSettings]
	}
	sel.ignoreTrust = sel.ignoreTrust || config[ConfigIgnoreTrust] == "true"
	sel.nonInteractive = sel.nonInteractive || config[ConfigNonInteractive] == "true"
	if sel.sources == "" {
		sel.sources = config[ConfigSettingSources]
	}
	if sel.managed == "" {
		sel.managed = config[ConfigManagedSettings]
	}
	if sel.configRoot == "" {
		sel.configRoot = config[ConfigProjectConfigRoot]
	}
	if sel.cliRules == "" {
		sel.cliRules = config[ConfigCLIPermissionRules]
	}
}

// selectNew gives the selection of a session that is being created, from
// the configuration it will be stored with: its row does not exist yet,
// so each read of its settings asked the database in vain and fell back
// to the workspace's files (PERF-DMN-18). It holds until the returned
// function is called. The session has no parent.
func (m *settingsModule) selectNew(sess *session.Session) (done func()) {
	var sel sessionSel
	sel.add(sess.Config)
	m.mu.Lock()
	if m.sel == nil {
		m.sel = map[string]selAnswer{}
	}
	m.sel[sess.ID] = selAnswer{sel: sel, at: time.Now()}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.sel, sess.ID)
		m.mu.Unlock()
	}
}

// selection returns the flag scope selection of a session: its own keys,
// else those of the nearest ancestor that has one.
func (m *settingsModule) selection(ctx context.Context, sessionID string) sessionSel {
	if sessionID == "" {
		return sessionSel{}
	}
	m.mu.Lock()
	c, ok := m.sel[sessionID]
	gen := m.selGen
	m.mu.Unlock()
	if ok && time.Since(c.at) < selCacheTTL {
		return c.sel
	}
	var sel sessionSel
	whole := true
	id := sessionID
	for depth := 0; id != "" && depth < 16; depth++ {
		sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), id)
		if err != nil {
			// Not kept: the session may not be stored yet, or the read
			// failed (a cancelled call).
			whole = false
			break
		}
		sel.add(sess.Config)
		if sel.profile != "" && sel.inline != "" && sel.sources != "" && sel.managed != "" && sel.configRoot != "" && sel.cliRules != "" {
			break
		}
		id = sess.ParentSessionID
	}
	m.mu.Lock()
	if len(m.sel) > 4096 {
		m.sel = map[string]selAnswer{}
	}
	if whole && gen == m.selGen {
		// (Read before a session.configure dropped the answers, it may
		// be the old configuration: not kept.)
		m.sel[sessionID] = selAnswer{sel: sel, at: time.Now()}
	}
	m.mu.Unlock()
	return sel
}

// selectionKeys are the configuration keys selection reads.
var selectionKeys = []string{ConfigProfile, ConfigSettings, ConfigSettingSources, ConfigManagedSettings,
	ConfigIgnoreTrust, ConfigNonInteractive, ConfigProjectConfigRoot, ConfigCLIPermissionRules}

// selectionSaved drops the cached selections once changed keys that
// selection reads are stored. The validators drop them too, but before
// the change is stored: a read in between kept the old values for
// selCacheTTL.
func (m *settingsModule) selectionSaved(changed map[string]any) {
	for _, k := range selectionKeys {
		if _, ok := changed[k]; ok {
			m.forget()
			return
		}
	}
}

// forget drops every cached selection (children inherit, so one change
// can affect several sessions).
func (m *settingsModule) forget() {
	m.mu.Lock()
	m.sel = map[string]selAnswer{}
	m.selGen++
	m.gen.Add(1)
	// The settings sessions last read may belong to the old selection:
	// the poll must not hold a session at them (holdLocked).
	m.last, m.lastWS = nil, nil
	m.mu.Unlock()
}

// sessionReadHook, when set (tests only), runs in sessionSnapshot
// between the frozen check and the read of the files.
var sessionReadHook func(sessionID string)

// sessionSnapshot returns the merged settings of a session: the files of
// its workspace plus its flag scope. sessionID "" gives the workspace's
// files only.
func (m *settingsModule) sessionSnapshot(ctx context.Context, sessionID, workspace string) *settings.Snapshot {
	return m.scopedSettings(ctx, sessionID, workspace, func() *settings.Snapshot { return m.readSnapshot(ctx, sessionID, workspace) })
}

// readSnapshot is sessionSnapshot without the call scope.
func (m *settingsModule) readSnapshot(ctx context.Context, sessionID, workspace string) *settings.Snapshot {
	m.mu.Lock()
	frozen := m.frozen[sessionID]
	gen := m.selGen
	m.mu.Unlock()
	if frozen != nil {
		return frozen // a ConfigChange hook refused the newer files
	}
	if sessionReadHook != nil {
		sessionReadHook(sessionID)
	}
	snap := m.readSessionSnapshot(ctx, sessionID, workspace)
	if sessionID != "" && snap != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		if frozen := m.frozen[sessionID]; frozen != nil {
			// The poll reloaded the files and froze the session while
			// this read ran: the read may hold the new files, which the
			// session's ConfigChange hooks have not accepted yet. Every
			// reader of the session (permission checks, session.configure
			// validators) sees the same settings.
			return frozen
		}
		if gen != m.selGen {
			return snap // read under a selection dropped since: not kept
		}
		if m.last == nil {
			m.last = map[string]*settings.Snapshot{}
			m.lastWS = map[string]string{}
		}
		m.last[sessionID] = snap
		m.lastWS[sessionID] = workspace
	}
	return snap
}

func (m *settingsModule) readSessionSnapshot(ctx context.Context, sessionID, workspace string) *settings.Snapshot {
	sel := m.selection(ctx, sessionID)
	if sel == (sessionSel{}) {
		return m.snapshot(ctx, workspace)
	}
	if sel.configRoot != "" {
		workspace = sel.configRoot
		if sel == (sessionSel{configRoot: sel.configRoot}) {
			return m.snapshot(ctx, workspace)
		}
	}
	trusted := m.trusted(ctx, workspace)
	m.snapshot(ctx, workspace) // records the workspace's trust for the poll
	if sel.ignoreTrust || sel.nonInteractive {
		// Print mode reads an undecided folder's project file without
		// its permissions.allow entries, and its local file whole
		// (settings.Request LocalAllow).
		return m.store.SnapshotFor(settings.Request{Workspace: workspace, AllowUntrusted: true, LocalAllow: printTrusted(sel),
			Profile: sel.profile, Inline: sel.inline, Sources: sel.sources, Managed: sel.managed})
	}
	return m.store.SnapshotFor(settings.Request{Workspace: workspace, Trusted: trusted, Inherited: m.inherited(ctx, workspace), Profile: sel.profile, Inline: sel.inline, Sources: sel.sources, Managed: sel.managed})
}

// printTrusted reports a print-mode session that reads its folder as
// trusted for the run (Services.RunTrust): not --ignore-persisted-trust.
func printTrusted(sel sessionSel) bool { return sel.nonInteractive && !sel.ignoreTrust }

// validateSources vets session.configure {setting_sources}. Leaving a
// source out can drop its deny and ask rules, so it needs the approver
// role. The stored value must be canonical (ParseSources).
func (m *settingsModule) validateSources(ctx context.Context, c ConfigCheck) error {
	if !approverCaller(ctx) {
		return NewCodedError(codeDenied, "denied", "approver role required to change the setting sources: it can change the permission rules")
	}
	m.forget()
	canon, err := settings.ParseSources(c.Value)
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), settings.ErrInvalid.Error()+": "))
	}
	if canon != c.Value {
		if canon == "" {
			return errors.New(`user,project,local is the default: clear the key with ""`)
		}
		return fmt.Errorf("write the setting sources as %q", canon)
	}
	return nil
}

func approverCaller(ctx context.Context) bool {
	c, ok := CallerFrom(ctx)
	if !ok {
		return true // internal call
	}
	return c.Role.Level() >= attachment.Approver.Level()
}

// validateProfile vets session.configure {profile}: switching the profile
// can change the permission rules, so it needs the approver role; the
// profile must exist for the session's workspace and be valid.
func (m *settingsModule) validateProfile(ctx context.Context, c ConfigCheck) error {
	if !approverCaller(ctx) {
		return NewCodedError(codeDenied, "denied", "approver role required to switch the profile: a profile can change the permission rules")
	}
	m.forget()
	if c.Value == "" || c.Session == nil {
		return nil
	}
	p, err := m.usableProfile(ctx, c.Value, c.Session.WorkspacePath)
	if err != nil {
		return err
	}
	return m.s.bypassProfileAllowed(ctx, p)
}

// bypassProfileAllowed refuses the choice of a profile that makes
// bypassPermissions the default mode to callers who may not select that
// mode themselves.
func (s *Services) bypassProfileAllowed(ctx context.Context, p settings.ProfileInfo) error {
	if p.File == nil {
		return nil
	}
	if mode, _ := p.File.Values[settings.KeyDefaultMode].(string); mode != string(permissions.ModeBypass) {
		return nil
	}
	caller, ok := CallerFrom(ctx)
	role := caller.Role
	if role == "" {
		role = caller.TransportRole
	}
	if !ok || s.BypassAllowed(role) {
		return nil
	}
	return NewCodedError(codeDenied, "denied",
		fmt.Sprintf("profile %q makes bypassPermissions the default mode: selecting it requires an admin attachment or the permissions.allow_bypass configuration", p.Name))
}

// usableProfile resolves a profile for a workspace and refuses one that
// does not exist or has errors.
func (m *settingsModule) usableProfile(ctx context.Context, name, workspace string) (settings.ProfileInfo, error) {
	p, err := m.store.Profile(name, "", workspace, m.trusted(ctx, workspace))
	switch {
	case errors.Is(err, settings.ErrProfileName):
		return p, fmt.Errorf("invalid profile name %q (lowercase letters, digits, - and _; at most 64 characters)", name)
	case err != nil:
		if !m.trusted(ctx, workspace) {
			if _, perr := m.store.Profile(name, settings.ScopeProject, workspace, false); perr == nil {
				return p, NewCodedError(codeUntrustedWorkspace, "untrusted_workspace", map[string]any{"path": workspace, "profile": name})
			}
		}
		return p, fmt.Errorf("%w: profile %q does not exist", ErrNotFound, name)
	case !p.Valid:
		return p, fmt.Errorf("profile %q has errors: %s", name, p.Error)
	}
	return p, nil
}

// validateInline vets session.configure {settings}.
func (m *settingsModule) validateInline(ctx context.Context, c ConfigCheck) error {
	if !approverCaller(ctx) {
		return NewCodedError(codeDenied, "denied", "approver role required to set session settings: they can change the permission rules")
	}
	m.forget()
	if c.Value == "" {
		return nil
	}
	return m.s.checkInline(ctx, c.Value)
}

// validateManaged vets session.configure {managed_settings}: the approver
// role (it changes the policy tier) and a valid settings object.
func (m *settingsModule) validateManaged(ctx context.Context, c ConfigCheck) error {
	if !approverCaller(ctx) {
		return NewCodedError(codeDenied, "denied", "approver role required to set managed settings")
	}
	m.forget()
	if c.Value == "" {
		return nil
	}
	return m.s.checkManaged(c.Value)
}

// checkManaged validates inline managed settings text.
func (s *Services) checkManaged(text string) error {
	if len(text) > maxInlineSettings {
		return fmt.Errorf("managed settings are larger than %d bytes", maxInlineSettings)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &obj); err != nil || obj == nil {
		return fmt.Errorf("managed settings must be a JSON object")
	}
	f := settings.Parse(settings.ScopeManaged, settings.ParentPath, []byte(text))
	for _, d := range f.Diagnostics {
		if d.Severity == settings.SeverityError {
			return fmt.Errorf("managed settings: %s", d.String())
		}
	}
	return nil
}

// ManagedScopeConfig vets the managed settings given at session creation
// (approver role) and returns the session configuration that stores
// them.
func (s *Services) ManagedScopeConfig(ctx context.Context, raw json.RawMessage) (map[string]string, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return nil, nil
	}
	if s.settingsMod() == nil {
		return nil, ErrSettingsUnavailable
	}
	if c, ok := CallerFrom(ctx); ok && c.TransportRole.Level() < attachment.Approver.Level() {
		return nil, NewCodedError(codeDenied, "denied", "approver role required to create a session with managed settings")
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, t); err != nil {
		return nil, invalidParams("managed_settings must be a JSON object")
	}
	if err := s.checkManaged(buf.String()); err != nil {
		return nil, invalidParams("%s", err.Error())
	}
	return map[string]string{ConfigManagedSettings: buf.String()}, nil
}

// checkInline validates inline settings text.
func (s *Services) checkInline(ctx context.Context, text string) error {
	if len(text) > maxInlineSettings {
		return fmt.Errorf("settings are larger than %d bytes", maxInlineSettings)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &obj); err != nil || obj == nil {
		return fmt.Errorf("settings must be a JSON object (a client resolves a file path itself)")
	}
	f := settings.Parse(settings.ScopeFlag, settings.FlagPath, []byte(text))
	// Every problem, one a line: a client lists them (`sxh --settings`
	// prints Claude Code's "These settings did not load" lines).
	var problems []string
	for _, d := range f.Diagnostics {
		if d.Severity == settings.SeverityError {
			problems = append(problems, "settings: "+d.String())
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	if mode, _ := f.Values[settings.KeyDefaultMode].(string); mode == string(permissions.ModeBypass) {
		caller, _ := CallerFrom(ctx)
		role := caller.Role
		if role == "" {
			role = caller.TransportRole
		}
		if !s.BypassAllowed(role) {
			return NewCodedError(codeDenied, "denied",
				"making bypassPermissions the default mode requires an admin attachment or the permissions.allow_bypass configuration")
		}
	}
	return nil
}

// FlagScopeConfig vets the profile and inline settings given at session
// creation and returns the session configuration that stores them. An
// explicit profile or settings object needs the approver role on the
// connection. Without a profile, the defaultProfile setting of the user
// (or managed) scope applies when that profile exists and is valid.
func (s *Services) FlagScopeConfig(ctx context.Context, workspace, profile string, inline json.RawMessage) (map[string]string, error) {
	m := s.settingsMod()
	hasInline := len(bytes.TrimSpace(inline)) > 0 && string(bytes.TrimSpace(inline)) != "null"
	if m == nil {
		if profile != "" || hasInline {
			return nil, ErrSettingsUnavailable
		}
		return nil, nil
	}
	if filepath.IsAbs(workspace) {
		workspace = filepath.Clean(workspace)
	}
	out := map[string]string{}
	if profile != "" || hasInline {
		if c, ok := CallerFrom(ctx); ok && c.TransportRole.Level() < attachment.Approver.Level() {
			return nil, NewCodedError(codeDenied, "denied", "approver role required to create a session with a profile or settings")
		}
	}
	if profile != "" {
		p, err := m.usableProfile(ctx, profile, workspace)
		if err != nil {
			var coded *CodedError
			if errors.As(err, &coded) || errors.Is(err, ErrNotFound) {
				return nil, err
			}
			return nil, invalidParams("profile: %s", err.Error())
		}
		if err := s.bypassProfileAllowed(ctx, p); err != nil {
			return nil, err
		}
		out[ConfigProfile] = profile
	} else if def, _ := m.store.Snapshot("", false).String(settings.KeyDefaultProf); def != "" {
		// (The user and managed files only: no trust lookup for sessions
		// that have nothing to do with profiles.)
		if _, err := m.usableProfile(ctx, def, workspace); err == nil {
			out[ConfigProfile] = def
		} else {
			s.log.Warn("settings: defaultProfile is not usable; the session starts without a profile", "profile", def, "err", err)
		}
	}
	if hasInline {
		var buf bytes.Buffer
		if err := json.Compact(&buf, inline); err != nil {
			return nil, invalidParams("settings must be a JSON object")
		}
		if err := s.checkInline(ctx, buf.String()); err != nil {
			var coded *CodedError
			if errors.As(err, &coded) {
				return nil, err
			}
			return nil, invalidParams("%s", err.Error())
		}
		if buf.String() != "{}" {
			out[ConfigSettings] = buf.String()
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// flagScopeChanged publishes settings.changed after session.configure
// changed a session's profile or inline settings.
func (s *Services) flagScopeChanged(ctx context.Context, before, after *session.Session, by string) {
	m := s.settingsMod()
	if m == nil || before == nil || after == nil {
		return
	}
	var scopes []string
	if before.Config[ConfigSettings] != after.Config[ConfigSettings] {
		scopes = append(scopes, string(settings.ScopeFlag))
	}
	if before.Config[ConfigManagedSettings] != after.Config[ConfigManagedSettings] {
		scopes = append(scopes, string(settings.ScopeManaged))
	}
	if before.Config[ConfigProfile] != after.Config[ConfigProfile] {
		scopes = append(scopes, string(settings.ScopeProfile))
	}
	if before.Config[ConfigSettingSources] != after.Config[ConfigSettingSources] {
		scopes = append(scopes, string(settings.ScopeUser), string(settings.ScopeProject), string(settings.ScopeLocal))
	}
	if len(scopes) == 0 {
		return
	}
	m.forget()
	snap := m.sessionSnapshot(ctx, after.ID, after.WorkspacePath)
	var files []string
	for _, f := range snap.Files {
		if f.Scope == settings.ScopeFlag || f.Scope == settings.ScopeProfile {
			files = append(files, f.Path)
		}
	}
	if files == nil {
		files = []string{}
	}
	m.publish(ctx, after.WorkspacePath, settingsChange{Scopes: scopes, Files: files, Reason: "profile", By: by, Session: after.ID})
	s.log.Info("settings: session flag scope changed", "session", after.ID, "profile", after.Config[ConfigProfile], "by", by)
}

// ProfileContext is where a profiles call looks: a session (its
// workspace) or a workspace path.
type ProfileContext struct {
	SessionID string
	Workspace string
}

func (s *Services) profileWorkspace(ctx context.Context, pc ProfileContext) (*settingsModule, string, string, error) {
	m := s.settingsMod()
	if m == nil {
		return nil, "", "", ErrSettingsUnavailable
	}
	ws, active := pc.Workspace, ""
	if pc.SessionID != "" {
		sess, err := s.SessionGet(ctx, pc.SessionID)
		if err != nil {
			return nil, "", "", err
		}
		ws, active = sess.WorkspacePath, m.selection(ctx, sess.ID).profile
	} else if ws != "" {
		if !filepath.IsAbs(ws) {
			return nil, "", "", invalidParams("workspace_path must be absolute")
		}
		ws = filepath.Clean(ws)
	}
	return m, ws, active, nil
}

// ProfileList is the result of Profiles.
type ProfileList struct {
	Workspace string
	Trusted   bool
	// Active is the session's active profile; Default the defaultProfile
	// setting.
	Active   string
	Default  string
	Profiles []settings.ProfileInfo
	// UserDir and ProjectDir are the profile directories.
	UserDir    string
	ProjectDir string
}

// Profiles lists the profiles available to a session or workspace.
func (s *Services) Profiles(ctx context.Context, pc ProfileContext) (*ProfileList, error) {
	m, ws, active, err := s.profileWorkspace(ctx, pc)
	if err != nil {
		return nil, err
	}
	trusted := m.trusted(ctx, ws)
	out := &ProfileList{Workspace: ws, Trusted: trusted, Active: active, UserDir: m.store.UserProfilesDir(),
		Profiles: m.store.Profiles(ws, trusted)}
	if ws != "" {
		out.ProjectDir = settings.ProjectProfilesDir(ws)
	}
	out.Default, _ = m.snapshot(ctx, ws).String(settings.KeyDefaultProf)
	return out, nil
}

// ProfileDetail is the result of ProfileGet.
type ProfileDetail struct {
	Info settings.ProfileInfo
	// Content is the file as stored.
	Content []byte
	// Effective is what the settings of the session (or workspace) would
	// be with this profile active. It is computed by name: for a user
	// profile shadowed by a project profile, the project profile.
	Effective *settings.Snapshot
	Active    bool
}

// ProfileGet returns one profile. scope "" resolves the name as a session
// does.
func (s *Services) ProfileGet(ctx context.Context, pc ProfileContext, name, scope string) (*ProfileDetail, error) {
	m, ws, active, err := s.profileWorkspace(ctx, pc)
	if err != nil {
		return nil, err
	}
	where, err := profileScope(scope, true)
	if err != nil {
		return nil, err
	}
	trusted := m.trusted(ctx, ws)
	p, err := m.store.Profile(name, where, ws, trusted)
	if err != nil {
		return nil, profileErr(err)
	}
	inline, sources := "", ""
	if pc.SessionID != "" {
		sel := m.selection(ctx, pc.SessionID)
		inline, sources = sel.inline, sel.sources
	}
	return &ProfileDetail{
		Info: p, Content: p.File.Data(), Active: active == name,
		Effective: m.store.SnapshotFor(settings.Request{Workspace: ws, Trusted: trusted, Inherited: m.inherited(ctx, ws), Profile: name, Inline: inline, Sources: sources}),
	}, nil
}

func profileScope(scope string, optional bool) (settings.Scope, error) {
	switch scope {
	case string(settings.ScopeUser):
		return settings.ScopeUser, nil
	case string(settings.ScopeProject):
		return settings.ScopeProject, nil
	case "":
		if optional {
			return "", nil
		}
	}
	return "", invalidParams("scope must be user or project")
}

func profileErr(err error) error {
	switch {
	case errors.Is(err, settings.ErrProfileNotFound):
		return fmt.Errorf("%w: %s", ErrNotFound, strings.TrimPrefix(err.Error(), "settings: "))
	case errors.Is(err, settings.ErrProfileName), errors.Is(err, settings.ErrInvalid), errors.Is(err, settings.ErrNoScope):
		return invalidParams("%s", strings.TrimPrefix(err.Error(), "settings: "))
	}
	return err
}

// ProfileSaveRequest is one profiles.save call. The route authorises the
// caller (approver on SessionID).
type ProfileSaveRequest struct {
	SessionID string
	Name      string
	Scope     string
	Content   json.RawMessage
	By        string
}

// ProfileSave validates and writes a profile through a session of the
// workspace. Refusals: the project scope of an untrusted workspace
// (untrusted_workspace); bypassPermissions as defaultMode in a project
// profile (invalid) or, in a user profile, without the right to select
// that mode (denied); any invalid key (invalid params, nothing written).
func (s *Services) ProfileSave(ctx context.Context, req ProfileSaveRequest) (settings.ProfileInfo, bool, error) {
	m, ws, _, err := s.profileWorkspace(ctx, ProfileContext{SessionID: req.SessionID})
	if err != nil {
		return settings.ProfileInfo{}, false, err
	}
	where, err := profileScope(req.Scope, false)
	if err != nil {
		return settings.ProfileInfo{}, false, err
	}
	if where == settings.ScopeProject && !m.trusted(ctx, ws) {
		return settings.ProfileInfo{}, false, NewCodedError(codeUntrustedWorkspace, "untrusted_workspace", map[string]any{"path": ws})
	}
	if settings.ValidProfileName(req.Name) {
		f := settings.CheckProfile(req.Name, where, req.Content)
		if mode, _ := f.Values[settings.KeyDefaultMode].(string); mode == string(permissions.ModeBypass) {
			caller, _ := CallerFrom(ctx)
			if !s.BypassAllowed(caller.Role) {
				return settings.ProfileInfo{}, false, NewCodedError(codeDenied, "denied",
					"a profile that makes bypassPermissions the default mode requires an admin attachment or the permissions.allow_bypass configuration")
			}
		}
	}
	_, created, err := m.store.SaveProfile(req.Name, where, ws, req.Content)
	if err != nil {
		return settings.ProfileInfo{}, false, profileErr(err)
	}
	s.log.Info("settings: profile saved", "profile", req.Name, "scope", where, "by", req.By, "session", req.SessionID)
	m.tick() // sessions using the profile hear about it now
	p, err := m.store.Profile(req.Name, where, ws, true)
	return p, created, profileErr(err)
}

// ProfileDelete removes a profile file. Sessions that use it keep the
// name and get no values from it (settings.get reports the problem).
func (s *Services) ProfileDelete(ctx context.Context, sessionID, name, scope, by string) (string, error) {
	m, ws, _, err := s.profileWorkspace(ctx, ProfileContext{SessionID: sessionID})
	if err != nil {
		return "", err
	}
	where, err := profileScope(scope, false)
	if err != nil {
		return "", err
	}
	if where == settings.ScopeProject && !m.trusted(ctx, ws) {
		return "", NewCodedError(codeUntrustedWorkspace, "untrusted_workspace", map[string]any{"path": ws})
	}
	path, err := m.store.DeleteProfile(name, where, ws)
	if err != nil {
		return "", profileErr(err)
	}
	s.log.Info("settings: profile deleted", "profile", name, "scope", where, "by", by, "session", sessionID)
	m.tick()
	return path, nil
}
