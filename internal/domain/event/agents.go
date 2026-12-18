package event

// Subagent events (BE-E2), written to the PARENT session's log. See
// docs/protocol/agents.md §4.
const (
	// SubagentStarted reports a child run starting (spawn or resume).
	// Payload: {child_session_id, call_id, turn_id, child_turn_id,
	// description, subagent_type, background, model, depth, run, source?}.
	SubagentStarted = "subagent.started"
	// SubagentProgress (ephemeral) reports a running child's activity.
	// Payload: {child_session_id, activity, tool?, phase?, tokens?,
	// command?, call_id?, background?} (command for an Bash call).
	SubagentProgress = "subagent.progress"
	// SubagentRetry (ephemeral) reports that a running child's model
	// call failed with a retryable error and will be tried again (Claude
	// Code's agent_api_retry progress, the SDK's subagent_retry).
	// Payload: {child_session_id, call_id, subagent_type, attempt,
	// max_retries, retry_delay_ms, error_status (null when the failure
	// had no HTTP status), error_category}.
	SubagentRetry = "subagent.retry"
	// AgentBudgetHalt (durable, on the root session) reports that the
	// background subagents of a headless session tree were stopped
	// because the tree spent its budget (max_budget_usd). Payload:
	// {spent_usd, max_budget_usd, stopped: [child ids], message}.
	AgentBudgetHalt = "agent.budget_halt"
	// SubagentSummary (ephemeral) reports a background child's progress
	// label (Claude Code's agent summary, every 30 s while it runs).
	// Payload: {child_session_id, summary}.
	SubagentSummary = "subagent.summary"
	// SubagentBlocked (ephemeral) reports that the auto mode classifier
	// blocked a call of a child, or gave no verdict for it. It goes to
	// every ancestor's log subscribers; the durable record is the
	// child's permission.blocked. Payload: the child's permission.blocked
	// payload plus {child_session_id}.
	SubagentBlocked = "subagent.blocked"
	// SubagentCompleted reports the end of a child run. Payload:
	// {child_session_id, call_id, child_turn_id, status, result_preview,
	// error?, usage?, background, duration_ms, run}.
	SubagentCompleted = "subagent.completed"
	// SubagentWaiting reports, once per ended child turn, that the run
	// stays open on background work the child started (AGENT-11).
	// Payload: {child_session_id, call_id, child_turn_id, description,
	// shells, agents, descriptions?, since, run, activity, duration_ms}.
	SubagentWaiting = "subagent.waiting"
	// SubagentShells (ephemeral) reports how many background shells a
	// child runs, when one starts or ends. Payload: {child_session_id,
	// shells, processes: [{id, command, name?, started_at}]}.
	SubagentShells = "subagent.shells"
	// SubagentBackgrounded reports that a client moved a running
	// foreground child to the background (agent.background). Payload:
	// {child_session_id, call_id, turn_id, description, by_client}.
	SubagentBackgrounded = "subagent.backgrounded"
	// SessionStalled / SessionUnstalled: a running turn made no progress
	// for agents.stall_after_seconds, and later progressed again (HUB-03).
	SessionStalled   = "session.stalled"
	SessionUnstalled = "session.unstalled"
	// SessionJobState reports the job state a session's ended turn was
	// given (Claude Code's state.json after its end-of-turn classifier;
	// feature overview_working), when it changes: session.overview
	// groups the session by it. Payload: {turn_id, state, tempo, needs?,
	// detail?, result?}.
	SessionJobState = "session.job_state"
	// SubagentForegrounded reports that a client brought a running
	// background child to the foreground (agent.foreground). Payload:
	// {child_session_id, call_id, description, by_client}.
	SubagentForegrounded = "subagent.foregrounded"
	// SubagentAttention mirrors a descendant's approval or interaction
	// into every ancestor. Payload: {child_session_id, kind, state,
	// approval_id?, interaction_id?, tool?, summary?, via_session_id?}.
	SubagentAttention = "subagent.attention"
)

// Inter-session messaging events (BE-E2). See docs/protocol/messaging.md
// §6.
const (
	// MessageSent (sender log). Payload: {message_id, to_session_id,
	// outcome, preview, wake, turn_id?}.
	MessageSent = "message.sent"
	// MessageReceived (recipient log). Payload: {message_id,
	// from_session_id, from_label, relation, preview, wake,
	// queued_messages}.
	MessageReceived = "message.received"
	// MessageDelivered (recipient log). Payload: {message_id,
	// from_session_id, turn_id, item_id, queued_messages}.
	MessageDelivered = "message.delivered"
	// MessageFailed (recipient log). Payload: {message_id, reason,
	// queued_messages}.
	MessageFailed = "message.failed"
	// MessageRefused (recipient log). Payload: {message_id,
	// from_session_id, from_label, relation, reason, preview, kind, ...}.
	MessageRefused = "message.refused"
	// MessageExpired (recipient log). Payload: {message_id,
	// from_session_id, queued_messages}.
	MessageExpired = "message.expired"
	// MessageCancelled (recipient log). Payload: {message_id,
	// from_session_id, queued_messages, by_client_id}.
	MessageCancelled = "message.cancelled"
)

func init() {
	RegisterEphemeral(SubagentProgress, SubagentRetry, SubagentSummary, SubagentBlocked, SubagentShells)
}
