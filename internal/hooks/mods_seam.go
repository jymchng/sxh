package hooks

import "context"

// The mods seam (docs/mods/sxh-plan.md §5, area 2): a hooks module may
// hook any settings hook event as classic.<Event>, standing in the same
// chain as the settings hooks ("the settings hooks below fold into one
// of these"). internal/mods/events sets ModsClassic; with no mod loaded
// it is nil or answers core at once.

// ModsClassicFunc raises classic.<event> for one run of the event's
// settings hooks; core runs them (with the payload as the mods passed
// it on) and its Result is what the mods fold their answers into.
type ModsClassicFunc func(ctx context.Context, event string, payload Payload, core func(ctx context.Context, payload Payload) Result) Result

// ModsClassic is set by the mods host wiring.
var ModsClassic ModsClassicFunc

// RunClassic runs an event's settings hooks under the session's mods.
func RunClassic(ctx context.Context, event string, payload Payload, core func(ctx context.Context, payload Payload) Result) Result {
	if f := ModsClassic; f != nil {
		return f(ctx, event, payload, core)
	}
	return core(ctx, payload)
}

// ModsHookedFunc reports whether a session's mods hook classic.<event>.
type ModsHookedFunc func(sessionID, event string) bool

// ModsHooked is set by the mods host wiring.
var ModsHooked ModsHookedFunc

// ClassicHooked reports whether a mod hooks classic.<event>: the event
// then fires even with no settings hook configured for it.
func ClassicHooked(sessionID, event string) bool {
	if f := ModsHooked; f != nil {
		return f(sessionID, event)
	}
	return false
}
