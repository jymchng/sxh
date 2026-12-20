package daemonlink

// Gates of the approvals, modes, plan, question, trust and todo surfaces
// (TUI-3). The feature strings are BE-A's (docs/protocol/permissions.md,
// docs/protocol/interactions.md), BE-D1's (docs/protocol/workspace.md),
// BE-D2's (docs/extensions.md) and BE-E2's (docs/protocol/agents.md).
const (
	// GatePermissionRules: permission.rules.list/add/remove (/permissions).
	GatePermissionRules Gate = "permission_rules"
	// GateQuestions: AskUserQuestion and interaction.* (question pane).
	GateQuestions Gate = "questions"
	// GatePlanMode: plan mode enforced by the daemon and ExitPlanMode.
	GatePlanMode Gate = "plan_mode"
	// GatePlanFiles: plan.get and plan.update (ctrl+g in the plan pane).
	GatePlanFiles Gate = "plan_files"
	// GateTrust: workspace.trust.get/set and the -32006 create error.
	GateTrust Gate = "workspace_trust"
	// GatePermissionAmend: approve an edited tool input (PERM-05); the
	// daemon evaluates the amended input again before it runs.
	GatePermissionAmend Gate = "permission_amend"
	// GatePermissionBlocked: the recently blocked list (PERM-14,
	// permission.blocked.list and the permission.blocked event).
	GatePermissionBlocked Gate = "permission_blocked"
	// GatePermissionBlockedRetry: approving the calls auto mode blocked
	// in /permissions (PERM-29, permission.blocked.retry).
	GatePermissionBlockedRetry Gate = "permission_blocked_retry"
	// GateAutoMode: the auto permission mode (PERM-23..27; feature
	// auto_mode): a classifier answers in place of the prompt.
	// GatePermissionBlockedCard: the after-turn card about a command
	// auto mode blocked (permission.blocked after_turn_card and
	// permission.blocked.retry scope, Claude Code 2.1.351).
	GatePermissionBlockedCard Gate = "permission_blocked_card"
	GateAutoMode              Gate = "auto_mode"
	// GateMCPApproval: project MCP server approval (mcp.approve, part of
	// BE-D2's mcp feature).
	GateMCPApproval Gate = "mcp_approval"
)

// CodeUntrusted is session.create's error for a workspace that needs a
// trust decision (workspace.require_trust).
const CodeUntrusted = -32006

func init() {
	RegisterGate(GatePermissionRules, []string{"permission.rules.list"})
	RegisterGate(GateQuestions, []string{"interaction.answer"})
	RegisterGate(GateInteractions, nil, string(GateQuestions), string(GatePlanMode))
	RegisterGate(GatePlanMode, nil)
	RegisterGate(GatePlanFiles, []string{"plan.get"})
	RegisterGate(GateTrust, []string{"workspace.trust.get"})
	RegisterGate(GatePermissionAmend, nil)
	RegisterGate(GatePermissionBlocked, []string{"permission.blocked.list"})
	RegisterGate(GatePermissionBlockedRetry, []string{"permission.blocked.retry"})
	RegisterGate(GatePermissionBlockedCard, nil)
	RegisterGate(GateAutoMode, nil)
	RegisterGate(GateMCPApproval, []string{"mcp.approve"}, "mcp")
}
