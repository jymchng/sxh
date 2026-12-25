package extmodule

import (
	"context"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
)

// allowManagedPermissionRulesOnly and the allowed-tools of commands and
// skills (Claude Code 2.1.337: getHonoredAllowedTools `U4t`,
// frontmatterToolGrantWithheldReason `Alr`, `H1`, `O`).
//
// With the managed setting on, only managed settings add allow rules, so
// the allowed-tools frontmatter of a command or skill grants nothing
// unless the organization answers for where it comes from:
//
//   - the managed folder (Claude Code's policySettings);
//   - sxh itself: bundled skills and built-in commands (Claude Code's
//     "bundled", "builtin", "built-in");
//   - a plugin of the built-in marketplace, of an official Anthropic
//     marketplace (the name is reserved for the anthropics repositories,
//     market.CheckName) or one that the managed settings enable (sxh's
//     managed plugin, market.ManagedEnabled; Claude Code: a marketplace
//     that the managed settings declare).
//
// Nothing else keeps its allowed-tools: the user's and the project's
// folders, a session's own skill directories, a skills-dir plugin, an
// MCP server's skills, and a --plugin-dir plugin that nobody at a
// terminal chose. Claude Code trusts an `inline` plugin where a person
// started it and not where a desktop host with its own policy runs it
// (`O`: `Lt(id)!==bwr && !(vl() && (HD() || cOe()?.allowManagedPermissionRulesOnly===!0))`).
// In sxh the daemon is another process than the one the person started,
// so a session plugin is trusted only for a directory listed in
// ConfigPluginDirsPerson, which the daemon takes from nobody but a
// client it saw at a terminal (session_plugins.go personDirsRewriter):
// the directories of CLAUDE_CODE_PLUGIN_DIRS, of an SDK host, of a
// remote client and of a session's own commands stay untrusted.
//
// Three places apply it. The session's view (withManagedGrants) empties
// AllowedTools of the others, so a rendered command, the skill list and
// a shell expansion carry none. The permission check is the one that
// decides: a turn's rules hold under the setting only where the daemon
// recorded them as trusted (turnSkill.trusted, commandTrust,
// permissions.WithTrustedCommandGrants), whatever a client sent.

// keyManagedRulesOnly is the managed setting.
const keyManagedRulesOnly = "allowManagedPermissionRulesOnly"

// managedRulesOnlyNote ends what the user is told (Claude Code's `Khs`).
const managedRulesOnlyNote = "permission rules are restricted to managed settings (allowManagedPermissionRulesOnly)"

// grantTrust answers which commands and skills of a snapshot keep their
// allowed-tools under the setting. The plugins are looked at when the
// first plugin skill asks.
type grantTrust struct {
	snap    *snapshot
	plugins map[string]bool
	// typed: the enabled plugins a person installed by typing their
	// name in a restricted session (typedPersonal), by name.
	typed map[string]bool
}

// typedPersonal reports a plugin that counts as the person's own under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG because its install was typed
// there (Claude Code's `S` "plugin" → `Tmn`): a marketplace plugin,
// not of one of Claude Code's own marketplaces, with the typed-install
// marker that the managed settings do not lift.
func typedPersonal(mk *market.Market, p *plugins.Plugin) bool {
	switch p.Marketplace {
	case "", plugins.SkillsDirMarketplace, plugins.InlineMarketplace, plugins.BuiltinMarketplace:
		return false
	}
	return !hooks.OfficialMarketplace(p.Marketplace) && mk.TypedInstall(p.ID())
}

// personal reports a plugin name whose commands and skills are the
// person's own under the restriction. Two enabled plugins of one name:
// the name does not say which, so it is personal when either is.
func (t *grantTrust) personal(name string) bool {
	if t == nil || t.snap == nil || name == "" {
		return false
	}
	if t.typed == nil {
		t.typed = map[string]bool{}
		mk := &market.Market{Settings: market.NewFileSettings("")}
		for _, e := range t.snap.plugins {
			if e.p == nil || e.status != "enabled" {
				continue
			}
			if typedPersonal(mk, e.p) {
				t.typed[e.p.Name] = true
			}
		}
	}
	return t.typed[name]
}

func (s *snapshot) grantTrust() *grantTrust { return &grantTrust{snap: s} }

