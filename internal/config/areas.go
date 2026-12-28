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
	// default (3, as Claude Code); a negative value disables subagents
	// (env SXH_MAX_SUBAGENT_SPAWN_DEPTH; Claude Code
	// CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH). See agents.go for the
	// effective values.
	MaxDepth int `json:"max_depth"`
	// MaxParallel bounds the running children of one session tree
	// (0 = default 64, or 32 with 4 GB of memory or less, as Claude Code 2.1.349; env SXH_MAX_CONCURRENT_SUBAGENTS;
	// Claude Code CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS).
	MaxParallel int `json:"max_parallel"`
	// SubagentEffort is the default effort level of subagents whose
	// task call and agent definition give none ("" = the parent's;
	// env SXH_SUBAGENT_EFFORT; Claude Code CLAUDE_CODE_SUBAGENT_EFFORT).
	SubagentEffort string `json:"subagent_effort,omitempty"`
	// SubagentModel is the default model of subagents whose task call
	// and agent definition name none ("" or "inherit" = the parent's;
	// an alias sonnet, opus, haiku or fable is mapped to the session's
	// provider; env SXH_SUBAGENT_MODEL; Claude Code
	// CLAUDE_CODE_SUBAGENT_MODEL).
	SubagentModel string `json:"subagent_model,omitempty"`
	// SubagentModelForce makes SubagentModel win over the task call's
	// model and the agent definition's (a call's "inherit" still means
	// the parent's; env SXH_SUBAGENT_MODEL_FORCE; Claude Code
	// CLAUDE_CODE_SUBAGENT_MODEL_FORCE).
	SubagentModelForce bool `json:"subagent_model_force,omitempty"`
	// SubagentNoSmallModels keeps subagents off small models (a model
	// whose id or display name says sonnet or haiku): such a choice is
	// replaced by the provider's opus, else the parent's model, and a
	// subagent with no larger model is not started (env
	// SXH_SUBAGENT_NO_SMALL_MODELS; Claude Code
	// CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS, which Claude Code honours
	// only for a host-managed provider; sxh on every provider, owner
	// decision 2026-12-08).
	SubagentNoSmallModels bool `json:"subagent_no_small_models,omitempty"`
	// DisableBackgroundTasks runs every subagent in the foreground
	// (run_in_background is ignored; env SXH_DISABLE_BACKGROUND_TASKS;
	// Claude Code CLAUDE_CODE_DISABLE_BACKGROUND_TASKS). By default
	// subagents run in the background.
	DisableBackgroundTasks bool `json:"disable_background_tasks,omitempty"`
	// DisableExplorePlan leaves out the built-in Explore and Plan agents
	// (env SXH_DISABLE_EXPLORE_PLAN_AGENTS; Claude Code
	// CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS).
	DisableExplorePlan bool `json:"disable_explore_plan,omitempty"`
	// DisableBuiltin leaves out every built-in agent in a
	// non-interactive session (sxh -p; env
	// SXH_AGENT_SDK_DISABLE_BUILTIN_AGENTS; Claude Code
	// CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS).
	DisableBuiltin bool `json:"disable_builtin,omitempty"`
	// WebFetchAgent adds the built-in web-fetch agent, which reads web
	// pages for a caller without a WebFetch tool of its own (env
	// SXH_WEB_FETCH_AGENT; Claude Code CLAUDE_CODE_WEB_FETCH_AGENT, off
	// by default there too, behind a server flag sxh does not read).
	WebFetchAgent bool `json:"web_fetch_agent,omitempty"`
	// AgentTeams turns Claude Code's agent teams on for interactive
	// sessions (env SXH_EXPERIMENTAL_AGENT_TEAMS; Claude Code
	// CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS): the Agent tool's name
	// spawns a teammate (docs/protocol/agents.md "Agent teams"). A
	// session also has them when its settings env sets the variable or
	// its client asks (session config agent_teams).
	AgentTeams bool `json:"agent_teams,omitempty"`
	// DisableFork turns fork mode off (env SXH_FORK_SUBAGENT=0; Claude
	// Code CLAUDE_CODE_FORK_SUBAGENT=0): the model cannot start a fork
	// (subagent_type "fork"), the Agent tool's text drops it, and an
	// interactive session offers run_in_background. /subtask still
	// forks.
	DisableFork bool `json:"disable_fork,omitempty"`
	// ForkAsked: the variable turns fork mode on in so many words
	// (SXH_FORK_SUBAGENT=1; Claude Code CLAUDE_CODE_FORK_SUBAGENT=1).
	// Then a fork of a print run is in the background whatever the call
	// says, as in an interactive session; without it a print run's fork
	// runs in the foreground when the call passes run_in_background:
	// false (Claude Code 2.1.358, live).
	ForkAsked bool `json:"fork_asked,omitempty"`
	// DisableSubagentHandback turns SubagentHandback off (env
	// SXH_DISABLE_SUBAGENT_HANDBACK; Claude Code
	// CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK, also read from a session's
	// settings env): the subagents of interactive sessions report with
	// their final text, as under -p.
	DisableSubagentHandback bool `json:"disable_subagent_handback,omitempty"`
	// TrustProjectDefinitions is the fallback trust decision for project
	// agent files (.sxh/agents, .claude/agents) when no "trust" module
	// is loaded. Default false: project files are not read.
	TrustProjectDefinitions bool `json:"trust_project_definitions"`
	// UserDir overrides the user agents directory
	// (~/.sxh/agents).
	UserDir string `json:"user_dir"`
	// MessageQueueCap bounds the undelivered inter-session messages of
	// one recipient (0 = default 50).
	MessageQueueCap int `json:"message_queue_cap"`
	// MessageHopLimit bounds chains of agent-to-agent messages without
	// client input in between (0 = default 20); see the loop guard in
	// docs/protocol/messaging.md.
	MessageHopLimit int `json:"message_hop_limit"`
	// MessageMaxBytes bounds the text of one message (0 = default
	// 64 KiB).
	MessageMaxBytes int `json:"message_max_bytes"`
	// MessageBurst bounds the messages one sender may store for one
	// recipient per minute (0 = default 20; negative = no limit).
	MessageBurst int `json:"message_burst"`
	// MessageDedupeSeconds is the window in which an identical,
	// still-undelivered message of the same sender to the same recipient
	// is answered with the first one instead of being stored again
	// (0 = default 30; negative = off).
	MessageDedupeSeconds int `json:"message_dedupe_seconds"`
	// MessageTTLSeconds is how long an undelivered message waits before
	// it expires (0 = default 7 days; negative = never).
	MessageTTLSeconds int `json:"message_ttl_seconds"`
	// IdleNoticeTTLSeconds is how long a notify_when_idle request
	// waits for its session to go idle before it is dropped and the
	// asking session told (0 = default 12 hours, as Claude Code).
	IdleNoticeTTLSeconds int `json:"idle_notice_ttl_seconds,omitempty"`
	// StallAfterSeconds is how long a running turn may go without
	// progress (no durable event and no live stream, tool output or child
	// progress) before session.overview marks it stalled and
	// session.stalled is recorded (0 = default 120; negative = off).
	StallAfterSeconds int `json:"stall_after_seconds,omitempty"`
	// AutoName lets the daemon title each session at its first prompt
	// with Claude Code's session title request (feature
	// session_auto_name). Default true; false keeps the names as given.
	AutoName *bool `json:"auto_name,omitempty"`
	// JobStateDetail lets the small, fast model write the detail of a
	// background session's jobs/<short>/state.json (Claude Code's state
	// classifier, owner decision OWN-036). Default true; false keeps the
	// heuristic detail and makes no request.
	JobStateDetail *bool `json:"job_state_detail,omitempty"`
}

// Workspace configures workspace trust and file listing.
type Workspace struct {
	// RequireTrust makes session.create fail with error -32006 on a
	// workspace no trust decision covers (see workspace.trust.set), so a
	// client asks its "Trust this folder?" question (Claude Code 2.1.353)
	// first, as Claude Code always does. Default true (Default
	// sets it; a configuration file that leaves it out keeps true, and
	// an explicit false creates sessions anywhere). Env
	// SXH_REQUIRE_TRUST. The zero value of a hand-built Config is false.
	RequireTrust bool `json:"require_trust"`
}

// Debug configures development-only switches (for example the
// debug.fake.script RPC). Never enable in production.
type Debug struct{}
