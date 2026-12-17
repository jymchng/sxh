package event

// Events of the context area (docs/protocol/derived-state.md).
const (
	// ContextChanged carries the session's context level after a model
	// call reported its usage or a compaction ran (PERF-WIRE-15): the
	// fields of session.context the footer and the context warning read,
	// equal to what session.context answers at that moment. It is
	// ephemeral and sent only to subscriptions that asked for it
	// (events.subscribe {accept: ["context_changed"]}); a client that
	// missed it reads session.context.
	ContextChanged = "context.changed"
)

func init() { RegisterEphemeral(ContextChanged) }
