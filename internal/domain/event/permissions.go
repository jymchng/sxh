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
)
