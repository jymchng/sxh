package permissions

// allowManagedPermissionRulesOnly (managed settings), as in Claude Code
// 2.1.337: only the managed settings add allow rules.
//
//   - The permission rules of every other settings file (user, project,
//     local, a profile, the client's and the daemon's --settings) are
//     ignored, deny and ask rules included. The command line's rules
//     (scope "cli": --allowedTools, --disallowedTools) keep their deny
//     rules and lose their allow rules, as Claude Code keeps
//     --disallowedTools and ignores --allowedTools ("Ignoring
//     --allowedTools X: permission rules are restricted to managed
//     settings").
//   - Grants (session and workspace, "don't ask again" answers and
//     permission.rules.add) and the daemon configuration's rules keep
//     their deny and ask effects; their allow rules are ignored, as
//     Claude Code ignores every permission update whose destination is
//     not the managed settings. No prompt offers "don't ask again" or a
//     mode switch (GrantOptions, ThenModes).
//
// Ignored rules stay listed (permission.rules.list) with NotInEffect, as
// Claude Code's host listing marks them notInEffect.

// managedScope is the settings scope whose rules stay in effect.
const managedScope = "managed"

// CLIScope is the scope of the command line's rules (--allowedTools,
// --disallowedTools), Claude Code's cliArg source: session config
// cli_permission_rules.
const CLIScope = "cli"

// managedRulesOnly marks the rules that allowManagedPermissionRulesOnly
// ignores. The slices are copied: the settings view may be shared.
func managedRulesOnly(rs RuleSet) RuleSet {
	mark := func(in []PolicyRule, ignored func(PolicyRule) bool) []PolicyRule {
		if len(in) == 0 {
			return in
		}
		out := make([]PolicyRule, len(in))
		copy(out, in)
		for i := range out {
			if ignored(out[i]) {
				out[i].NotInEffect = true
			}
		}
		return out
	}
	allow := func(r PolicyRule) bool { return r.Effect == Allow }
	rs.Session = mark(rs.Session, allow)
	rs.Workspace = mark(rs.Workspace, allow)
	rs.Config = mark(rs.Config, allow)
	rs.Settings = mark(rs.Settings, func(r PolicyRule) bool {
		switch r.Scope {
		case managedScope:
			return false
		case CLIScope:
			return r.Effect == Allow
		}
		return true
	})
	return rs
}
