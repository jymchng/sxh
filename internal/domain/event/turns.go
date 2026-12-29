package event

// Turn control, streaming and history events (BE-B). Payloads are
// documented in docs/protocol/turns.md and docs/protocol/history.md.

// Durable events.
const (
	// TurnSteerAccepted reports a turn.steer input stored for a running
	// turn. Payload: {session_id, turn_id, input_id, input, by}.
	TurnSteerAccepted = "turn.steer_accepted"
	// TurnSteered reports a steering input injected into its turn as a
	// user_message item. Payload: {session_id, turn_id, input_id, item_id,
	// iteration}.
	TurnSteered = "turn.steered"
	// TurnQueuedDelivered reports a queued user prompt taken by the
	// session's running turn at a tool-round boundary (mid-turn
	// delivery): the queued turn ended CANCELLED (error
	// "delivered_mid_turn") and its input became a user_message item of
	// the running turn. Payload: {session_id, turn_id, queued_turn_id,
	// item_id, input, iteration, delivered: "mid_turn"}.
	TurnQueuedDelivered = "turn.queued_delivered"
	// TurnQueuedPutBack reports a prompt a running turn had taken
	// mid-turn that went back to the queue when the turn was cancelled
	// before the model answered it (turn.cancel put_back): its
	// user_message item left the conversation and a new QUEUED turn
	// carries its input, ahead of the other queued prompts. Payload:
	// {session_id, turn_id (the cancelled turn), from_turn_id (the queued
	// turn that was delivered), queued_turn_id (the new one), item_id,
	// input}.
	TurnQueuedPutBack = "turn.queued_put_back"
	// ModelRequesting (ephemeral) announces a model request of a turn,
	// right before it is sent. Payload: {session_id, turn_id, iteration}.
	ModelRequesting = "model.requesting"

	// SessionCompacted reports a stored compaction. Payload: {session_id,
	// turn_id, item_id, from_seq, through_seq, tokens_before,
	// tokens_after, tokens_estimated, automatic, scope, memories_changed?}:
	// memories_changed lists the memory files the compacted part wrote
	// ("saved <path>", "updated <path>").
	SessionCompacted = "session.compacted"
	// SessionForked is appended to both the source session and the fork.
	// Payload: {session_id, parent_session_id, fork_session_id,
	// at_turn_id, through_seq, items_copied, name}.
	SessionForked = "session.forked"
	// SessionRewound reports a rewind. Payload: {session_id, rewind_id,
	// to_turn_id, position, mode, boundary_seq, items_hidden,
	// files: [{path, action, reason?}], not_restorable, by}.
	SessionRewound = "session.rewound"
	// SessionUnrewound reports that a rewind's hidden items are visible
	// again. Payload: {session_id, rewind_id, items_restored, by}.
	SessionUnrewound = "session.unrewound"
)

// Ephemeral events.
const (
	// ToolStarted announces a tool call of a model response before it is
	// persisted or executed. Payload: {turn_id, iteration, item_id,
	// call_id, name, index}.
	ToolStarted = "tool.started"
	// ToolPreview carries what a tool call would do, before its
	// permission check (Edit: diff hunks with file line numbers).
	// Payload: {turn_id, call_id, tool, preview}.
	ToolPreview = "tool.preview"
	// UsageEstimated is the approximate output of the model call that is
	// streaming now (streamed characters / 4). Payload: {turn_id,
	// iteration, item_id, attempt, output_tokens, approximate: true}.
	UsageEstimated = "usage.estimated"
	// MessageStarted reports a model response's first event (Anthropic
	// message_start): its message id and the usage it reported. Payload:
	// {turn_id, iteration, item_id, attempt, message_id?, usage?:
	// {input_tokens, output_tokens, cache_read_input_tokens,
	// cache_creation_input_tokens}} (feature message_started).
	MessageStarted = "message.started"
	// ProviderRetrying reports that a model call failed with a retryable
	// error and will be tried again. Payload: {turn_id, iteration,
	// attempt, max_attempts, delay_ms, kind, error, status?}.
	ProviderRetrying = "provider.retrying"
	// KeyHelperFailed reports that the provider's apiKeyHelper failed
	// while a model request of the turn was made (feature
	// key_helper_failed). Payload: {turn_id, message}; message is the
	// text after Claude Code's "apiKeyHelper failed: ".
	KeyHelperFailed = "provider.key_helper_failed"
	// SessionCompacting reports compaction progress. Payload:
	// {session_id, turn_id, automatic, phase: started|failed, error?}.
	SessionCompacting = "session.compacting"
	// SessionWindowRaised tells that the auto-compact window of a
	// session was raised for load (stored: it has its place among the
	// turn's items; feature "context_window_raised"). Payload: {session_id, turn_id,
	// from_window, to_window}.
	SessionWindowRaised = "session.context_window_raised"
	// SessionCompactionFailed is the stored form of a failed automatic
	// compaction, with the payload of session.compacting {phase:
	// "failed"} (feature "compaction_failed_event").
	SessionCompactionFailed = "session.compaction_failed"
	// SideQueryDelta streams the answer of a session.side_query. Payload:
	// {query_id, client_id, delta}.
	SideQueryDelta = "side_query.delta"
	// SideQueryRetrying reports that a side query's model request failed
	// with a retryable error and will be sent again (feature
	// side_query_retry). Payload: {session_id, query_id, client_id,
	// attempt, max_retries, retry_delay_ms, error_status?, kind, error}.
	SideQueryRetrying = "side_query.retrying"
	// TurnSendNow reports the progress of turn.send_now.
	// Payload: {session_id, turn_id, outcome, queued_turn_ids?, moved?,
	// call_ids?, tool?, reason?, via?}; outcome is raised, moved,
	// fell_back_to_cancel, delivered_early, turn_ended or withdrawn.
	TurnSendNow = "turn.send_now"
)

// FeatureKeyHelperFailed advertises the ephemeral
// provider.key_helper_failed event.
const FeatureKeyHelperFailed = "key_helper_failed"

func init() {
	RegisterEphemeral(ToolStarted, ToolPreview, UsageEstimated, MessageStarted, ProviderRetrying, KeyHelperFailed, SessionCompacting, SideQueryDelta, SideQueryRetrying, TurnSendNow, ModelRequesting)
}
