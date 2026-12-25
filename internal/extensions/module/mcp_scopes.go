package extmodule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcpsettings"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/settings"
)

// The MCP server set of a session, as Claude Code 2.1.337 builds it
// (docs/extensions.md, "MCP servers"):
//
//	plugin < user < project (.mcp.json, approved) < local < managed < dynamic
//
// user and local servers are in ~/.sxh.json (written by "sxh mcp add"),
// read at every load: a server added while the daemon runs is picked up
// without a restart. managed-mcp.json, when it exists, has exclusive
// control. The dynamic scope is carried by the session.

// Session configuration keys of the dynamic scope (session.configure;
// feature "mcp_dynamic_config").
const (
	// ConfigMCPConfig holds the servers of --mcp-config: the JSON text of
	// {"mcpServers": {name: entry}} ("" = none).
	ConfigMCPConfig = "mcp_config"
	// ConfigStrictMCP is --strict-mcp-config: "true" makes the session
	// use only the servers of ConfigMCPConfig.
	ConfigStrictMCP = "strict_mcp_config"
	// ConfigMCPNonInteractive marks a session that no person watches
	// ("sxh -p"): as in Claude Code, the .mcp.json servers that still
	// wait for approval are used without asking.
	ConfigMCPNonInteractive = "mcp_non_interactive"
)

// maxMCPConfig bounds a session's dynamic server document.
const maxMCPConfig = 1 << 20

// mcpSel is what a session adds to its workspace's server set.
type mcpSel struct {
	dynamic string // ConfigMCPConfig
	strict  bool
	// nonInteractive: a session nobody watches ("sxh -p"). As Claude
	// Code's print mode, it skips the trust dialog (the project's
	// .mcp.json is read in an untrusted folder) and uses the pending
	// .mcp.json servers without asking.
	nonInteractive bool
	// ignoreTrust: --ignore-persisted-trust (session config
	// ignore_persisted_trust). In a non-interactive session it is Claude
	// Code's J_: the folder reads as untrusted whatever was recorded, and
	// pending .mcp.json servers stay pending.
	ignoreTrust bool
	// bypass: bypassPermissions mode; pending .mcp.json servers are used
	// without asking when skipDangerousModePermissionPrompt is set.
	bypass bool
	// noProjectSettings: setting_sources leaves the project settings
	// out; then nothing is approved without asking.
	noProjectSettings bool
	// noUserSettings: setting_sources leaves the user settings out; the
	// user's skills, commands, plugins and hooks then stay out too, as
	// the project's do under noProjectSettings (Claude Code's
	// --setting-sources).
	noUserSettings bool
	// noLocalSettings: setting_sources leaves the local settings out.
	noLocalSettings bool
	// reduced is application.ConfigReducedMode: "bare" or "safe".
	reduced string
	// inheritedNoProject: noProjectSettings comes from an ancestor.
	inheritedNoProject bool
	// plugins and pluginsNoMCP are the session's own plugin
	// directories (ConfigPluginDirs, ConfigPluginDirsNoMCP).
	plugins, pluginsNoMCP string
	// pluginsPerson is ConfigPluginDirsPerson of the session the
	// plugin directories come from.
	pluginsPerson string
	// restrictPersonal: CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG holds for
	// the session (personal_config.go); set by selection, not selOf.
	restrictPersonal bool
	// configRoot: the project configuration comes from a project
	// configuration root (--project-config-root); then a linked git
	// worktree does not fall back to the main checkout's skills,
	// commands and agents (Claude Code's gr() !== null).
	configRoot bool
	// managedHooks: only managed plugins' hooks may run in the session
	// and managed pluginRedirects is set, so a redirected managed
	// plugin may keep its old id there (plugin_redirects.go).
	managedHooks bool
}

// personText and restrictText add the person's plugin directories and
// the personal-config restriction to a variant only when set, so the
// variants of every other session stay what they were. Both change
// what a snapshot grants: two sessions that differ in one never share a
// snapshot.
func personText(dirs string) string {
	if dirs == "" {
		return ""
	}
	return "\x00person\x00" + dirs
}

