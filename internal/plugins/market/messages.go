package market

import (
	"fmt"
	"strings"
)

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
	var s string
	switch {
	case r.Already && r.MarkedManual:
		s = fmt.Sprintf("Plugin %q is already installed (scope: %s). It is now marked as manually installed.", r.ID, r.Scope)
	case r.Already:
		s = fmt.Sprintf("Plugin %q is already installed (scope: %s) — it loads in place from %s, so edits there take effect at the next session start or /reload-plugins", r.ID, r.Scope, r.ReadFrom)
	default:
		s = fmt.Sprintf("Successfully installed plugin: %s (scope: %s)", r.ID, r.Scope)
		if r.LFSPointers {
			name, _ := SplitID(r.ID)
			s += fmt.Sprintf(". Note: %q came with Git LFS pointers in place of some files. If it doesn't work, ask its author to move them out of Git LFS", name)
		}
	}
	// The success message lists the dependencies (docs plugins/install);
	// the wording is sxh's guess.
	if len(r.Dependencies) > 0 {
		s += fmt.Sprintf("\nAlso installed and enabled its dependencies: %s", strings.Join(r.Dependencies, ", "))
	}
	if len(r.Unresolved) > 0 {
		s += fmt.Sprintf("\nDependencies still unresolved: %s\nDependencies are not installed while non-essential traffic is turned off.", strings.Join(r.Unresolved, ", "))
	}
	return s
}

// Message is the line for a plugin update.
func (u Updated) Message() string {
	if u.Current {
		return fmt.Sprintf("%s is already at the latest version (%s).", u.Name, u.New)
	}
	s := fmt.Sprintf("Plugin %q updated from %s to %s for scope %s. Restart to apply changes.", u.Name, u.Old, u.New, u.Scope)
	if u.LFSPointers {
		// Claude Code 2.1.353 (captures/cc-2.1.353/plugin-lfs): a space,
		// and a closing period, unlike the install line's note.
		s += fmt.Sprintf(" Note: %q came with Git LFS pointers in place of some files. If it doesn't work, ask its author to move them out of Git LFS.", u.Name)
	}
	return s
}

// UpdatedMarketplaces is the line for `marketplace update` of all.
func UpdatedMarketplaces(n int) string {
	if n == 1 {
		return "Successfully updated 1 marketplace"
	}
	return fmt.Sprintf("Successfully updated %d marketplaces", n)
}
