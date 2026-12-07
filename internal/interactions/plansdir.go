package interactions

import (
	"context"

	"path/filepath"
	"strings"
	"time"
)

// plansDirectory resolves the plansDirectory setting of a session: a
// directory for its plan file, relative to the project root (the
// session's workspace). "" keeps the default directory (<data_dir>/plans,
// Claude Code's ~/.claude/plans).
func (m *Module) plansDirectory(sessionID string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil || sess.WorkspacePath == "" {
		return ""
	}
	snap, err := m.app.SettingsForSession(ctx, sessionID)
	if err != nil {
		return ""
	}
	v, _ := snap.String("plansDirectory")
	if v == "" {
		return ""
	}
	dir, ok := PlansDirIn(sess.WorkspacePath, v)
	if !ok {
		m.app.Logger().Error("plansDirectory must be within project root, outside the .claude folders that Claude Code loads files from, with no backslash in its path off Windows: "+v, "session", sessionID)
		return ""
	}
	return dir
}

// claudeLoadDirs are the .claude folders Claude Code loads files from; a
// plan directory may not be inside one.
var claudeLoadDirs = map[string]bool{"agents": true, "commands": true, "output-styles": true, "routines": true, "rules": true, "skills": true, "workflows": true}

// PlansDirIn resolves a plansDirectory value against the project root
// as Claude Code 2.1.337 does: the directory (relative paths are joined
// to root) must be root or inside it, with no backslash, and its closest
// existing ancestor must resolve, through symbolic links, inside the
// root's canonical path; neither the path nor its resolved form may lie
// in one of the .claude folders Claude Code loads files from (.claude/
// agents, commands, output-styles, routines, rules, skills, workflows).
func PlansDirIn(root, v string) (string, bool) {
	if strings.Contains(v, `\`) {
		return "", false
	}
	root = filepath.Clean(root)
	canon, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	dir := v
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	dir = filepath.Clean(dir)
	if !inside(dir, root) || inLoadDir(dir) {
		return "", false
	}
	for p := dir; ; {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			rel, _ := filepath.Rel(p, dir)
			full := filepath.Join(real, rel)
			return dir, inside(real, canon) && !inLoadDir(full)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", false
		}
		p = parent
	}
}

func inside(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
}

func inLoadDir(p string) bool {
	parts := strings.Split(p, string(filepath.Separator))
	for i := 1; i < len(parts); i++ {
		if parts[i-1] == ".claude" && claudeLoadDirs[parts[i]] {
			return true
		}
	}
	return false
}
