package permissions

// allowManagedPermissionRulesOnly (managed settings), as in Claude Code
// 2.1.337: only the managed settings add allow rules.
//
//   - The permission rules of every other settings file (user, project,
//     local, a profile, the daemon's --settings) are ignored, deny and ask
//     rules included. The flag scope (the client's --settings and the
//     launch flags) keeps its deny and ask rules: sxh's launcher writes
//     --disallowedTools there, and Claude Code keeps --disallowedTools
//     and the command line's deny and ask rules. Its allow rules
//     (--allowedTools among them) are ignored.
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

// flagScope is the client's --settings (and the launch flags).
const flagScope = "flag"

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
		case flagScope:
			return r.Effect == Allow
		}
		return true
	})
	return rs
}