func restrictText(on bool) string {
	if !on {
		return ""
	}
	return "\x00restrict-personal"
}

// variant names the selection ("" = the workspace's own server set).
func (s mcpSel) variant() string {
	if s == (mcpSel{}) {
		return ""
	}
	sum := sha256.Sum256([]byte(s.dynamic + "\x00" + boolText(s.strict) + "\x00" + boolText(s.nonInteractive) + boolText(s.ignoreTrust) + boolText(s.bypass) + boolText(s.noProjectSettings) + "\x00" + s.plugins + "\x00" + s.pluginsNoMCP + "\x00" + boolText(s.noUserSettings) + boolText(s.noLocalSettings) + s.reduced + "\x00" + boolText(s.configRoot) + managedHooksText(s.managedHooks) + personText(s.pluginsPerson) + restrictText(s.restrictPersonal)))
	return hex.EncodeToString(sum[:8])
}

// autoApprove reports that the session uses pending .mcp.json servers
// without asking (Claude Code's y0t: print mode, or bypassPermissions
// with skipDangerousModePermissionPrompt; only when the project
// settings are a loaded source).
func (s mcpSel) autoApprove(skipDangerous bool) bool {
	if s.nonInteractive && s.ignoreTrust {
		return false // Claude Code's J_: nothing is approved without asking
	}
	return !s.noProjectSettings && (s.nonInteractive || (s.bypass && skipDangerous))
}

// runTrusted reports a session that treats its folder as trusted
// without a recorded decision: Claude Code's print mode skips the trust
// dialog (Sg: a non-interactive session is trusted), unless
// --ignore-persisted-trust is given.
func (s mcpSel) runTrusted() bool { return s.nonInteractive && !s.ignoreTrust }

// trustIgnored reports a non-interactive session with
// --ignore-persisted-trust: a recorded trust decision is ignored.
func (s mcpSel) trustIgnored() bool { return s.nonInteractive && s.ignoreTrust }

// projectSource reports that setting_sources ("" = all) includes the
// project settings.
func projectSource(sources string) bool {
	if strings.TrimSpace(sources) == "" {
		return true
	}
	for _, p := range strings.Split(sources, ",") {
		if strings.TrimSpace(p) == "project" {
			return true
		}
	}
	return false
}

