package permissions

import (
	"path/filepath"
	"strings"
)

// Hook scripts in auto mode (Claude Code 2.1.346: "Changed auto mode to
// check Claude's edits to scripts that your PreToolUse and
// PermissionRequest hooks run"). Those hooks decide what the model may
// do, so a model that rewrites one decides for itself. Auto mode runs
// the edits acceptEdits would allow without its classifier; an edit of
// such a script is taken off that fast path and reviewed like a shell
// command. The other modes do not change: acceptEdits allows the edit,
// default asks.

// editsHookScript returns the hook script a call edits ("" when none):
// the file of a file edit tool, or an operand a file command writes.
func editsHookScript(q Query) string {
	if len(q.HookScripts) == 0 {
		return ""
	}
	is := func(p string) bool {
		if p == "" {
			return false
		}
		p = filepath.Clean(p)
		for _, h := range q.HookScripts {
			if h == p {
				return true
			}
			// A command that removes or replaces a folder holding the
			// script edits it too.
			if strings.HasPrefix(h, strings.TrimSuffix(p, "/")+"/") {
				return true
			}
		}
		return false
	}
	if isFileEditTool(q.Tool) {
		if q.Path != nil {
			for _, p := range pathSpellings(q) {
				if is(p) {
					return p
				}
			}
			return ""
		}
		p := q.Resource
		if p != "" && !filepath.IsAbs(p) && q.WorkspaceRoot != "" {
			p = filepath.Join(q.WorkspaceRoot, p)
		}
		if is(p) {
			return p
		}
		return ""
	}
	if !isShellTool(q.Effects) {
		return ""
	}
	for _, sp := range shellPaths(q.Resource, q.Home, shellCwd(q)) {
		if sp.Write && filepath.IsAbs(sp.Path) && is(sp.Path) {
			return sp.Path
		}
	}
	return ""
}
