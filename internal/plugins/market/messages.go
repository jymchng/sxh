package market

import "fmt"

// Claude Code's result lines (2.1.339). brand is the command name in
// hints ("claude" in Claude Code).

// Message is the line for an added marketplace.
func (a Added) Message() string {
	return fmt.Sprintf("Successfully added marketplace: %s (declared in %s settings)", a.Name, a.Scope)
}

// Message is the line for a removed marketplace.
func (r Removed) Message() string { return "Successfully removed marketplace: " + r.Name }

// Message is the line for an install.
func (r InstallResult) Message() string {
	if r.Already {
		return fmt.Sprintf("Plugin %q is already installed (scope: %s) — it loads in place from %s, so edits there take effect at the next session start or /reload-plugins", r.ID, r.Scope, r.ReadFrom)
	}
	return fmt.Sprintf("Successfully installed plugin: %s (scope: %s)", r.ID, r.Scope)
}

// Message is the line for a plugin update.
func (u Updated) Message() string {
	if u.Current {
		return fmt.Sprintf("%s is already at the latest version (%s).", u.Name, u.New)
	}
	return fmt.Sprintf("Plugin %q updated from %s to %s for scope %s. Restart to apply changes.", u.Name, u.Old, u.New, u.Scope)
}

// UpdatedMarketplaces is the line for `marketplace update` of all.
func UpdatedMarketplaces(n int) string {
	if n == 1 {
		return "Successfully updated 1 marketplace"
	}
	return fmt.Sprintf("Successfully updated %d marketplaces", n)
}
