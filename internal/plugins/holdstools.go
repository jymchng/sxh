package plugins

import (
	"encoding/json"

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
