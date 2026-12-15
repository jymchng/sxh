package extmodule

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/extensions"
)

// Skills and commands a session adds to its workspace's (Claude Code's
// skill locations beyond the project folders):
//
//   - the skills and commands of the session's additional directories
//     (--add-dir, /add-dir) and of the folders inside its working
//     directory that /add-dir loaded: <dir>/.claude/skills,
//     <dir>/.sxh/skills and their commands folders;
//   - nested skills: once a file under "packages/web" is read, written
//     or edited, the skills of packages/web/.claude/skills join the
//     session ("loaded on first touch").
//
// A name already taken by a skill or command of the workspace keeps it.

// nestedInPlay records the nested skill folders a touched file brings
// into a session.
// It reports whether a folder joined. Once the Bash sandbox has been on
// in the session no nested folder joins (Claude Code 2.1.346: "[skills]
// Skills in .claude/skills folders below the folder Claude Code started
// in … will not load until Claude Code restarts, even if the Bash
// sandbox is turned off, because sandboxed commands can write to those
// folders").
func (m *Module) nestedInPlay(ctx context.Context, sessionID, workspace, path string) bool {
	if sessionID == "" {
		return false
	}
	dirs := extensions.NestedSkillDirs(workspace, path)
	if len(dirs) == 0 {
		return false
	}
	if m.sandboxBeenOn(ctx, sessionID) {
		m.mu.Lock()
		joined := false
		for _, d := range dirs {
			joined = joined || !slices.Contains(m.nestedSkills[sessionID], d)
		}
		if joined {
			if m.nestedWithheld == nil {
				m.nestedWithheld = map[string]bool{}
			}
			m.nestedWithheld[sessionID] = true
		}
		m.mu.Unlock()
		if joined {
			m.app.Logger().Debug("[skills] Skills in .claude/skills folders below the folder the session started in will not load until the session restarts, even if the Bash sandbox is turned off, because sandboxed commands can write to those folders.", "session", sessionID)
		}
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.nestedSkills == nil {
		m.nestedSkills = map[string][]string{}
	}
	joined := false
	for _, d := range dirs {
		if !slices.Contains(m.nestedSkills[sessionID], d) {
			m.nestedSkills[sessionID] = append(m.nestedSkills[sessionID], d)
			joined = true
		}
	}
	return joined
}

// sandboxBeenOn reports whether the Bash sandbox is or has been on in
// the session.
func (m *Module) sandboxBeenOn(ctx context.Context, sessionID string) bool {
	m.mu.Lock()
	seen := m.sandboxSeen[sessionID]
	m.mu.Unlock()
	if seen {
		return true
	}
	st, err := m.app.SandboxStatus(ctx, sessionID)
	if err != nil || !st.Enabled {
		return false
	}
	m.mu.Lock()
	if m.sandboxSeen == nil {
		m.sandboxSeen = map[string]bool{}
	}
	m.sandboxSeen[sessionID] = true
	m.mu.Unlock()
	return true
}

// sessionDirs lists a session's additional directories, then the
// folders inside its working directory that /add-dir loaded.
func sessionDirs(sessionConfig map[string]string) []string {
	var dirs []string
	for _, key := range []string{application.ConfigWorkspaceRoots, application.ConfigExtensionDirs} {
		var list []string
		if raw := sessionConfig[key]; raw != "" && json.Unmarshal([]byte(raw), &list) == nil {
			dirs = append(dirs, list...)
		}
	}
	return dirs
}

// sessionList is what a session's own folders gave (withSessionSkills).
type sessionList struct {
	roots    string
	skills   []extensions.Skill
	commands []extensions.Command
	problems []extensions.Problem
}

// sessionLists reads the skills and commands of a session's own
// folders. While ConfigChange hooks decide on (or blocked) a change of
// the workspace's skill folders (frozenWS, skills_watch.go), the lists
// last read stay.
func (m *Module) sessionLists(sessionID, workspace string, roots, cmdRoots []extensions.Root) ([]extensions.Skill, []extensions.Command, []extensions.Problem) {
	var sig strings.Builder
	for _, r := range append(append([]extensions.Root(nil), roots...), cmdRoots...) {
		sig.WriteString(r.Dir + "\x00")
	}
	m.mu.Lock()
	c := m.sessionCache[sessionID]
	frozen := m.frozenWS[workspace]
	m.mu.Unlock()
	if frozen && c != nil && c.roots == sig.String() {
		return c.skills, c.commands, c.problems
	}
	extra, problems := extensions.DiscoverSkills(roots)
	cmds, cmdProblems := extensions.DiscoverCommands(cmdRoots)
	problems = append(problems, cmdProblems...)
	m.mu.Lock()
	if m.sessionCache == nil {
		m.sessionCache = map[string]*sessionList{}
	}
	m.sessionCache[sessionID] = &sessionList{roots: sig.String(), skills: extra, commands: cmds, problems: problems}
	m.mu.Unlock()
	return extra, cmds, problems
}

// withSessionSkills returns the session's view with the skills of its
// additional directories and nested folders, and the commands of its
// additional directories.
func (m *Module) withSessionSkills(_ context.Context, sessionID string, snap *snapshot, sessionConfig map[string]string) *snapshot {
	if snap == nil || snap.off || sessionID == "" || !snap.trusted {
		return snap
	}
	dirs := sessionDirs(sessionConfig)
	m.mu.Lock()
	nested := append([]string(nil), m.nestedSkills[sessionID]...)
	m.mu.Unlock()
	// The deepest nested folder first: the nearest skill wins.
	sort.Slice(nested, func(i, j int) bool { return len(nested[i]) > len(nested[j]) })
	var roots, cmdRoots []extensions.Root
	for _, d := range append(nested, dirs...) {
		roots = append(roots, extensions.DirSkillRoots(filepath.Clean(d))...)
	}
	for _, d := range dirs {
		cmdRoots = append(cmdRoots, extensions.DirCommandRoots(filepath.Clean(d))...)
	}
	if len(roots) == 0 {
		return snap
	}
	extra, cmds, problems := m.sessionLists(sessionID, snap.workspace, roots, cmdRoots)
	if len(extra) == 0 && len(cmds) == 0 && len(problems) == 0 {
		return snap
	}
	cp := *snap
	cp.skills = append([]extensions.Skill(nil), snap.skills...)
	cp.commands = append([]extensions.Command(nil), snap.commands...)
	cp.problems = append(append([]extensions.Problem(nil), snap.problems...), problems...)
	taken := func(name string) bool {
		if _, ok := cp.skill(name); ok {
			return true
		}
		return slices.ContainsFunc(cp.commands, func(c extensions.Command) bool { return c.Name == name })
	}
	for _, sk := range extra {
		if _, ok := snap.skill(sk.Name); !ok {
			cp.skills = append(cp.skills, sk)
		}
	}
	for _, c := range cmds {
		if !taken(c.Name) {
			cp.commands = append(cp.commands, c)
		}
	}
	sort.SliceStable(cp.skills, func(i, j int) bool { return cp.skills[i].Name < cp.skills[j].Name })
	sort.SliceStable(cp.commands, func(i, j int) bool { return cp.commands[i].Name < cp.commands[j].Name })
	return &cp
}
