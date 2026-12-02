package event

// Models/usage area events (docs/protocol/models.md).
const (
	// ModelFallback (durable) reports that a turn switched to the
	// provider's fallback model because the primary stayed overloaded
	// or unavailable after retries. It stays switched for the rest of
	// the turn. Payload: {turn_id, iteration, from:{provider, model},
	// to:{provider, model}, reason, error_kind}.
	ModelFallback = "model.fallback"
)
