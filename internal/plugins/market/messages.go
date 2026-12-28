package market

import (
	"fmt"
	"strings"
)

// Claude Code's result lines (2.1.339). brand is the command name in
// hints ("claude" in Claude Code).

// Message is the line for an added marketplace.
func (a Added) Message() string {
	if a.Already {
		// Claude Code 2.1.358 (live).
		return fmt.Sprintf("Marketplace '%s' already on disk — declared in %s settings", a.Name, a.Scope)
	}
	return fmt.Sprintf("Successfully added marketplace: %s (declared in %s settings)", a.Name, a.Scope)
}

// Message is the line for a removed marketplace.
func (r Removed) Message() string { return "Successfully removed marketplace: " + r.Name }

// Message is the line for an install.
func (r InstallResult) Message() string {
	var s string
	switch {
	case r.Already && r.MarkedManual && r.InPlace:
		// Claude Code 2.1.358 (live).
		s = fmt.Sprintf("Plugin %q is already installed (scope: %s) — marked as manually installed — it loads in place from %s, so edits there take effect at the next session start or /reload-plugins", r.ID, r.Scope, r.ReadFrom)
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
	// Claude Code 2.1.358 (live: "(+ 1 dependency: alpha)", "(+ 2
	// dependencies: alpha, zeta)", of the plugin's own marketplace).
	if n := len(r.Dependencies); n > 0 {
		s += fmt.Sprintf(" (+ %d %s: %s)", n, depWord(n), strings.Join(depNames(r.ID, r.Dependencies), ", "))
	}
	if len(r.Unresolved) > 0 {
		s += fmt.Sprintf("\nDependencies still unresolved: %s\nDependencies are not installed while non-essential traffic is turned off.", strings.Join(r.Unresolved, ", "))
	}
	return s
}

func depWord(n int) string {
	if n == 1 {
		return "dependency"
	}
	return "dependencies"
}

// depNames are dependency ids as the messages name them: without the
// marketplace when it is the plugin's own.
func depNames(of string, ids []string) []string {
	_, mk := SplitID(of)
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if n, dmk := SplitID(id); dmk == mk {
			out = append(out, n)
		} else {
			out = append(out, id)
		}
	}
	return out
}

// AlsoEnabled is the tail of the enable line for the dependencies turned
// on with the plugin (Claude Code 2.1.358, live: " (also enabled 1
// dependency: alpha)").
func (t Toggled) AlsoEnabled() string {
	if len(t.Also) == 0 {
		return ""
	}
	return fmt.Sprintf(" (also enabled %d %s: %s)", len(t.Also), depWord(len(t.Also)), strings.Join(depNames(t.ID, t.Also), ", "))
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
