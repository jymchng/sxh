package config

// Area configuration sub-structs reserved in Phase 0. They are empty on
// purpose: the owning workstream adds fields (and a validator registered
// with RegisterValidator from an init() in the same file) without
// touching config.go. Unknown JSON fields are rejected until a field is
// added, so a config file cannot silently carry settings the daemon
// ignores.

// Agents configures subagents (max depth, parallelism, ...).
type Agents struct {
	// MaxDepth bounds how deep the task tool may nest: 1 lets a primary
	// session spawn children that cannot spawn themselves. 0 means the
	// default (1); a negative value disables subagents. See agents.go
	// for the effective values.
	MaxDepth int `json:"max_depth"`
	// MaxParallel bounds the running children of one session tree
	// (0 = default 8).
	MaxParallel int `json:"max_parallel"`
	// TrustProjectDefinitions is the fallback trust decision for project
	// agent files (.sxh/agents, .claude/agents) when no "trust" module
	// is loaded. Default false: project files are not read.
	TrustProjectDefinitions bool `json:"trust_project_definitions"`
	// UserDir overrides the user agents directory
	// ($XDG_CONFIG_HOME/sxh/agents).
	UserDir string `json:"user_dir"`
	// MessageQueueCap bounds the undelivered inter-session messages of
	// one recipient (0 = default 50).
	MessageQueueCap int `json:"message_queue_cap"`
	// MessageHopLimit bounds chains of agent-to-agent messages without
	// client input in between (0 = default 20); see the loop guard in
	// docs/protocol/messaging.md.
	MessageHopLimit int `json:"message_hop_limit"`
}

// Workspace configures workspace trust and file listing.
type Workspace struct {
	// RequireTrust makes session.create fail with error -32006 on a
	// workspace no trust decision covers (see workspace.trust.set).
	RequireTrust bool `json:"require_trust,omitempty"`
}

// Debug configures development-only switches (for example the
// debug.fake.script RPC). Never enable in production.
type Debug struct{}
