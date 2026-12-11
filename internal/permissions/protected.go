package permissions

import (
	"path"
	"path/filepath"
	"strings"
)

// Protected paths: writes to repository state, sxh configuration, editor
// and hook configuration and shell start-up files always ask, in every
// mode including acceptEdits and bypassPermissions (dontAsk and plan deny
// them). Only an allow rule naming the exact path lifts the prompt.
var (
	protectedDirs = map[string]bool{
		".git": true, ".sxh": true, ".vscode": true,
		".idea": true, ".husky": true, ".ssh": true,
	}
	protectedFiles = map[string]bool{
		".gitconfig": true, ".gitmodules": true, ".bashrc": true,
		".bash_profile": true, ".bash_login": true, ".bash_logout": true,
		".zshrc": true, ".zprofile": true, ".zshenv": true, ".zlogin": true,
		".profile": true, ".envrc": true, ".mcp.json": true, ".npmrc": true,
		".ripgreprc": true,
	}
)

// ProtectedPath reports why a file path is protected ("" when it is not):
// one of its components is a protected directory (.git, .sxh, ...) or its
// base name is a protected file (shell rc files, .gitconfig, ...).
func ProtectedPath(p string) string {
	if p == "" {
		return ""
	}
	clean := path.Clean(filepath.ToSlash(p))
	parts := strings.Split(clean, "/")
	for _, part := range parts {
		if protectedDirs[part] {
			return part + "/ is a protected directory"
		}
	}
	if base := parts[len(parts)-1]; protectedFiles[base] {
		return base + " is a protected file"
	}
	return ""
}

// ProtectedPaths lists the protected directory and file names (for
// permission.rules.list and documentation).
func ProtectedPaths() (dirs, files []string) {
	for d := range protectedDirs {
		dirs = append(dirs, d)
	}
	for f := range protectedFiles {
		files = append(files, f)
	}
	sortStrings(dirs)
	sortStrings(files)
	return dirs, files
}

// Risk grades a request for the approval prompt: high-risk requests
// default the prompt focus to "No" and show a destructive-action warning.
type Risk string

const (
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

// floorOf returns the reason a request must always ask, whatever the mode
// and the allow rules say: a write to a protected path or the removal of a
// critical path. "" means no floor.
//
// In bypassPermissions mode only the removal of a critical path keeps its
// floor, as in Claude Code 2.1.337: its "dangerous removal" check is the
// one that survives the mode, while writes to .git, .claude and the other
// protected paths run without a prompt there
// (docs/cc-parity/permission-modes.md, bypassPermissions).
func floorOf(q Query) string {
	// A command or a search that could read the stored API keys asks in
	// every mode, bypassPermissions included (secrets.go).
	if why := secretFloor(q); why != "" {
		return why
	}
	if why := criticalFloor(q); why != "" || q.Mode == ModeBypass {
		return why
	}
	switch {
	case isShellTool(q.Effects):
		if t := protectedShellTarget(q.Resource, q.WorkspaceRoot); t != "" {
			return "writing to " + t + " is always confirmed (" + ProtectedPath(t) + ")"
		}
	case isFileEditTool(q.Tool):
		if why := protectedFileOf(q); why != "" {
			return "writing to " + q.Resource + " is always confirmed (" + why + ")"
		}
	}
	return ""
}

// protectedShellTarget finds a protected path among the output
// redirections and file-command arguments of a shell command.
func protectedShellTarget(cmd, root string) string {
	p := parseShell(cmd)
	for _, t := range p.Redirects {
		if ProtectedPath(t) != "" {
			return t
		}
	}
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) < 2 || !(fileCommands[argv[0]] || oneOf(argv[0], "tee", "sed", "ln", "chmod", "chown", "truncate", "install")) {
			continue
		}
		for _, a := range argv[1:] {
			if !strings.HasPrefix(a, "-") && ProtectedPath(a) != "" {
				return a
			}
		}
	}
	return ""
}

// riskOf grades a request (see Risk).
func riskOf(q Query, floor string) Risk {
	if floor != "" {
		return RiskHigh
	}
	switch {
	case isShellTool(q.Effects):
		if dangerousShell(q.Resource) {
			return RiskHigh
		}
		if ReadOnlyShellCommand(q.Resource) {
			return RiskLow
		}
		return RiskMedium
	case isFileEditTool(q.Tool):
		if outsidePath(q) {
			return RiskMedium // outside the working directories
		}
		return RiskLow
	case len(q.Effects) == 0, hasClass(q.Effects, EffectClassWrite), hasClass(q.Effects, EffectClassNetwork):
		return RiskMedium
	}
	return RiskLow
}

// criticalFloor is the floor of a shell command that removes a critical
// path (the file system root, the home directory, the workspace itself).
func criticalFloor(q Query) string {
	if !isShellTool(q.Effects) {
		return ""
	}
	if arg := CriticalRemoval(q.Resource, q.WorkspaceRoot, q.Home); arg != "" {
		return "removing " + arg + " is always confirmed (critical path)"
	}
	return ""
}
