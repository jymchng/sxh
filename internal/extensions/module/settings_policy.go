package extmodule

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

// Settings keys this area acts on (Claude Code 2.1.337).
const (
	keyDisableAllHooks            = "disableAllHooks"
	keyAllowManagedHooksOnly      = "allowManagedHooksOnly"
	keySkillOverrides             = "skillOverrides"
	keyDisableSkillShellExecution = "disableSkillShellExecution"
	keySkillListingMaxDescChars   = "skillListingMaxDescChars"
	keySkillListingBudgetFraction = "skillListingBudgetFraction"
	// envSkillListingBudget replaces the listing budget (characters), as
	// in Claude Code: the session's settings env, then the daemon's.
	envSkillListingBudget = "SLASH_COMMAND_TOOL_CHAR_BUDGET"
)

// Hook policies of a session's settings.
const (
	hooksAll         = ""        // every hook runs
	hooksManagedOnly = "managed" // only managed-settings hooks run
	hooksNone        = "none"    // no hook runs
)

// sessionSettings returns the merged settings of a session (nil when the
// daemon runs without the settings module or the session is gone).
// Inside the building of one view (viewFor) it is read once
// (withViewSettings, PERF-DMN-02).
func (m *Module) sessionSettings(ctx context.Context, sessionID string) *settings.Snapshot {
	if sessionID == "" {
		return nil
	}
	if v, ok := ctx.Value(viewSettingsKey{}).(*viewSettings); ok && v.sessionID == sessionID {
		return v.snap
	}
	snap, err := m.app.SettingsForSession(ctx, sessionID)
	if err != nil {
		return nil
	}
	return snap
}

type viewSettingsKey struct{}

type viewSettings struct {
	sessionID string
	snap      *settings.Snapshot
}

// withViewSettings reads a session's settings once for the steps that
// build one view of it: each step asked for them again, the bundled
// skills once per skill (docs/perf/research/daemon.md §2.2).
func (m *Module) withViewSettings(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, viewSettingsKey{}, &viewSettings{sessionID: sessionID, snap: m.sessionSettings(ctx, sessionID)})
}

// hookPolicy decides which hooks run, as Claude Code 2.1.337 does:
//
//   - disableAllHooks set to true by the managed settings: no hook runs;
//   - allowManagedHooksOnly (managed settings only): only the hooks of
//     the managed settings run, and those of plugins that managed
//     enabledPlugins enables (filterHooks, Claude Code 2.1.353: "only
//     hooks from managed settings and from plugins that managed settings
//     enable run");
//   - disableAllHooks true in any other settings (user, project, local,
//     --settings): the user's hooks are off and only managed hooks run.
//     Since 2.1.353 true in the user settings is not undone by false in
//     the project's settings file (userGuardedBool).
func hookPolicy(s *settings.Snapshot) string {
	if s == nil {
		return hooksAll
	}
	if e := s.Entry(keyDisableAllHooks); e != nil && e.ByScope[settings.ScopeManaged] == true {
		return hooksNone
	}
	if e := s.Entry(keyAllowManagedHooksOnly); e != nil && e.ByScope[settings.ScopeManaged] == true {
		return hooksManagedOnly
	}
	if userGuardedBool(s, keyDisableAllHooks, true) {
		return hooksManagedOnly
	}
	return hooksAll
}

// userGuardedBool reads a boolean setting whose restricting value in
// the user settings is not undone by the project's settings file, as in
// Claude Code 2.1.353 (disableAllHooks and disableSkillShellExecution
// true, skipWebFetchPreflight false): the project file is passed over
// when the user file sets that value. The local file, the flag settings
// and the managed settings still win over the user file. Measured over
// the 81 combinations of unset, true and false in the four sources
// (docs/cc-parity/captures/cc-2.1.353/user-over-project/).
func userGuardedBool(s *settings.Snapshot, key string, restricting bool) bool {
	e := s.Entry(key)
	if e == nil || !e.Set {
		return false
	}
	if u, ok := e.ByScope[settings.ScopeUser].(bool); ok && u == restricting && e.Scope == settings.ScopeProject {
		return restricting
	}
	v, _ := e.Value.(bool)
	return v
}

// hooksOffBy says which settings set disableAllHooks: "managed", or
// "settings" for any other, or "" when none does.
func hooksOffBy(s *settings.Snapshot) string {
	if e := s.Entry(keyDisableAllHooks); e != nil && e.ByScope[settings.ScopeManaged] == true {
		return "managed"
	}
	if userGuardedBool(s, keyDisableAllHooks, true) {
		return "settings"
	}
	return ""
}

