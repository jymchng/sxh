package extmodule

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"sort"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/extensions"
)

// Skills a session adds to its workspace's (Claude Code's skill
// locations beyond the project folders):
//
//   - the skills of the session's additional directories (--add-dir,
//     /add-dir): <dir>/.claude/skills and <dir>/.sxh/skills;
//   - nested skills: once a file under "packages/web" is read, written
//     or edited, the skills of packages/web/.claude/skills join the
//     session ("loaded on first touch").
//
// A name already taken by a skill of the workspace keeps that skill.

// nestedInPlay records the nested skill folders a touched file brings
// into a session.
func (m *Module) nestedInPlay(sessionID, workspace, path string) {
	if sessionID == "" {
		return
	}
	dirs := extensions.NestedSkillDirs(workspace, path)
	if len(dirs) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.nestedSkills == nil {
		m.nestedSkills = map[string][]string{}
	}
	for _, d := range dirs {
		if !slices.Contains(m.nestedSkills[sessionID], d) {
			m.nestedSkills[sessionID] = append(m.nestedSkills[sessionID], d)
		}
	}
}

// withSessionSkills returns the session's view with the skills of its
// additional directories and nested folders.
func (m *Module) withSessionSkills(_ context.Context, sessionID string, snap *snapshot, sessionConfig map[string]string) *snapshot {
	if snap == nil || snap.off || sessionID == "" || !snap.trusted {
		return snap
	}
	var dirs []string
	if raw := sessionConfig[application.ConfigWorkspaceRoots]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &dirs)
	}
	m.mu.Lock()
	nested := append([]string(nil), m.nestedSkills[sessionID]...)
	m.mu.Unlock()
	// The deepest nested folder first: the nearest skill wins.
	sort.Slice(nested, func(i, j int) bool { return len(nested[i]) > len(nested[j]) })
	var roots []extensions.Root
	for _, d := range append(nested, dirs...) {
		roots = append(roots, extensions.DirSkillRoots(filepath.Clean(d))...)
	}
	if len(roots) == 0 {
		return snap
	}
	extra, problems := extensions.DiscoverSkills(roots)
	if len(extra) == 0 && len(problems) == 0 {
		return snap
	}
	cp := *snap
	cp.skills = append([]extensions.Skill(nil), snap.skills...)
	cp.problems = append(append([]extensions.Problem(nil), snap.problems...), problems...)
	for _, sk := range extra {
		if _, taken := snap.skill(sk.Name); !taken {
			cp.skills = append(cp.skills, sk)
		}
	}
	sort.SliceStable(cp.skills, func(i, j int) bool { return cp.skills[i].Name < cp.skills[j].Name })
	return &cp
}
