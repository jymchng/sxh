package statusline

import "github.com/sxh-io/sxh/internal/tui/theme"

// ValAutoUpdater names the auto-updater's state the app publishes
// (OWN-101): AutoUpdaterInstalled, AutoUpdaterFailed, AutoUpdaterChecking
// or "".
const ValAutoUpdater = "auto_updater"

// Auto-updater states (ValAutoUpdater).
const (
	AutoUpdaterInstalled = "installed"
	AutoUpdaterFailed    = "failed"
	AutoUpdaterChecking  = "checking"
)

// UpdaterNotice is Claude Code's auto-updater line on the notifications
// row (bundle 2.1.337 `mn`, strings in 2.1.353): `✔ Update installed ·
// Restart to update` in the success colour once a newer release is
// installed (the running sxh keeps its version), `✘ Auto-update failed ·
// Run sxh doctor` in the error colour with the command in bold, and a
// dim `Checking for updates…` during a later check. Claude Code's
// `/restart to apply` wording is behind a server gate and not used. It
// is "" when there is nothing to say.
func UpdaterNotice(c Ctx) string {
	g := "✔"
	x := "✘"
	if c.Glyphs != nil {
		g, x = c.Glyphs.Check, c.Glyphs.Cross
	}
	switch c.Val(ValAutoUpdater) {
	case AutoUpdaterInstalled:
		return c.Theme.Render(theme.Success, g+" Update installed · Restart to update")
	case AutoUpdaterFailed:
		return c.Theme.Render(theme.Error, x+" Auto-update failed · Run ") + c.Theme.RenderMerged("sxh doctor", theme.Error, theme.Heading)
	case AutoUpdaterChecking:
		return c.Theme.Render(theme.Subtle, "Checking for updates…")
	}
	return ""
}
