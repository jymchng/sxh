package methods

// Permission rule methods (BE-A). See docs/protocol/permissions.md.
const (
	PermissionRulesList   = "permission.rules.list"
	PermissionRulesAdd    = "permission.rules.add"
	PermissionRulesRemove = "permission.rules.remove"
)

// Workspace trust methods (BE-A). See docs/protocol/permissions.md.
const (
	WorkspaceTrustGet = "workspace.trust.get"
	WorkspaceTrustSet = "workspace.trust.set"
)
