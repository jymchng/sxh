package plugins

// The built-in plugins: sxh's native features that Claude Code 2.1.339
// ships as built-in mods (cc-plugin-<x>@builtin), listed in /plugin's
// Built-in tab and switched by the enabledPlugins setting (owner
// decision, 2026-12-10). Claude Code's tenth, Privacy, is left out.

import "strings"

// BuiltinMarketplace is the marketplace part of a built-in's id.
const BuiltinMarketplace = "builtin"

// The built-ins' ids.
const (
	BuiltinExamplePrompts   = "cc-plugin-example-prompts@builtin"
	BuiltinTips             = "cc-plugin-tips@builtin"
	BuiltinVerbs            = "cc-plugin-verbs@builtin"
	BuiltinTitleMark        = "cc-plugin-title-mark@builtin"
	BuiltinTerminalProgress = "cc-plugin-terminal-progress@builtin"
	BuiltinDiff             = "cc-plugin-diff@builtin"
	BuiltinExtras           = "cc-plugin-promos@builtin"
	BuiltinAgentsMD         = "cc-plugin-agents-md@builtin"
	BuiltinPluginAuthoring  = "cc-plugin-plugin-authoring@builtin"
)

// Builtin is one built-in plugin as /plugin's Built-in tab lists it.
type Builtin struct {
	// ID is the enabledPlugins key ("cc-plugin-tips@builtin").
	ID string `json:"id"`
	// Title and Description are the tab's two columns.
	Title       string `json:"title"`
	Description string `json:"description"`
	// Group is the heading it is listed under: Interface, Commands, What
	// Claude sees, Skills and agents.
	Group string `json:"group"`
	// Parts are the rows indented under it ("└ plugin-authoring  MCP").
	Parts []BuiltinPart `json:"parts,omitempty"`
	// CLI marks the built-ins `claude plugin list` shows (Claude Code
	// 2.1.341 lists agents-md, plugin-authoring, privacy and verbs),
	// with their category and whether they have options.
	CLI           bool   `json:"-"`
	Category      string `json:"-"`
	HasUserConfig bool   `json:"-"`
}

// BuiltinPart is a part of a built-in listed under it.
type BuiltinPart struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // MCP, skill, command
}

// Builtins lists the built-ins in the tab's order (Claude Code 2.1.339,
// live-captures §1.2).
func Builtins() []Builtin {
	return []Builtin{
		{ID: BuiltinExamplePrompts, Title: "Example prompts", Description: "The example in an empty prompt", Group: "Interface"},
		{ID: BuiltinTips, Title: "Spinner tips", Description: "The tip line under the spinner", Group: "Interface"},
		{ID: BuiltinVerbs, Title: "Spinner verbs", Description: "The words beside the spinner", Group: "Interface", CLI: true, Category: "interface"},
		{ID: BuiltinTitleMark, Title: "Tab title mark", Description: "The busy mark in the tab title", Group: "Interface"},
		{ID: BuiltinTerminalProgress, Title: "Terminal progress", Description: "The busy bar while Claude works", Group: "Interface"},
		{ID: BuiltinDiff, Title: "Diff", Description: "/diff, changed files and hunks", Group: "Commands"},
		{ID: BuiltinExtras, Title: "Extras", Description: "/stickers and other extras", Group: "Commands"},
		{ID: BuiltinAgentsMD, Title: "AGENTS.md", Description: "AGENTS.md as project instructions", Group: "What Claude sees",
			CLI: true, Category: "model-input", HasUserConfig: true},
		{ID: BuiltinPluginAuthoring, Title: "Plugin authoring", Description: "How to write and debug plugins", Group: "Skills and agents",
			CLI: true, Category: "skills-and-agents",
			Parts: []BuiltinPart{{Name: "plugin-authoring", Kind: "skill"}}},
	}
}

// IsBuiltin reports whether id (or a bare name, "cc-plugin-tips") names
// a built-in, and returns its id.
func IsBuiltin(id string) (string, bool) {
	if !strings.Contains(id, "@") {
		id += "@" + BuiltinMarketplace
	}
	for _, b := range Builtins() {
		if b.ID == id {
			return id, true
		}
	}
	return "", false
}

// BuiltinOn reads a built-in's enabledPlugins entry through lookup (the
// merged settings): on unless an entry turns it off.
func BuiltinOn(id string, lookup func(key, sub string) (any, bool)) bool {
	if lookup == nil {
		return true
	}
	v, ok := lookup("enabledPlugins", id)
	if !ok {
		return true
	}
	b, isBool := v.(bool)
	return !isBool || b
}
