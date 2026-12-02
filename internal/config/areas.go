package config

// Area configuration sub-structs reserved in Phase 0. They are empty on
// purpose: the owning workstream adds fields (and a validator registered
// with RegisterValidator from an init() in the same file) without
// touching config.go. Unknown JSON fields are rejected until a field is
// added, so a config file cannot silently carry settings the daemon
// ignores.

// Hooks configures user/project hooks (PreToolUse, PostToolUse, ...).
type Hooks struct{}

// MCP configures Model Context Protocol servers.
type MCP struct{}

// Agents configures subagents (max depth, parallelism, ...).
type Agents struct{}

// Workspace configures workspace trust and file listing.
type Workspace struct {
	// RequireTrust makes session.create fail with error -32006 on a
	// workspace no trust decision covers (see workspace.trust.set).
	RequireTrust bool `json:"require_trust,omitempty"`
}

// Debug configures development-only switches (for example the
// debug.fake.script RPC). Never enable in production.
type Debug struct{}
