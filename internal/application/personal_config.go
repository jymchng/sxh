package application

import (
	"context"
	"encoding/json"
	"fmt"
	"unicode"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/netx"
)

// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (SXH_RESTRICT_PERSONAL_CONFIG;
// Claude Code 2.1.337 `gg()`): the person's own configuration files may
// not widen what a session is allowed to do. A host or an organization
// sets it where the session's permissions are theirs to decide.
//
// What it changes (docs/cc-parity/knowledge/04-permissions-and-modes.md
// "personal_config"):
//
//   - the allowed-tools of the user's own commands and skills grant
//     nothing (internal/extensions/module/personal_config.go);
//   - the user's own agents cannot widen their permission mode and
//     their inline MCP servers are not started (agents.go);
//   - a cloud agent is refused: a cloud session would not apply the
//     limits (agents.go);
//   - plugin folders of the user's own skills directory load as skills
//     only (internal/extensions/module/module.go);
//   - CLAUDE_CODE_PLUGIN_DIRS of the user settings' env is not read
//     (mods_host.go), and the user settings' processWrapper is passed
//     over (internal/config/processwrapper.go).
//
// The switch only restricts, so every place may turn it on and none may
// turn it off for another: the daemon's own environment, the session
// (ConfigRestrictPersonal, which the client sets from the environment
// it was started in and which cannot be cleared), the launch
// environment and the env of the session's settings.
const (
	// EnvRestrictPersonal is the variable (envx gives its SXH_ name).
	EnvRestrictPersonal = "CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG"
	// ConfigRestrictPersonal is the session key: "true", set once.
	// Feature "restrict_personal_config".
	ConfigRestrictPersonal = "restrict_personal_config"
	// ConfigPersonalConfigFix and ConfigPersonalHooksOff carry
	// CLAUDE_CODE_PERSONAL_CONFIG_FIX (what the program that started
	// the session tells the person to do about their own files: at most
	// 300 characters, no control characters) and
	// CLAUDE_CODE_PERSONAL_HOOKS_OFF ("retry", "fix", "launch" or
	// "host": why that program kept the person's hooks out) from the
	// environment the client was started in. They only change words
	// the session shows (internal/extensions/module/personal_loadcheck.go).
	ConfigPersonalConfigFix = "personal_config_fix"
	ConfigPersonalHooksOff  = "personal_hooks_off"
)

func validatePersonalFix(_ context.Context, c ConfigCheck) error {
	if len(c.Value) > 300 {
		return fmt.Errorf("%w: %s is longer than 300 characters", ErrInvalidConfig, ConfigPersonalConfigFix)
	}
	for _, r := range c.Value {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return fmt.Errorf("%w: %s holds a control character", ErrInvalidConfig, ConfigPersonalConfigFix)
		}
	}
	return nil
}

func validatePersonalHooksOff(_ context.Context, c ConfigCheck) error {
	switch c.Value {
	case "", "retry", "fix", "launch", "host":
		return nil
	}
	return fmt.Errorf(`%w: %s must be "retry", "fix", "launch" or "host"`, ErrInvalidConfig, ConfigPersonalHooksOff)
}

// CloudAgentPersonalConfigText is Claude Code's refusal of a cloud agent
// under the restriction.
const CloudAgentPersonalConfigText = `Cannot launch cloud agent: this session limits what your own Claude Code files can do (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG), and a cloud session would not apply those limits. Set isolation to "worktree" instead.`

// validateRestrictPersonal: the key is set to "true" and stays.
func validateRestrictPersonal(_ context.Context, c ConfigCheck) error {
	switch {
	case c.Value == "true":
		return nil
	case c.Value == "" && c.Current[ConfigRestrictPersonal] == "":
		return nil
	case c.Value == "":
		return fmt.Errorf("%w: %s cannot be turned off once a session has it", ErrInvalidConfig, ConfigRestrictPersonal)
	}
	return fmt.Errorf(`%w: %s must be "true"`, ErrInvalidConfig, ConfigRestrictPersonal)
}

