package nouns

import (
	"context"

	settingshooks "github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// NotifyHooks runs the person's Notification hooks for a mod's
// $.ui.notify (e as the ui.notify event carries it: text, title), as
// Claude Code does for each notification it raises. Area 4's ui.notify
// calls it once the notification is sent; the hooks run in the
// background and never hold the call.
func NotifyHooks(c *host.Call, e host.Value) {
	text := jsrt.StringField(e, "text")
	title := jsrt.StringField(e, "title")
	if title == "" {
		title = c.Mod.Name
	}
	settingshooks.RunNotification(context.WithoutCancel(c.Ctx), sessionOf(c), text, title)
}