// trustedPlugin reports a plugin whose commands and skills keep their
// allowed-tools.
func trustedPlugin(mk *market.Market, p *plugins.Plugin) bool {
	switch p.Marketplace {
	case "", plugins.SkillsDirMarketplace, plugins.InlineMarketplace:
		return false
	case plugins.BuiltinMarketplace:
		return true
	}
	return hooks.OfficialMarketplace(p.Marketplace) || mk.ManagedEnabled(p.ID())
}

// inlineUntrustedName is the one plugin name Claude Code never trusts
// as an inline plugin (`bwr`, "anthropic-skills@inline"): the name of
// Anthropic's own skills, which a plugin directory must not borrow.
const inlineUntrustedName = "anthropic-skills"

// personPlugin reports a session plugin (--plugin-dir) whose directory
// a person chose at a terminal: Claude Code's `inline` plugin outside a
// hosted entrypoint. A plugin of the project's or the user's plugin
// folders is never one, whatever its marketplace reads.
func personPlugin(e pluginEntry) bool {
	return e.person && e.p != nil && e.p.Scope == ScopeSession && e.p.Marketplace == "" && e.p.Name != inlineUntrustedName
}

func (t *grantTrust) plugin(name string) bool {
	if t.plugins == nil {
		t.plugins = map[string]bool{}
		mk := &market.Market{Settings: market.NewFileSettings("")}
		seen := map[string]bool{}
		for _, e := range t.snap.plugins {
			if e.p == nil || e.status != "enabled" {
				continue
			}
			// Two enabled plugins of one name (a session's own over an
			// installed one): the name alone does not say which one a
			// skill is from, so neither is trusted.
			t.plugins[e.p.Name] = !seen[e.p.Name] && (trustedPlugin(mk, e.p) || personPlugin(e))
			seen[e.p.Name] = true
		}
	}
	return t.plugins[name]
}

// holds reports whether the allowed-tools of a command or skill of that
// scope and source hold under the setting. An unknown source does not.
func (t *grantTrust) holds(scope extensions.Scope, source string) bool {
	if t == nil || t.snap == nil {
		return false
	}
	if name := pluginOf(source); name != "" {
		return t.plugin(name)
	}
	return scope == extensions.ScopeManaged || scope == extensions.ScopeBundled || source == extensions.SourceBundled
}

func (t *grantTrust) skill(sk extensions.Skill) bool {
	return sk.Untrusted == "" && t.holds(sk.Scope, sk.Source)
}

// managedRulesOnly reports the setting for a session.
func (m *Module) managedRulesOnly(ctx context.Context, sessionID string) bool {
	s := m.sessionSettings(ctx, sessionID)
	if s == nil {
		return false
	}
	on, _ := s.Bool(keyManagedRulesOnly)
	return on
}

// withManagedGrants is the last step of a session's view: under the
// setting, the commands and skills that do not keep their allowed-tools
// lose them (Withheld names them). The workspace snapshot is shared, so
// a changed view is a copy.
func (m *Module) withManagedGrants(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off {
		return snap
	}
	managedOnly, restrict := m.managedRulesOnly(ctx, sessionID), m.restrictPersonal(ctx, sessionID)
	if !managedOnly && !restrict {
		return snap
	}
	trust := snap.grantTrust()
	// why is Claude Code's frontmatterToolGrantWithheldReason: the
	// managed setting first, then the person's own files under
	// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (personal_config.go).
	why := func(held bool, scope extensions.Scope, source string) string {
		switch {
		case managedOnly && !held:
			return reasonManagedRulesOnly
		case restrict && (personalSource(scope, source) || trust.personal(pluginOf(source))):
			return reasonPersonalConfig
		}
		return ""
	}
	var cp *snapshot
	own := func() *snapshot {
		if cp == nil {
			c := *snap
			c.skills = append([]extensions.Skill(nil), snap.skills...)
			c.commands = append([]extensions.Command(nil), snap.commands...)
			cp = &c
		}
		return cp
	}
	for i, sk := range snap.skills {
		if len(sk.AllowedTools) == 0 {
			continue
		}
		if r := why(trust.skill(sk), sk.Scope, sk.Source); r != "" {
			c := own()
			c.skills[i].Withheld, c.skills[i].WithheldReason, c.skills[i].AllowedTools = sk.AllowedTools, r, nil
		}
	}
	for i, cmd := range snap.commands {
		if len(cmd.AllowedTools) == 0 {
			continue
		}
		if r := why(cmd.Untrusted == "" && trust.holds(cmd.Scope, cmd.Source), cmd.Scope, cmd.Source); r != "" {
			c := own()
			c.commands[i].Withheld, c.commands[i].WithheldReason, c.commands[i].AllowedTools = cmd.AllowedTools, r, nil
		}
	}
	if cp == nil {
		return snap
	}
	return cp
}

