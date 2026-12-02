package event

// Interaction events (durable). See docs/protocol/interactions.md.
const (
	// InteractionRequested reports a question or plan waiting for a
	// human. Payload: {interaction_id, session_id, turn_id, call_id,
	// kind, item_id, state, payload, required_role, created_at,
	// expires_at?}.
	InteractionRequested = "interaction.requested"
	// InteractionAnswered reports the answer. Payload: the identity
	// fields plus {answer, answered_by, resolved_at}.
	InteractionAnswered = "interaction.answered"
	// InteractionCancelled reports an interaction that ended without an
	// answer (state CANCELLED or EXPIRED). Payload: the identity fields
	// plus {reason, cancelled_by, resolved_at}.
	InteractionCancelled = "interaction.cancelled"
	// PlanUpdated reports a plan file rewritten through plan.update.
	// Payload: {session_id, by, bytes, path}.
	PlanUpdated = "plan.updated"
)
