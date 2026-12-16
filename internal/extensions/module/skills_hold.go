package extmodule

import (
	"fmt"
	"sort"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/outputstyles"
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
	m.promptChanged()
	return l
}

// heldAgentList is one agents folder as first read.
type heldAgentList struct {
	defs  []agents.Definition
	diags []agents.Diagnostic
}

// heldStyleList is one output-styles folder as first read.
type heldStyleList struct {
	styles   []outputstyles.Style
	problems []outputstyles.Problem
}

// Kinds of the folders holdFolder holds besides skills and commands.
const (
	heldKindAgents = "agents"
	heldKindStyles = "output-styles"
)

// heldAgents is the application's AgentFolderReader: while the watcher
// follows the workspace, an agents folder is held as first read, as
// Claude Code keeps its agentDefinitions until a watched change
// (reloadCommandsAndAgents), /reload-skills or /reload-plugins (KSe)
// clears them; an agent edited in a folder nobody watches (managed,
// parent, main checkout) shows after the next reload (OWN-064).
func (m *Module) heldAgents(workspace, key string, read func() ([]agents.Definition, []agents.Diagnostic)) ([]agents.Definition, []agents.Diagnostic) {
	l := m.holdFolder(heldKindAgents, workspace, key, func() any {
		defs, diags := read()
		return heldAgentList{defs: defs, diags: diags}
	}).(heldAgentList)
	return l.defs, l.diags
}

// heldStyles is the application's StyleFolderReader: an output-styles
// folder is held as first read while the watcher follows the
// workspace, through reloads and watched changes alike, until the
// workspace's last session ends. Claude Code 2.1.346 (live) keeps its
// outputStyleDirStyles for the life of the process: neither
// /reload-skills, /reload-plugins nor a watched change reads an edited
// or new style file again.
func (m *Module) heldStyles(workspace, key string, read func() ([]outputstyles.Style, []outputstyles.Problem)) ([]outputstyles.Style, []outputstyles.Problem) {
	l := m.holdFolder(heldKindStyles, workspace, key, func() any {
		styles, problems := read()
		return heldStyleList{styles: styles, problems: problems}
	}).(heldStyleList)
	return l.styles, l.problems
}

// holdFolder reads one folder of a kind, or returns it as held.
func (m *Module) holdFolder(kind, workspace, key string, read func() any) any {
	if workspace == "" || !m.skillWatched(workspace) {
		return read()
	}
	k := [3]string{kind, workspace, key}
	m.mu.Lock()
	if l, ok := m.heldDirs[k]; ok {
		m.mu.Unlock()
		return l
	}
	m.mu.Unlock()
	l := read()
	m.mu.Lock()
	defer m.mu.Unlock()
	if prev, ok := m.heldDirs[k]; ok {
		return prev // read meanwhile: the first stands
	}
	if m.heldDirs == nil {
		m.heldDirs = map[[3]string]any{}
	}
	m.heldDirs[k] = l
	m.promptChanged()
	return l
}

// dropHeldStyles lets a workspace's output-styles folders be read again
// (its last session ended; "" = every workspace).
func (m *Module) dropHeldStyles(workspace string) {
	defer m.promptChanged()
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.heldDirs {
		if k[0] == heldKindStyles && (workspace == "" || k[1] == workspace) {
			delete(m.heldDirs, k)
		}
	}
}

// dropHeld lets a workspace's folders be read again ("" = every
// workspace).
func (m *Module) dropHeld(workspace string) {
	defer m.promptChanged()
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.heldDirs {
		if k[0] == heldKindAgents && (workspace == "" || k[1] == workspace) {
			delete(m.heldDirs, k)
		}
	}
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