func boolText(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func selOf(cfg map[string]string) (mcpSel, bool) {
	sel := mcpSel{
		dynamic:           cfg[ConfigMCPConfig],
		strict:            cfg[ConfigStrictMCP] == "true",
		nonInteractive:    cfg[ConfigMCPNonInteractive] == "true",
		ignoreTrust:       cfg[application.ConfigIgnoreTrust] == "true",
		bypass:            cfg[application.ConfigPermissionMode] == "bypassPermissions",
		noProjectSettings: !projectSource(cfg[application.ConfigSettingSources]),
		noUserSettings:    !application.SourceEnabled(cfg[application.ConfigSettingSources], "user"),
		noLocalSettings:   !application.SourceEnabled(cfg[application.ConfigSettingSources], "local"),
		reduced:           cfg[application.ConfigReducedMode],
		plugins:           cfg[ConfigPluginDirs],
		pluginsNoMCP:      cfg[ConfigPluginDirsNoMCP],
		pluginsPerson:     cfg[ConfigPluginDirsPerson],
	}
	_, a := cfg[ConfigMCPConfig]
	_, b := cfg[ConfigStrictMCP]
	return sel, a || b || sel.plugins != "" || sel.pluginsNoMCP != ""
}

type selAnswer struct {
	// own is the session's own selection (selOf of its config) the
	// answer was worked out from.
	own mcpSel
	sel mcpSel
	at  time.Time
}

// fresh reports that a cached answer still holds for a session whose
// own config gives own. The session's own keys are compared, not only
// the age: session.configure drops the answer through an event
// listener (dropSelection), which runs after the call has returned, and
// a view in flight may store an answer worked out from the config
// before the change; the session's next view must still see the new
// keys (reduced_mode, setting_sources, ...).
func (c selAnswer) fresh(own mcpSel, now time.Time) bool {
	return c.own == own && now.Sub(c.at) < time.Second
}

// selection returns the dynamic scope of a session: its own keys, else
// those of the nearest ancestor that has them (subagents use their
// parent's servers).
func (m *Module) selection(ctx context.Context, sessionID string, cfg map[string]string) mcpSel {
	sel := m.inheritedSelection(ctx, sessionID, cfg)
	// A subagent's own servers (its definition's mcpServers).
	sel.dynamic = withAgentServers(sel.dynamic, cfg[application.ConfigAgentMCPServers])
	sel.managedHooks = m.redirectHookPolicy(ctx, sessionID, sel) // plugin_redirects.go
	sel.restrictPersonal = m.restrictPersonal(ctx, sessionID)    // personal_config.go
	return sel
}

func (m *Module) inheritedSelection(ctx context.Context, sessionID string, cfg map[string]string) mcpSel {
	sel, own := selOf(cfg)
	if own || sessionID == "" {
		return sel
	}
	m.mu.Lock()
	c, ok := m.sels[sessionID]
	m.mu.Unlock()
	if ok && c.fresh(sel, time.Now()) {
		return c.sel
	}
	out := sel
	if sess, err := m.app.SessionGet(ctx, sessionID); err == nil {
		id := sess.ParentSessionID
		for depth := 0; id != "" && depth < 16; depth++ {
			parent, err := m.app.SessionGet(ctx, id)
			if err != nil {
				break
			}
			psel, has := selOf(parent.Config)
			// A subagent of a non-interactive run is one too.
			out.nonInteractive = out.nonInteractive || psel.nonInteractive
			out.ignoreTrust = out.ignoreTrust || psel.ignoreTrust
			// A subagent of a reduced or source-limited run is one too.
			if out.reduced == "" {
				out.reduced = psel.reduced
			}
			out.noUserSettings = out.noUserSettings || psel.noUserSettings
			out.noLocalSettings = out.noLocalSettings || psel.noLocalSettings
			if psel.noProjectSettings {
				out.noProjectSettings, out.inheritedNoProject = true, true
			}
			if has {
				out.dynamic, out.strict = psel.dynamic, psel.strict
				out.plugins, out.pluginsNoMCP = psel.plugins, psel.pluginsNoMCP
				// The person's choice goes with the directories it
				// names, never from another session of the tree.
				out.pluginsPerson = psel.pluginsPerson
				break
			}
			id = parent.ParentSessionID
		}
	}
	m.mu.Lock()
	if m.sels == nil || len(m.sels) > 4096 {
		m.sels = map[string]selAnswer{}
	}
	m.sels[sessionID] = selAnswer{own: sel, sel: out, at: time.Now()}
	m.mu.Unlock()
	return out
}

func approver(ctx context.Context) bool {
	c, ok := application.CallerFrom(ctx)
	if !ok {
		return true // internal call
	}
	return c.Role.Level() >= attachment.Approver.Level()
}

// registerMCPConfig makes the dynamic scope settable through
// session.configure.
func (m *Module) registerMCPConfig(s *application.Services) {
	forget := func() {
		m.mu.Lock()
		m.sels = map[string]selAnswer{}
		m.mu.Unlock()
	}
	s.RegisterConfigValidator(ConfigMCPConfig, func(ctx context.Context, c application.ConfigCheck) error {
		forget()
		if c.Value == "" {
			return nil
		}
		// A stdio server is a program the daemon starts: the right to
		// add one is the right to approve what the session runs.
		if !approver(ctx) {
			return application.NewCodedError(codeDenied, "denied", "approver role required to give a session MCP servers")
		}
		if len(c.Value) > maxMCPConfig {
			return errors.New("the MCP configuration is larger than 1 MiB")
		}
		defs, diags := mcp.ParseConfigDocument([]byte(c.Value), mcp.ScopeDynamic, "command line")
		for _, d := range diags {
			if d.Fatal {
				msg := d.Message
				if d.Path != "" {
					msg = d.Path + ": " + msg
				}
				return application.NewCodedError(-32602, "invalid params", "Invalid MCP configuration: "+msg)
			}
		}
		if _, present := m.mcpStore(c.Session.WorkspacePath).EnterprisePresent(); present && len(defs) > 0 {
			return application.NewCodedError(codeDenied, "denied", mcp.ErrDynamicWithEnterprise.Error())
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigStrictMCP, func(ctx context.Context, c application.ConfigCheck) error {
		forget()
		switch c.Value {
		case "", "false":
			return nil
		case "true":
			if _, present := m.mcpStore(c.Session.WorkspacePath).EnterprisePresent(); present {
				return application.NewCodedError(codeDenied, "denied", mcp.ErrStrictWithEnterprise.Error())
			}
			return nil
		}
		return application.NewCodedError(-32602, "invalid params", `strict_mcp_config must be true or false`)
	})
	s.RegisterConfigValidator(ConfigMCPNonInteractive, func(ctx context.Context, c application.ConfigCheck) error {
		forget()
		switch c.Value {
		case "", "false":
			return nil
		case "true":
			// It approves the project's pending servers for the session.
			if !approver(ctx) {
				return application.NewCodedError(codeDenied, "denied", "approver role required: a non-interactive session uses the project's MCP servers without asking")
			}
			return nil
		}
		return application.NewCodedError(-32602, "invalid params", `mcp_non_interactive must be true or false`)
	})
}

// mcpFiles reads the server files of a project for the daemon.
type mcpFiles struct{ *mcp.Store }

// EnterprisePresent reports managed-mcp.json.
func (f mcpFiles) EnterprisePresent() ([]mcp.Definition, bool) {
	defs, _, present := f.Enterprise()
	return defs, present
}

func (m *Module) mcpStore(workspace string) mcpFiles {
	return mcpFiles{&mcp.Store{Home: m.Home, Project: filepath.Clean(workspace), ManagedDir: m.ManagedMCPDir}}
}

// mcpSettings reads the MCP keys of the workspace's settings (zero
// values in a daemon without the settings module).
func (m *Module) mcpSettings(ctx context.Context, workspace string) (mcpsettings.Values, bool) {
	snap, err := m.app.Settings(ctx, workspace)
	if err != nil {
		return mcpsettings.Values{}, false
	}
	return mcpsettings.Read(snap), true
}

// localMCPGate is the disableLocalMcpServers check of the workspace's
// settings (nil: off, or no settings module).
func (m *Module) localMCPGate(ctx context.Context, workspace string) func(mcp.Resolved) bool {
	snap, err := m.app.Settings(ctx, workspace)
	if err != nil {
		return nil
	}
	return localMCPGate(snap)
}

// loadServers builds the MCP server set of a snapshot.
func (m *Module) loadServers(ctx context.Context, snap *snapshot, sel mcpSel, enabled []*plugins.Plugin) {
	workspace := snap.workspace
	problem := func(path, msg string) {
		snap.problems = append(snap.problems, extensions.Problem{Path: path, Message: msg})
	}
	st := m.mcpStore(workspace)
	report := func(diags []mcp.Diagnostic) {
		for _, d := range diags {
			msg := d.Message
			if d.Path != "" {
				msg = d.Path + ": " + msg
			}
			problem(d.File, msg)
		}
	}
	// Bare mode connects only the command line's servers, and safe mode
	// none (Claude Code's reasons an MCP configuration is ignored).
	in := mcp.Inputs{Strict: sel.strict || sel.reduced != "", Files: map[string]string{
		mcp.ScopeUser: st.GlobalPath(), mcp.ScopeLocal: st.DescribeFile(mcp.ScopeLocal), mcp.ScopeProject: mcp.ProjectFilePath(workspace),
		mcp.ScopeEnterprise: st.EnterprisePath(), mcp.ScopeManaged: mcpsettings.ManagedSourceLabel, mcp.ScopeDynamic: "--mcp-config",
	}}
	values, haveSettings := m.mcpSettings(ctx, workspace)
	// strictPluginOnlyCustomization locking MCP (Claude Code's
	// Hd("mcp")): the user, project and local scopes are left out, and
	// so are the warnings about them; their errors still show.
	userScopes := func(diags []mcp.Diagnostic) {
		if !values.Locked {
			report(diags)
			return
		}
		for _, d := range diags {
			if d.Fatal {
				report([]mcp.Diagnostic{d})
			}
		}
	}
	var diags []mcp.Diagnostic
	in.User, diags = st.User()
	userScopes(diags)
	// Servers given in process (tests, embedders) rank with the plugin
	// servers. The configuration also carries the user scope of
	// ~/.sxh.json: those names are already in in.User.
	inUser := map[string]bool{}
	for _, d := range in.User {
		inUser[d.Name] = true
	}
	for _, c := range mcp.FromConfig(m.cfg.MCP.Servers) {
		if !inUser[c.Name] {
			in.Plugin = append(in.Plugin, c)
		}
	}
	if workspace != "" {
		in.Local, diags = st.Local()
		userScopes(diags)
	}
	report(values.Diagnostics)
	in.Policy, in.Managed = values.Policy, values.Managed
	choices := st.Choices()
	in.Off = map[string]bool{}
	for _, n := range choices.Off {
		in.Off[n] = true
	}
	// A non-interactive session treats the folder as trusted, as
	// Claude Code's print mode skips the trust dialog (load sets
	// snap.trusted for it).
	// --setting-sources without "project" leaves .mcp.json out, as
	// Claude Code does.
	if snap.trusted && !sel.noProjectSettings {
		in.Project, diags = st.ProjectScope()
		userScopes(diags)
		in.Approval = func(name string) string {
			a := mcp.Pending
			if haveSettings {
				a = values.Approval(name)
			}
			// The project's keys of the global file (the place of older
			// versions, and of a daemon without settings files).
			if a != mcp.Rejected && contains(choices.Disabled, name) {
				a = mcp.Rejected
			}
			if a == mcp.Pending && (choices.EnableAll || contains(choices.Enabled, name)) {
				a = mcp.Approved
			}
			// Claude Code (y0t): a pending server is approved without
			// asking in print mode, or in bypassPermissions mode with
			// skipDangerousModePermissionPrompt, when the project
			// settings are a loaded source.
			if a == mcp.Pending && sel.autoApprove(values.SkipDangerous) {
				a = mcp.Approved
			}
			return a
		}
	}
	if values.Locked {
		in.User, in.Local, in.Project = nil, nil, nil
	}
	in.Enterprise, diags, in.EnterprisePresent = st.Enterprise()
	report(diags)
	if in.EnterprisePresent && (sel.dynamic != "" || sel.strict) {
		problem("--mcp-config", "an enterprise MCP config (managed-mcp.json) is present and has exclusive control over MCP servers; the servers of --mcp-config are ignored")
	}
	if sel.dynamic != "" && sel.reduced != application.ReducedSafe {
		in.Dynamic, diags = mcp.ParseConfigDocument([]byte(sel.dynamic), mcp.ScopeDynamic, "command line")
		report(diags)
	}
	pluginConfigs := m.pluginConfigs(ctx, workspace)
	for _, p := range enabled {
		// Enabling the plugin (bound to its digest) is the approval.
		servers, probs := plugins.ResolveBundles(p, pluginConfigs)
		for _, pr := range probs {
			problem(pr.Path, pr.Message)
		}
		in.Plugin = append(in.Plugin, servers...)
	}
	res := mcp.Resolve(in)
	if gate := m.localMCPGate(ctx, workspace); gate != nil {
		kept := res.Servers[:0]
		for _, s := range res.Servers {
			if gate(s) {
				kept = append(kept, s)
			} else {
				res.Blocked = append(res.Blocked, s.Name)
			}
		}
		res.Servers = kept
	}
	for _, name := range res.Blocked {
		problem("settings", "MCP server "+name+" is blocked by your organization's policy (allowedMcpServers / deniedMcpServers)")
	}
	for _, sh := range res.Shadowed {
		scope, name, _ := strings.Cut(sh, ":")
		problem(in.Files[scope], "MCP server "+name+" ("+scope+") is replaced by a server of the same name in a stronger scope")
	}
	for _, s := range res.Servers {
		if len(s.Missing) > 0 && s.State == "" {
			// Reported above; the server still starts, as in Claude Code.
		}
		approval, enabledFlag := approvalNotRequired, true
		if s.Scope == mcp.ScopeProject {
			approval = approvalApproved
		}
		switch s.State {
		case mcp.StatePending:
			approval = approvalPending
		case mcp.StateRejected:
			approval = approvalDenied
		case mcp.StateDisabled:
			enabledFlag = false
		}
		// A headersHelper is a shell command; one written in the
		// workspace's configuration (local or project scope) runs only
		// where the workspace's trust is persisted, as in Claude Code.
		if s.HeadersHelper != "" && !snap.trusted && (s.Scope == mcp.ScopeLocal || s.Scope == mcp.ScopeProject) {
			s.HeadersHelperRefused = "this workspace has no persisted trust, so add the server at user scope or in a managed MCP config instead"
			problem(s.Source, "MCP server "+s.Name+": headersHelper not run: "+s.HeadersHelperRefused)
		}
		if !supportedName(s.Name) {
			problem(s.Source, "MCP server "+s.Name+" is not used: its name cannot be part of a tool name (letters, digits, '-' and '_'; no \"__\")")
			continue
		}
		snap.servers = append(snap.servers, newServerEntry(s.ServerConfig, approval, enabledFlag))
	}
}

func supportedName(name string) bool {
	if name == "" || len(name) > 64 || strings.Contains(name, "__") {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ---- decisions ----

// settingsList applies one list operation to the local settings file of
// a session's workspace.
func (m *Module) settingsLocal(ctx context.Context, sessionID, key string, op settings.Op, value any) error {
	raw, _ := json.Marshal(value)
	_, _, err := m.app.SettingsUpdate(ctx, application.SettingsUpdateRequest{
		SessionID: sessionID, Scope: string(settings.ScopeLocal), Key: key, Op: string(op), Value: raw, By: by(ctx),
	})
	return err
}

// storeApproval records the decision on a .mcp.json server where Claude
// Code records it: the local settings file of the project
// (enabledMcpjsonServers, disabledMcpjsonServers and, for "all",
// enableAllProjectMcpServers). A daemon without settings files keeps the
// same keys in the project's entry of the global file. where names the
// file written.
func (m *Module) storeApproval(ctx context.Context, sessionID, workspace, name string, approved, all bool) (where string, err error) {
	st := m.mcpStore(workspace)
	if _, ok := m.mcpSettings(ctx, workspace); ok {
		add, drop := mcpsettings.KeyEnabled, mcpsettings.KeyDisabled
		if !approved {
			add, drop = drop, add
		}
		values, _ := m.mcpSettings(ctx, workspace)
		if contains(values.Enabled, name) || contains(values.Disabled, name) {
			// A previous decision in the local file is replaced.
			_ = m.settingsLocal(ctx, sessionID, drop, settings.OpRemove, []string{name})
		}
		if err := m.settingsLocal(ctx, sessionID, add, settings.OpAdd, []string{name}); err != nil {
			return "", err
		}
		if all {
			if err := m.settingsLocal(ctx, sessionID, mcpsettings.KeyEnableAll, settings.OpSet, true); err != nil {
				return "", err
			}
		}
		// The same decision left in the global file by an older version
		// must not contradict the new one.
		_ = st.SetProjectChoice(name, approved, false, true)
		return settings.LocalPath(workspace), nil
	}
	if !st.Home.Valid() {
		return "", conflict("no settings files and no global state file: the decision cannot be stored")
	}
	return st.GlobalPath(), st.SetProjectChoice(name, approved, all, false)
}

// ResetProjectChoices implements mcp.reset_project_choices: the stored
// approvals and rejections of the project's .mcp.json servers are
// removed from the local settings file and from the global file, as
// "sxh mcp reset-project-choices" does.
func (m *Module) ResetProjectChoices(ctx context.Context, sessionID string) (map[string]any, error) {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return nil, err
	}
	st := m.mcpStore(snap.workspace)
	if st.Home.Valid() {
		if err := st.ResetProjectChoices(); err != nil {
			return nil, err
		}
	}
	if values, ok := m.mcpSettings(ctx, snap.workspace); ok && values.LocalHas {
		for _, key := range []string{mcpsettings.KeyEnabled, mcpsettings.KeyDisabled, mcpsettings.KeyEnableAll} {
			if err := m.settingsLocal(ctx, sessionID, key, settings.OpUnset, nil); err != nil && !errors.Is(err, settings.ErrUnknownKey) {
				return nil, err
			}
		}
	}
	m.mu.Lock()
	for k := range m.announced {
		if strings.HasPrefix(k, sessionID+"\x00") {
			delete(m.announced, k)
		}
	}
	m.mu.Unlock()
	snap = m.decisionChanged(ctx, sessionID, snap.workspace, "mcp_approval")
	pending := 0
	for _, e := range snap.servers {
		if e.gate == "pending_approval" {
			pending++
		}
	}
	return map[string]any{"workspace": snap.workspace, "pending": pending}, nil
}

// ---- hot pickup ----

// watchInterval is how often the files of the MCP scopes are checked
// for a change while sessions use a workspace.
var watchInterval = 2 * time.Second

// SetWatchInterval changes the check interval (tests).
func SetWatchInterval(d time.Duration) { watchInterval = d }

func stamp(path string) string {
	if path == "" {
		return ""
	}
	st, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return st.ModTime().String() + "/" + strconv.FormatInt(st.Size(), 10)
}

// watchMCPFiles tells the sessions of a workspace when ~/.sxh.json, a
// .mcp.json or managed-mcp.json changed: the workspace is rescanned, so
// a server added with "sxh mcp add" appears (and one removed stops)
// without a daemon restart.
func (m *Module) watchMCPFiles(ctx context.Context) {
	seen := map[string]string{}
	t := time.NewTicker(watchInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return
		}
		wss := map[string]bool{}
		for key, ids := range m.sessions {
			if len(ids) > 0 {
				wss[mcp.WorkspaceDir(key)] = true
			}
		}
		m.mu.Unlock()
		for ws := range wss {
			st := m.mcpStore(ws)
			sig := stamp(st.GlobalPath()) + "|" + stamp(st.EnterprisePath())
			for _, p := range st.ProjectFiles() {
				sig += "|" + stamp(p)
			}
			prev, known := seen[ws]
			seen[ws] = sig
			if !known || prev == sig {
				continue
			}
			m.invalidate(ws)
			m.notifyWorkspace(ctx, ws, "mcp_config")
		}
		for ws := range seen {
			if !wss[ws] {
				delete(seen, ws)
			}
		}
	}
}

// dropSelection forgets a session's cached selection when its
// configuration changes (session.configure): a view made just before,
// as the mods' load at attach makes one, must not outlive it.
func (m *Module) dropSelection(_ context.Context, env events.Envelope) {
	m.mu.Lock()
	delete(m.sels, env.SessionID)
	m.mu.Unlock()
}

// codeDenied is the protocol's "denied" (-32004, docs/protocol.md).
// These refusals carried -32003, the timeout code.
const codeDenied = -32004
