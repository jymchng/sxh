package application

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// searchToolsOn reports whether a session is offered Glob and Grep.
// Claude Code 2.1.337 offers them only on opt-in (searchToolsOptIn):
// when the launch's --tools list or one of its --allowedTools rules names
// Glob or Grep (bundle: `Cvl([Lo,io].some(m => R.includes(m) ||
// g.some(A => ar(A).toolName === m)))`); otherwise its Bash carries the
// search and the two tools are left out. sxh also takes the daemon's
// tools.opt_in (SXH_TOOLS_OPT_IN) as a standing opt-in.
func (s *Services) searchToolsOn(sess *session.Session) bool {
	if s.cfg.Tools.SearchToolsOn() {
		return true
	}
	if sess == nil {
		return false
	}
	return namesSearchTool(sess.Config)
}

// namesSearchTool reports a session configuration whose tools list
// (--tools) or command-line allow rules (--allowedTools) name Glob or
// Grep.
func namesSearchTool(cfg map[string]string) bool {
	if raw := strings.TrimSpace(cfg[ConfigTools]); raw != "" && raw != "default" && raw != ToolsNone {
		set := toolNameSet(raw)
		if set["Glob"] || set["Grep"] {
			return true
		}
	}
	if raw := cfg[ConfigCLIPermissionRules]; raw != "" {
		var l cliRuleLists
		if json.Unmarshal([]byte(raw), &l) == nil {
			if deniesBash(cfg) {
				return true
			}
			// Bash removed as a whole (--restricted, --disallowedTools
			// Bash): nothing else carries the search, so Claude Code
			// 2.1.339 offers Glob and Grep again (live: its --restricted
			// tool list has both).
			for _, r := range l.Allow {
				name := strings.TrimSpace(r)
				if i := strings.IndexByte(name, '('); i >= 0 {
					name = strings.TrimSpace(name[:i])
				}
				if name == "Glob" || name == "Grep" {
					return true
				}
			}
		}
	}
	return false
}

// searchToolsOffered is searchToolsOn, or an agent (the session's
// main-thread agent, or the subagent it is) whose tools list names Glob
// or Grep while it has no Bash to search with: Claude Code 2.1.354 gives
// `tools: Read, Grep` both and `tools: Read, Grep, Bash` no Grep (probes
// captures/cc-2.1.354/print/agent-tools.txt).
func (s *Services) searchToolsOffered(ctx context.Context, sess *session.Session) bool {
	if s.searchToolsOn(sess) {
		return true
	}
	if sess == nil {
		return false
	}
	if sess.Kind == session.KindSubagent {
		// The launch's tools and rules are the root's (2.1.354, live,
		// zbp_nobash: a subagent without Bash has both).
		if am := s.Agents(); am != nil {
			if root, err := s.SessionGet(ctx, am.rootOf(ctx, sess.ID)); err == nil && s.searchToolsOn(root) {
				return true
			}
		}
	}
	if sm := s.settingsMod(); sm != nil && len(sm.filterDenied(ctx, agent.TurnInfo{SessionID: sess.ID, WorkspacePath: sess.WorkspacePath}, []tools.Definition{{Name: "Bash"}})) == 0 {
		return true // the settings deny Bash (2.1.354, live, zun_set)
	}
	named := sess.Config[ConfigAgentTools]
	if def, ok := s.mainAgent(ctx, sess); ok {
		named = strings.Join(def.Tools, ",")
	}
	if strings.TrimSpace(named) == "" {
		return false
	}
	set := toolNameSet(named)
	return (set["Glob"] || set["Grep"]) && !set["Bash"]
}

// deniesBash reports a command line that denies the whole Bash tool.
func deniesBash(cfg map[string]string) bool {
	var l cliRuleLists
	if json.Unmarshal([]byte(cfg[ConfigCLIPermissionRules]), &l) != nil {
		return false
	}
	for _, r := range l.Deny {
		if strings.TrimSpace(r) == "Bash" {
			return true
		}
	}
	return false
}
