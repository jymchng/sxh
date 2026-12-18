package hooks

import (
	"context"
	"slices"
	"sync"
)

// The mods seam (docs/mods/sxh-plan.md §5, area 2): a hooks module may
// hook any settings hook event as classic.<Event>, standing in the same
// chain as the settings hooks ("the settings hooks below fold into one
// of these"). internal/mods/engine sets ModsClassic; with no mod loaded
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

// NotifyPlugin is the notification_type of the Notification hooks a
// mod's $.ui.notify runs (Claude Code 2.1.339 "plugin_notification").
const NotifyPlugin = "plugin_notification"

// Notifier runs a session's Notification hooks (settings hooks and the
// mods' classic.Notification) for one notification, in the background;
// a notifier that does not know the session does nothing.
type Notifier func(ctx context.Context, sessionID, message, title, notificationType string)

var (
	notifyMu  sync.RWMutex
	notifiers []*notifierEntry
)

// notifierEntry is a registered notifier; its pointer is its identity.
type notifierEntry struct{ n Notifier }

// AddNotifier registers a notifier (the extensions module of a daemon)
// until remove is called (the daemon closes).
func AddNotifier(n Notifier) (remove func()) {
	e := &notifierEntry{n: n}
	notifyMu.Lock()
	notifiers = append(notifiers, e)
	notifyMu.Unlock()
	return func() {
		notifyMu.Lock()
		defer notifyMu.Unlock()
		notifiers = slices.DeleteFunc(notifiers, func(x *notifierEntry) bool { return x == e })
	}
}

// RunNotification runs the Notification hooks of a mod's $.ui.notify,
// as Claude Code does for every notification it raises: notification
// type "plugin_notification", the mod's title.
func RunNotification(ctx context.Context, sessionID, message, title string) {
	notifyMu.RLock()
	list := slices.Clone(notifiers)
	notifyMu.RUnlock()
	for _, e := range list {
		e.n(ctx, sessionID, message, title, NotifyPlugin)
	}
}
