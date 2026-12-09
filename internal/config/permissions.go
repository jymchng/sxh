package config

import "fmt"

// Permissions configures the policy engine, the permission modes and the
// interaction (question / plan approval) timeout. Owned by the
// permissions workstream (add fields here, not in config.go).
type Permissions struct {
	DefaultEffect string       `json:"default_effect"` // allow|deny|ask
	Rules         []RuleConfig `json:"rules"`
	// DefaultMode is the permission mode of a session that has none set:
	// default|acceptEdits|plan|dontAsk|bypassPermissions|auto. Empty is
	// the built-in default: "auto" for a session an interactive client
	// creates (as in Claude Code), "default" for every other session.
	// bypassPermissions is only accepted together with AllowBypass.
	DefaultMode string `json:"default_mode,omitempty"`
	// DisableAutoMode turns the auto mode off (Claude Code's
	// permissions.disableAutoMode): no session selects it or starts in it.
	DisableAutoMode bool `json:"disable_auto_mode,omitempty"`
	// AllowBypass lets a controller select bypassPermissions. Without it
	// only a client attached as admin may.
	AllowBypass bool `json:"allow_bypass,omitempty"`
	// InteractionTimeout is the daemon's deadline for a question, a plan
	// approval or an elicitation: how long it may wait for an answer from
	// any client. Zero (the default, as in Claude Code's terminal) waits
	// until it is answered or cancelled. An expired interaction is never
	// answered (state EXPIRED). It is the counterpart of Claude Code's
	// dialogExpiry (dialogs parked for a remote client), useful when no
	// client that could answer is attached. The idle countdown of a
	// question in the terminal (Claude Code's askUserQuestionTimeout) is
	// the TUI's setting, not this one: docs/protocol/interactions.md.
	InteractionTimeout Duration `json:"interaction_timeout,omitempty"`
}

// RuleConfig maps tool calls to an effect. A rule selects tools by name
// pattern (Tools), by declared effect (Effects: read|write|shell|network|
// agent), or both; at least one of the two is required. Resources
// optionally narrows the rule to calls whose resource (file path, shell
// command) matches one of the patterns.
type RuleConfig struct {
	Tools     []string `json:"tools,omitempty"`
	Effects   []string `json:"effects,omitempty"`
	Resources []string `json:"resources,omitempty"`
	Effect    string   `json:"effect"` // allow|deny|ask
}

var (
	validModes       = map[string]bool{"": true, "default": true, "acceptEdits": true, "plan": true, "dontAsk": true, "bypassPermissions": true, "auto": true}
	validToolEffects = map[string]bool{"read": true, "write": true, "shell": true, "network": true, "agent": true}
)

// DefaultPermissionRules is the shipped rule set: shell commands, every
// tool that writes (file edits, commits, ...) and every tool that reaches
// the network (MCP tools, fetches) ask; reads are allowed by the default
// effect. This matches Claude Code's defaults.
func DefaultPermissionRules() []RuleConfig {
	return []RuleConfig{
		{Tools: []string{"Bash"}, Effect: "ask"},
		{Effects: []string{"write"}, Effect: "ask"},
		{Effects: []string{"network"}, Effect: "ask"},
	}
}

func validatePermissions(c *Config) error {
	if !validEffects[c.Permissions.DefaultEffect] {
		return fmt.Errorf("config: permissions.default_effect must be allow|deny|ask")
	}
	for i, r := range c.Permissions.Rules {
		if len(r.Tools) == 0 && len(r.Effects) == 0 {
			return fmt.Errorf("config: permissions rule %d lists no tools", i)
		}
		for _, e := range r.Effects {
			if !validToolEffects[e] {
				return fmt.Errorf("config: permissions rule %d has invalid tool effect %q (read|write|shell|network|agent)", i, e)
			}
		}
		if !validEffects[r.Effect] {
			return fmt.Errorf("config: permissions rule %d has invalid effect %q", i, r.Effect)
		}
	}
	if !validModes[c.Permissions.DefaultMode] {
		return fmt.Errorf("config: permissions.default_mode must be default|acceptEdits|plan|dontAsk|bypassPermissions|auto")
	}
	if c.Permissions.DefaultMode == "auto" && c.Permissions.DisableAutoMode {
		return fmt.Errorf("config: permissions.default_mode auto contradicts permissions.disable_auto_mode")
	}
	if c.Permissions.DefaultMode == "bypassPermissions" && !c.Permissions.AllowBypass {
		return fmt.Errorf("config: daemon.permissions.defaultMode bypassPermissions requires daemon.permissions.allowBypass")
	}
	if c.Permissions.InteractionTimeout.D() < 0 {
		return fmt.Errorf("config: permissions.interaction_timeout must not be negative")
	}
	return nil
}
