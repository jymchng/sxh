package server

import (
	"slices"

	"github.com/sxh-io/sxh/internal/domain/event"
)

// Pushed derived state (PERF-WIRE-15, docs/protocol/derived-state.md):
// state a client used to read again after events comes as an event
// carrying the value, sent only on the subscriptions that ask for it
// with events.subscribe {accept: [...]}.

// FeatureContextChangedEvent advertises context.changed: a subscription
// that accepts "context.changed" receives the session's context level
// after each model call (debounced 150 ms) and each compaction, equal
// to what session.context answers then.
const FeatureContextChangedEvent = "context_changed_event"

func init() { RegisterFeatures(FeatureContextChangedEvent) }

// optionalEventNames are the accept names that select optional events.
var optionalEventNames = []string{event.ContextChanged, event.ModelRequesting}

// optionalEvents keeps the optional event names of an accept list.
func optionalEvents(accept []string) []string {
	var out []string
	for _, a := range accept {
		if slices.Contains(optionalEventNames, a) {
			out = append(out, a)
		}
	}
	return out
}