// filterHooks keeps the hooks a policy lets run: under
// hooksManagedOnly those of the managed settings and of managed plugins
// (managedPluginHook).
func filterHooks(list []hooks.Hook, policy string) []hooks.Hook {
	switch policy {
	case hooksNone:
		return nil
	case hooksManagedOnly:
		var out []hooks.Hook
		var mk *market.Market
		for _, h := range list {
			if h.Scope == string(settings.ScopeManaged) {
				out = append(out, h)
				continue
			}
			if h.Scope == "plugin" && h.PluginMarketplace != "" {
				if mk == nil {
					mk = &market.Market{Settings: market.NewFileSettings("")}
				}
				if managedPluginHook(mk, h) {
					out = append(out, h)
				}
			}
		}
		return out
	}
	return list
}

// managedPluginHook reports whether a hook comes from a plugin that
// managed enabledPlugins enables ("<plugin>@<marketplace>": true).
func managedPluginHook(mk *market.Market, h hooks.Hook) bool {
	return h.Scope == "plugin" && h.Plugin != "" && h.PluginMarketplace != "" && mk.ManagedEnabled(h.Plugin+"@"+h.PluginMarketplace)
}

// skillOverrides returns the skillOverrides record of the settings.
func skillOverrides(s *settings.Snapshot) map[string]string {
	if s == nil {
		return nil
	}
	if m := s.Map(keySkillOverrides); len(m) > 0 {
		return m
	}
	raw, ok := s.Lookup(keySkillOverrides)
	if !ok {
		return nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		if str, ok := v.(string); ok {
			out[k] = str
		}
	}
	return out
}

// withSessionSettings returns the snapshot a session sees once its
// settings apply: hooks filtered by disableAllHooks and
// allowManagedHooksOnly, skills changed by skillOverrides, shell
// expansions off with disableSkillShellExecution. The workspace
// snapshot is shared, so a changed view is a copy.
func (m *Module) withSessionSettings(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off {
		return snap
	}
	s := m.sessionSettings(ctx, sessionID)
	if s == nil {
		return snap
	}
	policy := hookPolicy(s)
	overrides := skillOverrides(s)
	noShell := userGuardedBool(s, keyDisableSkillShellExecution, true)
	flagHooks := flagScopeHooks(s)
	lockSkills, lockHooks := s.StrictPluginOnly(settings.StrictSkills), s.StrictPluginOnly(settings.StrictHooks)
	if policy == hooksAll && len(overrides) == 0 && !noShell && len(flagHooks) == 0 && !lockSkills && !lockHooks {
		return snap
	}
	cp := *snap
	all := snap.hooks
	if len(flagHooks) > 0 {
		all = append(append([]hooks.Hook(nil), snap.hooks...), flagHooks...)
	}
	configured := len(all)
	if lockHooks {
		// strictPluginOnlyCustomization "hooks": only the hooks of the
		// managed settings and of plugins run.
		var kept []hooks.Hook
		for _, h := range all {
			if h.Scope == string(settings.ScopeManaged) || h.Scope == "plugin" {
				kept = append(kept, h)
			}
		}
		all = kept
	}
	if lockSkills {
		// strictPluginOnlyCustomization "skills": only the skills and
		// commands of plugins, the managed folder and the bundled ones.
		var skills []extensions.Skill
		for _, sk := range snap.skills {
			if pluginOf(sk.Source) != "" || sk.Scope == extensions.ScopeManaged || sk.Scope == extensions.ScopeBundled {
				skills = append(skills, sk)
			}
		}
		var cmds []extensions.Command
		for _, c := range snap.commands {
			if pluginOf(c.Source) != "" {
				cmds = append(cmds, c)
			}
		}
		cp.skills, cp.commands = skills, cmds
		snap = &cp
	}
	cp.hooks = filterHooks(all, policy)
	cp.heldHooks = filterHooks(snap.heldHooks, policy)
	cp.hooksConfigured = configured
	cp.hooksOff = hooksOffBy(s)
	if e := s.Entry(keyAllowManagedHooksOnly); e != nil && e.ByScope[settings.ScopeManaged] == true {
		cp.hooksManagedOnly = true
	}
	cp.noShell = noShell
	if len(overrides) > 0 {
		cp.skills = make([]extensions.Skill, len(snap.skills))
		copy(cp.skills, snap.skills)
		for i := range cp.skills {
			sk := &cp.skills[i]
			// As in Claude Code, the overrides name the skills of the
			// user and project directories; a plugin's skills follow the
			// plugin.
			if pluginOf(sk.Source) != "" {
				continue
			}
			if v := overrideOf(overrides, *sk); v != "" {
				sk.ApplyOverride(v)
			}
		}
		// The commands of the user's and the project's folders are
		// skills to the setting (Claude Code 2.1.358, live, case sk8:
		// "off" answers a typed /name and the Skill tool as for a
		// skill, "user-invocable-only" the Skill tool only).
		cmds := make([]extensions.Command, 0, len(snap.commands))
		cp.offCommands = nil
		for _, c := range snap.commands {
			if v := overrides[c.Name]; v != "" && folderCommand(c) {
				switch v {
				case extensions.OverrideOff:
					c.Override = v
					cp.offCommands = append(cp.offCommands, c)
					continue
				case extensions.OverrideUserInvocableOnly:
					c.Override, c.DisableModelInvocation = v, true
				case extensions.OverrideNameOnly:
					c.Override, c.ListNameOnly = v, true
				}
			}
			cmds = append(cmds, c)
		}
		cp.commands = cmds
	}
	return &cp
}

