package extmodule

import (
	"fmt"
	"sort"

	"github.com/sxh-io/sxh/internal/extensions"
)

// The skills and commands of the skill and command folders are held as
// first read (OWN-064), as Claude Code 2.1.337 caches its skill folders
// (skillDirCommands) and markdown folders (markdownFiles) until its
// skill watcher reloads them (T4, KSe), /reload-skills or
// /reload-plugins clears them. A change in a folder the watcher does not
// watch (the managed folder, a folder above the workspace, a nested
// folder, an added directory's commands) is not live: it shows at the
// next reload the watcher makes for a watched folder, or at
// /reload-skills. Held per workspace the watcher follows; a workspace
// without sessions is read afresh each time.

// heldKey is one folder of one workspace.
type heldKey struct {
	workspace string
	root      extensions.Root
}

// heldLists is what one folder gave.
type heldLists struct {
	skills   []extensions.Skill
	commands []extensions.Command
	problems []extensions.Problem
}

// heldSkills discovers the skills of roots, each folder as first read
// while the workspace is watched. The first root with a name wins.
func (m *Module) heldSkills(workspace string, roots []extensions.Root) ([]extensions.Skill, []extensions.Problem) {
	var out []extensions.Skill
	var problems []extensions.Problem
	seen := map[string]string{}
	for _, r := range roots {
		l := m.heldFolder(workspace, r, false)
		problems = append(problems, l.problems...)
		for _, s := range l.skills {
			if prev, dup := seen[s.Name]; dup {
				problems = append(problems, extensions.Problem{Path: s.Path, Message: fmt.Sprintf("skill %q is shadowed by %s", s.Name, prev)})
				continue
			}
			seen[s.Name] = s.Path
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, problems
}

// heldCommands is heldSkills for command folders.
func (m *Module) heldCommands(workspace string, roots []extensions.Root) ([]extensions.Command, []extensions.Problem) {
	var out []extensions.Command
	var problems []extensions.Problem
	seen := map[string]string{}
	for _, r := range roots {
		l := m.heldFolder(workspace, r, true)
		problems = append(problems, l.problems...)
		for _, c := range l.commands {
			if prev, dup := seen[c.Name]; dup {
				problems = append(problems, extensions.Problem{Path: c.Path, Message: fmt.Sprintf("command %q is shadowed by %s", c.Name, prev)})
				continue
			}
			seen[c.Name] = c.Path
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, problems
}

// heldFolder reads one folder, or returns it as held.
func (m *Module) heldFolder(workspace string, r extensions.Root, commands bool) heldLists {
	read := func() heldLists {
		var l heldLists
		if commands {
			l.commands, l.problems = extensions.DiscoverCommands([]extensions.Root{r})
		} else {
			l.skills, l.problems = extensions.DiscoverSkills([]extensions.Root{r})
		}
		return l
	}
	if workspace == "" || !m.skillWatched(workspace) {
		return read()
	}
	key := heldKey{workspace: workspace, root: r}
	m.mu.Lock()
	if l, ok := m.held[commands][key]; ok {
		m.mu.Unlock()
		return l
	}
	m.mu.Unlock()
	l := read()
	m.mu.Lock()
	defer m.mu.Unlock()
	if prev, ok := m.held[commands][key]; ok {
		return prev // read meanwhile: the first stands
	}
	if m.held == nil {
		m.held = map[bool]map[heldKey]heldLists{}
	}
	if m.held[commands] == nil {
		m.held[commands] = map[heldKey]heldLists{}
	}
	m.held[commands][key] = l
	return l
}

// dropHeld lets a workspace's folders be read again ("" = every
// workspace).
func (m *Module) dropHeld(workspace string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, byKey := range m.held {
		for k := range byKey {
			if workspace == "" || k.workspace == workspace {
				delete(byKey, k)
			}
		}
	}
}

// skillWatched reports whether the watcher follows a workspace.
func (m *Module) skillWatched(workspace string) bool {
	m.mu.Lock()
	w := m.skillW
	m.mu.Unlock()
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running && w.wss[workspace] != nil
}