// RestrictPersonalEnv reports the switch in the daemon's own
// environment.
func RestrictPersonalEnv() bool {
	return envx.Truthy(EnvRestrictPersonal)
}

// RestrictPersonalConfig reports the switch for a session: the daemon's
// environment, the session or an ancestor of it (the session key and
// the launch environment), or the env of the session's settings.
func (s *Services) RestrictPersonalConfig(ctx context.Context, sessionID string) bool {
	if RestrictPersonalEnv() {
		return true
	}
	if sessionID == "" {
		return false
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil || sess == nil {
		return false
	}
	return s.restrictPersonal(ctx, sess)
}

func (s *Services) restrictPersonal(ctx context.Context, sess *session.Session) bool {
	if RestrictPersonalEnv() {
		return true
	}
	if sess == nil {
		return false
	}
	for cur, depth := sess, 0; cur != nil && depth < 16; depth++ {
		if cur.Config[ConfigRestrictPersonal] == "true" {
			return true
		}
		if cur.ParentSessionID == "" {
			break
		}
		parent, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), cur.ParentSessionID)
		if err != nil {
			break
		}
		cur = parent
	}
	if EnvTruthy(netx.Aliased(mapLookup(s.LaunchEnv(ctx, sess))), EnvRestrictPersonal) {
		return true
	}
	if layers, ok := s.sessionLayers(ctx, sess); ok {
		// Any layer may turn it on; a lower layer's "0" over a higher
		// layer's "1" does not turn it off.
		for _, l := range layers {
			if len(l.Values) > 0 && EnvTruthy(netx.Aliased(mapLookup(l.Values)), EnvRestrictPersonal) {
				return true
			}
		}
	}
	return false
}

// personalAgent reports an agent definition of the person's own files
// (Claude Code's `lNe`: source userSettings).
func personalAgent(def agents.Definition) bool { return def.Source == agents.SourceUser }

// restrictAgent applies the restriction to the session configuration of
// a subagent started from one of the person's own agent files: the MCP
// servers its frontmatter defines inline are left out (the ones it
// names stay: they are the session's), with Claude Code's log line.
func (m *AgentsModule) restrictAgent(cfg map[string]string, def agents.Definition) {
	out, skipped := namedAgentServers(cfg[ConfigAgentMCPServers])
	if !skipped {
		return
	}
	m.s.log.Warn(fmt.Sprintf("[Agent: %s] Skipping frontmatter MCP servers: your own agents can't define their own MCP servers in this session (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG)", def.Name))
	if out == "" {
		delete(cfg, ConfigAgentMCPServers)
		return
	}
	cfg[ConfigAgentMCPServers] = out
}

// namedAgentServers keeps the names of an agent's mcpServers list (a
// JSON list of names and of {name: definition} objects) and drops the
// definitions; skipped reports that something was dropped. A list that
// cannot be read is dropped whole.
func namedAgentServers(raw string) (out string, skipped bool) {
	if raw == "" {
		return "", false
	}
	var items []json.RawMessage
	if json.Unmarshal([]byte(raw), &items) != nil {
		return "", true
	}
	var names []json.RawMessage
	for _, it := range items {
		var name string
		if json.Unmarshal(it, &name) == nil {
			names = append(names, it)
		}
	}
	if len(names) == len(items) {
		return raw, false
	}
	if len(names) == 0 {
		return "", true
	}
	b, _ := json.Marshal(names)
	return string(b), true
}

// personalModeNote is what Claude Code logs when one of the person's
// own agents asks for a wider permission mode under the restriction.
func personalModeNote(def agents.Definition, parentMode string) string {
	if parentMode == "" {
		parentMode = PermissionModeDefault
	}
	return fmt.Sprintf("Agent '%s' asks for permission mode %s in your own agent file. This session doesn't let your own agents widen their permission mode (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG), so it runs in '%s'.", def.Name, def.PermissionMode, parentMode)
}

func mapLookup(m map[string]string) netx.Lookup {
	return func(name string) (string, bool) {
		v, ok := m[name]
		return v, ok
	}
}