// grantSourceLabel is Claude Code's name of where a command or skill
// comes from in these messages (`D`, `aF`): the plugin, or "user",
// "project", "managed", "bundled", "mcp".
func grantSourceLabel(scope extensions.Scope, source string) string {
	if name := pluginOf(source); name != "" {
		return name
	}
	if scope == "" {
		return "unknown"
	}
	return string(scope)
}

// noteWithheld tells, once per session and command, that the
// allowed-tools of a command or skill are not applied (Claude Code logs
// "Ignoring allowed-tools … from /name (source): permission rules are
// restricted to managed settings (allowManagedPermissionRulesOnly)."
// when the command's tools are first asked for). It returns the
// "/name (source)" label, "" when nothing is withheld.
func (m *Module) noteWithheld(sessionID, name string, scope extensions.Scope, source string, withheld []string, reason string) string {
	if len(withheld) == 0 {
		return ""
	}
	label := "/" + name + " (" + grantSourceLabel(scope, source) + ")"
	if reason == reasonPersonalConfig {
		// Claude Code logs it and keeps it off the Status row, which
		// lists what the managed setting ignored.
		m.mu.Lock()
		if m.withheldPersonal == nil {
			m.withheldPersonal = map[string]bool{}
		}
		seen := m.withheldPersonal[sessionID+"\x00"+label]
		m.withheldPersonal[sessionID+"\x00"+label] = true
		m.mu.Unlock()
		if !seen && m.app != nil {
			m.app.Logger().Warn("Ignoring allowed-tools "+strings.Join(withheld, ", ")+" from "+label+": "+personalConfigNote+".", "session", sessionID)
		}
		return label
	}
	m.mu.Lock()
	if m.withheld == nil {
		m.withheld = map[string][]string{}
	}
	seen := slices.Contains(m.withheld[sessionID], label)
	if !seen {
		m.withheld[sessionID] = append(m.withheld[sessionID], label)
	}
	m.mu.Unlock()
	if !seen && m.app != nil {
		m.app.Logger().Warn("Ignoring allowed-tools "+strings.Join(withheld, ", ")+" from "+label+": "+managedRulesOnlyNote+".", "session", sessionID)
	}
	return label
}

// WithheldGrants lists the "/name (source)" of the commands and skills
// whose allowed-tools a session did not apply (Claude Code's
// getIgnoredFrontmatterToolGrants, the Status row "allowed-tools ignored
// this session").
func (m *Module) WithheldGrants(sessionID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.withheld[sessionID]...)
}

// builtinCommandGrants are the allowed-tools of the built-in commands
// whose prompt a client builds itself and submits as a command turn:
// /statusline (internal/tui/app/cmd_statusline.go
// statuslineAllowedTools; keep the two in step: a rule that differs is
// not trusted) and /team-onboarding (commands.builtin_prompt).
var builtinCommandGrants = map[string][]string{
	"statusline":      {"Agent", "Read(~/**)", "Edit(~/.sxh/settings.json)"},
	"team-onboarding": onboardingTools,
}

// commandTrust implements application.CommandTrustFunc: the
// allowed-tools that the commands and skills of those names keep under
// the setting, whether it is on or not. A name of the session's view
// wins over a built-in command of that name.
func (m *Module) commandTrust(ctx context.Context, sessionID string, names []string) []string {
	snap := m.sessionView(ctx, sessionID)
	var out []string
	trust := (*grantTrust)(nil)
	if snap != nil && !snap.off {
		trust = snap.grantTrust()
	}
	for _, name := range names {
		if trust != nil {
			if sk, ok := snap.skill(name); ok {
				if trust.skill(sk) {
					out = append(out, sk.AllowedTools...)
				}
				continue
			}
			if c, ok := snap.command(name); ok {
				if c.Untrusted == "" && trust.holds(c.Scope, c.Source) {
					out = append(out, c.AllowedTools...)
				}
				continue
			}
		}
		out = append(out, builtinCommandGrants[name]...)
	}
	return out
}

// trustedGrants returns those of a skill's allowed-tools that hold under
// the setting in a session: all of them or none.
func (m *Module) trustedGrants(snap *snapshot, sk extensions.Skill) []string {
	if len(sk.AllowedTools) == 0 || snap == nil || snap.off || !snap.grantTrust().skill(sk) {
		return nil
	}
	return sk.AllowedTools
}
