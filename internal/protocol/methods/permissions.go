package methods

// Permission rule methods (BE-A). See docs/protocol/permissions.md.
const (
	PermissionRulesList   = "permission.rules.list"
	PermissionRulesAdd    = "permission.rules.add"
	PermissionRulesRemove = "permission.rules.remove"
	// PermissionBlockedList lists a session's recent policy denials.
	PermissionBlockedList = "permission.blocked.list"
	// PermissionBlockedRetry approves calls the auto mode classifier
	// blocked for a retry (no rule is added).
	PermissionBlockedRetry = "permission.blocked.retry"
	// PermissionAutoModeCritique asks a model for feedback on the custom
	// auto mode rules (`sxh auto-mode critique`).
	PermissionAutoModeCritique = "permission.auto_mode.critique"
	// PermissionAutoModeRules returns the built-in auto mode rules and
	// the rules in use (`sxh auto-mode defaults`, `config`).
	PermissionAutoModeRules = "permission.auto_mode.rules"
	// PermissionAutoModeReset removes the autoMode section of the user
	// settings (`sxh auto-mode reset`).
	PermissionAutoModeReset = "permission.auto_mode.reset"
)

// Workspace trust methods (BE-A). See docs/protocol/permissions.md.
const (
	WorkspaceTrustGet = "workspace.trust.get"
	WorkspaceTrustSet = "workspace.trust.set"
	// WorkspaceImportsGet lists the files outside a folder that its
	// instruction files import and the answer to the question about them;
	// WorkspaceImportsSet records the answer.
	WorkspaceImportsGet = "workspace.imports.get"
	WorkspaceImportsSet = "workspace.imports.set"
)