// shellFor returns the ShellFunc of a skill or command rendering:
// extensions.NoShell when disableSkillShellExecution is on (every
// expansion becomes Claude Code's placeholder; skills and commands of
// sxh all come from user, project or plugin sources), else run.
func (s *snapshot) shellFor(run extensions.ShellFunc) extensions.ShellFunc {
	if s.noShell {
		return extensions.NoShell
	}
	return run
}

// listingCharsPerToken is how many characters Claude Code 2.1.358 counts
// for a token of model when it sizes the skill listing: 3 for the
// models from Opus 4.7 on (the ones whose "auto" compact window is
// tuned below their 1M window), 4 for the others. Measured with 70
// skills (cases sk9 to sk11): the default 1 % is 30000 characters for
// claude-opus-5-6, -5-5, -4-7, claude-sonnet-5-6 and claude-fable-5
// (6000 with CLAUDE_CODE_DISABLE_1M_CONTEXT), 8000 for claude-haiku-4-5,
// claude-sonnet-4-5 and claude-opus-4-6, and 40000 for the [1m] variants
// of the last two.
func listingCharsPerToken(model string) int {
	if cw, ok := providers.ClaudeContextWindows(model); ok && cw.Auto > 0 {
		return extensions.SkillListingCharsPerTokenNew
	}
	return extensions.SkillListingCharsPerToken
}

// listingOptions sizes the skill listing of a model call from the
// session's settings, the model's context window (tokens; 0 = unknown)
// and the model.
func listingOptions(s *settings.Snapshot, window int64, model string) extensions.ListingOptions {
	o := extensions.ListingOptions{MaxDescChars: extensions.DefaultSkillListingMaxDescChars}
	fraction := 0.0
	if s != nil {
		if v, ok := settingNumber(s, keySkillListingMaxDescChars); ok && v > 0 {
			o.MaxDescChars = int(v)
		}
		if v, ok := settingNumber(s, keySkillListingBudgetFraction); ok && v > 0 {
			fraction = v
		}
	}
	o.Budget = extensions.SkillListingBudgetOf(window, fraction, listingCharsPerToken(model))
	env := ""
	if s != nil {
		env = s.Map("env")[envSkillListingBudget]
	}
	if env == "" {
		env = os.Getenv(envSkillListingBudget)
	}
	if n, err := strconv.Atoi(strings.TrimSpace(env)); err == nil && n >= 1 {
		o.Budget = n
	}
	return o
}

// settingNumber reads a numeric setting.
func settingNumber(s *settings.Snapshot, key string) (float64, bool) {
	e := s.Entry(key)
	if e == nil || !e.Set {
		return 0, false
	}
	switch v := e.Value.(type) {
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	case float64:
		return v, true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	}
	return 0, false
}

// flagScopeHooks are the hooks of the session's profile and flag
// settings (--settings, session.configure settings): Claude Code runs
// the hooks of its flagSettings source like those of the other files.
func flagScopeHooks(s *settings.Snapshot) []hooks.Hook {
	e := s.Entry(settings.KeyHooks)
	if e == nil {
		return nil
	}
	var out []hooks.Hook
	// The profile, then the session's own settings.
	for _, sc := range []struct {
		scope  settings.Scope
		source string
	}{{settings.ScopeProfile, "profile"}, {settings.ScopeFlag, "--settings"}} {
		v, ok := e.ByScope[sc.scope]
		if !ok || v == nil {
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			continue
		}
		byEvent, _, err := hooks.ParseHooksJSON(b, "")
		if err != nil {
			continue
		}
		out = append(out, hooks.FromConfig(byEvent, string(sc.scope), sc.source)...)
	}
	return out
}

// overrideOf is the skillOverrides value of a skill: the one of its
// folder's name, or of its frontmatter name when that one hides more.
// Up to 2.1.354's naming a skill had its frontmatter name only, so an
// override written for it keeps its hold. Claude Code 2.1.358 reads the
// folder's name only (live, capture cc-2.1.358/extensions-runtime, case
// sk4); sxh stays the stricter one (docs/differences-from-cc.md).
func overrideOf(overrides map[string]string, sk extensions.Skill) string {
	rank := map[string]int{extensions.OverrideNameOnly: 1, extensions.OverrideUserInvocableOnly: 2, extensions.OverrideOff: 3}
	v := overrides[sk.Name]
	for _, a := range sk.Aliases {
		if w := overrides[a]; rank[w] > rank[v] {
			v = w
		}
	}
	return v
}
