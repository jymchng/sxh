package methods

// Permission rule methods (BE-A). See docs/protocol/permissions.md.
const (
	PermissionRulesList   = "permission.rules.list"
	PermissionRulesAdd    = "permission.rules.add"
	PermissionRulesRemove = "permission.rules.remove"
	// PermissionBlockedList lists a session's recent policy denials.
	PermissionBlockedList = "permission.blocked.list"
)

// Workspace trust methods (BE-A). See docs/protocol/permissions.md.
const (
	WorkspaceTrustGet = "workspace.trust.get"
	WorkspaceTrustSet = "workspace.trust.set"
)
