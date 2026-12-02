package event

// Phase-0 durable events (see docs/protocol.md for payloads).
const (
	// TurnStatusChanged reports a non-terminal turn status transition that
	// has no dedicated event (e.g. RUNNING <-> WAITING_FOR_APPROVAL).
	// Payload: {turn_id, session_id, from, to, reason?}.
	TurnStatusChanged = "turn.status_changed"
	// TurnQueued reports a turn accepted behind the session's active turn.
	// Payload: {turn_id, session_id, position, source}.
	TurnQueued = "turn.queued"

	// SessionConfigChanged reports a session.configure change.
	// Payload: {session_id, changed: {key: value}, by}. An empty value
	// means the key was cleared (back to the daemon default).
	SessionConfigChanged = "session.config_changed"

	// UsageRecorded reports token usage of one model call.
	// Payload: {turn_id, iteration, provider, model, input_tokens,
	// output_tokens, cache_read_tokens, cache_write_tokens, duration_ms}.
	UsageRecorded = "usage.recorded"

	// PermissionCancelled reports an approval cancelled because its
	// requesting execution went away (turn cancel, daemon restart).
	PermissionCancelled = "permission.cancelled"
)
