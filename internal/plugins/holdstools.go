package plugins

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/hooks"
)

// `holdsTools` is an internal key of Claude Code's hook entries (2.1.337
// schema: "@internal UserPromptSubmit and PostToolUse hooks of the
// official security-guidance plugin only"). It is honoured for that
// plugin alone (OWN-032): the plugin named "security-guidance" from one
// of Anthropic's own marketplaces, a name that only a repository of
// github.com/anthropics may register (market.CheckName). Any other
// hook that sets the key runs as if it did not.

// HoldsToolsPluginName is the plugin whose hooks may set holdsTools.
const HoldsToolsPluginName = "security-guidance"

// HoldsToolsPlugin reports whether a plugin's hooks may set holdsTools
// (Claude Code's `hNe`: the id up to its last "@" is
// "security-guidance" and the marketplace is an official one).
func HoldsToolsPlugin(name, marketplace string) bool {
	return name == HoldsToolsPluginName && hooks.OfficialMarketplace(marketplace)
}

// HeldHook names a hook entry of a plugin that sets holdsTools: true.
type HeldHook struct {
	Event   string
	Matcher string
	// Command is the command as loaded (the plugin root substituted).
	Command string
}

// heldHooks reads the entries with "holdsTools": true out of a plugin's
// hooks document (key "" or "hooks"): command hooks only.
func heldHooks(b []byte, key string) []HeldHook {
	var doc map[string]json.RawMessage
	if json.Unmarshal(b, &doc) != nil {
		return nil
	}
	if key != "" {
		var inner map[string]json.RawMessage
		if json.Unmarshal(doc[key], &inner) != nil {
			return nil
		}
		doc = inner
	}
	type entry struct {
		Matcher    string  `json:"matcher"`
		Type       string  `json:"type"`
		Command    string  `json:"command"`
		HoldsTools bool    `json:"holdsTools"`
		Hooks      []entry `json:"hooks"`
	}
	var out []HeldHook
	for event, raw := range doc {
		var groups []entry
		if json.Unmarshal(raw, &groups) != nil {
			continue
		}
		for _, g := range groups {
			for _, h := range append([]entry{g}, g.Hooks...) {
				if h.HoldsTools && h.Command != "" && (h.Type == "" || h.Type == "command") {
					out = append(out, HeldHook{Event: event, Matcher: g.Matcher, Command: h.Command})
				}
			}
		}
	}
	return out
}

// HoldsToolsSet reports whether the plugin's hook (event, matcher,
// loaded command) sets holdsTools.
func (p *Plugin) HoldsToolsSet(event, matcher, command string) bool {
	for _, h := range p.HoldsTools {
		if h.Event == event && h.Matcher == matcher && h.Command == command {
			return true
		}
	}
	return false
}

// HeldPostToolUseOn is Claude Code's gate of the held PostToolUse path
// (2.1.337 `v4i` ends with `Lpe() && bNe()`; OWN-046): the gates
// tengu_dynamic_flurry and tengu_mellow_snowflake are on by default,
// and `bNe()` also needs `!oH()`. `oH()` is `!xd() || !Rn()`: server
// flags unavailable or a provider other than Anthropic's own API. sxh
// has no flag service and takes the gates' defaults, so `oH()` maps
// to what makes Claude Code's flags unavailable plus the provider:
//   - flags off: CLAUDE_CODE_DISABLE_FEATURE_FLAGS or DISABLE_GROWTHBOOK
//     true (`$q`);
//   - no telemetry (`Vm`): CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC or
//     DISABLE_TELEMETRY set, DO_NOT_TRACK true, CLAUDE_CODE_CUSTOM_OAUTH_URL
//     set;
//   - not first party (`Rn`, `Ee`): the session's provider is not of
//     type "anthropic" (any base URL: Claude Code's custom
//     ANTHROPIC_BASE_URL is still first party), or a
//     CLAUDE_CODE_USE_<cloud> variable is true.
//
// When it is off, a PostToolUse hook that sets holdsTools runs as an
// ordinary hook, its rewrite of the output included.
func HeldPostToolUseOn(firstPartyProvider bool, lookup func(string) (string, bool)) bool {
	if !firstPartyProvider || lookup == nil {
		return false
	}
	set := func(name string) bool {
		v, ok := lookup(name)
		return ok && v != ""
	}
	truthy := func(name string) bool {
		v, _ := lookup(name)
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		}
		return false
	}
	for _, name := range []string{"CLAUDE_CODE_DISABLE_FEATURE_FLAGS", "DISABLE_GROWTHBOOK", "DO_NOT_TRACK",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_ANTHROPIC_AWS",
		"CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_VERTEX"} {
		if truthy(name) {
			return false
		}
	}
	for _, name := range []string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_TELEMETRY", "CLAUDE_CODE_CUSTOM_OAUTH_URL"} {
		if set(name) {
			return false
		}
	}
	return true
}
