package event

// Permission grant events (durable). See docs/protocol/permissions.md.
const (
	// PermissionGrantAdded reports a new session or workspace grant.
	// Payload: {grant_id, scope, session_id, workspace_path,
	// tool_pattern, resource_pattern, effect, created_by,
	// source_approval_id}.
	PermissionGrantAdded = "permission.grant_added"
	// PermissionGrantRemoved reports a removed grant. Payload: the
	// grant_added fields plus removed_by.
	PermissionGrantRemoved = "permission.grant_removed"
	// PermissionBlocked reports a tool call the policy denied without
	// asking (deny rule, plan mode, dontAsk, the auto mode classifier).
	// Payload: {session_id, turn_id, call_id, tool, resource, summary,
	// title, reason, source, rule_id, mode, risk, effects}; a classifier
	// block has source "classifier" and classifier {category, stage,
	// model}.
	PermissionBlocked = "permission.blocked"
	// PermissionBlockedApproved reports blocked calls the user approved
	// for a retry in /permissions (permission.blocked.retry): they leave
	// the list of recent blocks. Payload: {sequences, calls, retry}.
	PermissionBlockedApproved = "permission.blocked.approved"
)
