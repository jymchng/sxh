package host

import (
	"context"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// The built-in guard: Claude Code's cc-plugin-sec-default@builtin
// ("Security default"). It is seated outermost where an organization
// manages the program (managed settings or a managed MCP server file;
// Claude Code also seats it for a Team or Enterprise login, which sxh
// does not have). In sxh the guard is native code in the host, not a
// hooks module: it keeps the plugins a person installs away from the
// events that carry the organization's hooks, prompt content and
// settings, and it does not let their tool.check "allow" stand over a
// deny or ask rule.

// GuardName and GuardID name the guard as Claude Code does.
const (
	GuardName = "cc-plugin-sec-default"
	GuardID   = GuardName + "@builtin"
)

// Guard is the seated guard of a session with its two options, read
// only from managed settings
// (pluginConfigs["cc-plugin-sec-default@builtin"].options).
type Guard struct {
	// ManagedOnly is allowManagedModsOnly: only the organization's and
	// the built-in mods load.
	ManagedOnly bool
	// OverrideDeny is allowModsToOverrideDenyRules: a person's mod may
	// approve a call that a deny or ask rule would stop.
	OverrideDeny bool
	// ForceHotReloadPrompt is forceHotReloadPrompt: a mod Claude writes
	// (a dev-mods one) loads only after the person answered "Turn them
	// on" to the organization's question, whatever the permission mode.
	ForceHotReloadPrompt bool
	// ConfirmHotReload asks that question once a session and answers
	// GuardTurnOn, GuardNotNow, or "" when nobody answered (no person
	// attached, the question dismissed). nil: nobody can be asked.
	ConfirmHotReload func(ctx context.Context) string
	// Why is the debug line's reason ("this machine has managed
	// settings").
	Why string
}

// The organization's question before the mods Claude writes turn on
// (Claude Code 2.1.337, cc-plugin-sec-default's plugin.register hook:
// $.ui.ask with header "Organization" and these two options).
const (
	GuardHotReloadQuestion = "Your organization asks you to confirm before mods Claude writes turn on. Turn them on in this session?"
	GuardHotReloadHeader   = "Organization"
	GuardTurnOn            = "Turn them on"
	GuardNotNow            = "Not now"
)

// guardHotReload is forceHotReloadPrompt's part of the guard's
// plugin.register hook: "" when the mod may load, else the refusal.
func (h *Host) guardHotReload(ctx context.Context, spec ModSpec) string {
	g := h.cfg.Guard
	if g == nil || !g.ForceHotReloadPrompt || spec.Source != SourceDevMods {
		return ""
	}
	answer := ""
	if g.ConfirmHotReload != nil {
		answer = g.ConfirmHotReload(ctx)
	}
	switch answer {
	case GuardTurnOn:
		return ""
	case "":
		return "nobody answered the question about it (forceHotReloadPrompt); " + spec.Name + " was not loaded"
	}
	return "you answered Not now (forceHotReloadPrompt); " + spec.Name + " was not loaded"
}

// Guard messages (Claude Code 2.1.346).
const (
	GuardManagedOnlyMessage = "mods are limited to your organization's by policy (allowManagedModsOnly)"
	GuardOverrideKey        = "(allowModsToOverrideDenyRules)"
	guardLeftOut            = "hooks module left out by " + GuardName
)

// guardEvents are the events that pass over a person's mods while the
// guard is seated; classic.<Event> and the three doors of
// session.append are matched in GuardPassesOver.
var guardEvents = map[string]bool{
	"prompt.compose": true, "prompt.section": true, "prompt.context": true, "prompt.attachment": true,
	"skill.prompt": true, "attribution.text": true, "telemetry.log": true, "session.compact": true,
	"settings.read": true,
}

// guardDoors are the session.append doors that pass over them.
var guardDoors = map[string]bool{"attachment": true, "hook-context": true, "compaction": true}

// GuardPassesOver reports whether an event passes over the plugins a
// person installs while the guard is seated. input is the event's e
// (session.append is passed over by door); nil asks about the event's
// name alone.
func GuardPassesOver(event string, input Value) bool {
	switch {
	case strings.HasPrefix(event, "classic."):
		return true
	case event == "session.append":
		if input == nil {
			return false
		}
		return guardDoors[jsrt.StringField(input, "door")]
	}
	return guardEvents[event]
}

// Guard is the seated guard, nil when none is.
func (h *Host) Guard() *Guard { return h.cfg.Guard }

// guardRefuses reports whether the guard keeps a module from loading:
// under allowManagedModsOnly only the organization's and the built-in
// mods run hooks.
func (h *Host) guardRefuses(spec ModSpec) bool {
	g := h.cfg.Guard
	return g != nil && g.ManagedOnly && spec.Tier == TierUser && spec.Source != SourceBuiltin
}

// HoldPersonal is Claude Code's reason (`fbt`) for a hooks module held
// under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG.
const HoldPersonal = "not verified as turned on by you or installed by your organization (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG)"

// held asks the configured hold about a module; the built-in mods are
// never held.
func (h *Host) held(spec ModSpec) string {
	if h.cfg.Hold == nil || spec.Source == SourceBuiltin {
		return ""
	}
	return h.cfg.Hold(spec)
}

// guardLeaveOut tells of a module the guard left out, as Claude Code
// 2.1.346 does: two debug lines, and in an interactive session the
// transcript row "<name>: hooks module left out by
// cc-plugin-sec-default" for a hot-reloaded source (once a session). A
// -p run prints nothing. It returns the module's load error.
func (h *Host) guardLeaveOut(spec ModSpec) *LoadError {
	prov := spec.Provenance
	if prov == "" {
		prov = spec.Name + "@inline"
	}
	h.debug("[" + GuardName + "] $.ui.log (to debug): " + GuardManagedOnlyMessage + "; " + spec.Name + " was not loaded")
	h.debug("plugin.register: " + spec.Name + " (" + spec.Tier.String() + ", " + prov + "), judged by " + GuardName + ": " + guardLeftOut)
	if h.cfg.Sink != nil && !h.cfg.Headless && (spec.HotReload || spec.Source == SourcePluginDir || spec.Source == SourceDevMods) {
		if _, told := h.stderr.LoadOrStore(spec.Name+"\x00guard", true); !told {
			h.cfg.Sink.Notice(spec.Name, guardLeftOut)
		}
	}
	return &LoadError{Name: spec.Name, Reason: guardLeftOut, Guard: true}
}

// GuardNote is the /plugin note of a person's mod whose hooks on the
// guarded events do not run ("" when it has none, or no guard is
// seated).
func (h *Host) GuardNote(m *Mod) string {
	if h.cfg.Guard == nil || m == nil || m.info.Tier != TierUser {
		return ""
	}
	var over []string
	for _, ev := range m.EventsHooked() {
		// A session.append hook is passed over by door, so its event
		// name alone is not listed.
		if GuardPassesOver(ev, nil) {
			over = append(over, ev)
		}
	}
	if len(over) == 0 {
		return ""
	}
	sort.Strings(over)
	return "Its hooks on " + strings.Join(over, ", ") + " do not run here: where an organization manages sxh, these events pass over the plugins you install"
}

// GuardAllowStands reports whether a tool.check "allow" written by the
// named mod stands over the session's own verdict (core: "allow",
// "ask" or "deny"). With the guard seated and without
// allowModsToOverrideDenyRules, a person's mod cannot loosen a deny or
// an ask; the organization's and the built-in mods can.
func (h *Host) GuardAllowStands(writer, core string) bool {
	g := h.cfg.Guard
	if g == nil || g.OverrideDeny || core == "allow" {
		return true
	}
	m := h.Mod(writer)
	if m == nil || m.info.Tier != TierUser {
		return true
	}
	h.debug("[" + GuardName + "] tool.check: " + writer + "'s \"allow\" does not stand over the session's " + core + " " + GuardOverrideKey)
	return false
}
