package agents

import (
	"context"
	"fmt"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/frontyaml"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// TrustChecker decides whether project-level files of a workspace may be
// loaded. The permissions workstream provides the implementation (module
// "trust"); the interface is declared here so there is no compile
// dependency on it.
type TrustChecker interface {
	Trusted(ctx context.Context, path string) (bool, error)
}

// TrustFunc adapts a function to TrustChecker.
type TrustFunc func(ctx context.Context, path string) (bool, error)

// Trusted implements TrustChecker.
func (f TrustFunc) Trusted(ctx context.Context, path string) (bool, error) { return f(ctx, path) }

// Diagnostic reports a definition file that was not loaded.
type Diagnostic struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Set is the result of a discovery: the effective definitions (one per
// name, highest precedence wins) and what was skipped.
type Set struct {
	Definitions []Definition `json:"definitions"`
	// Shadowed lists definitions hidden by a higher-precedence one with
	// the same name.
	Shadowed    []Definition `json:"shadowed,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
	// WorkspaceTrusted reports the trust decision used; when false the
	// project directories were not read at all.
	WorkspaceTrusted bool `json:"workspace_trusted"`
	// ProjectSkipped is true when project agent files exist but were
	// skipped because the workspace is not trusted.
	ProjectSkipped bool `json:"project_skipped,omitempty"`
}

// Get returns the effective definition named name.
func (s Set) Get(name string) (Definition, bool) {
	for _, d := range s.Definitions {
		if d.Name == name {
			return d, true
		}
	}
	return Definition{}, false
}

// Names lists the effective definition names in order.
func (s Set) Names() []string {
	out := make([]string, 0, len(s.Definitions))
	for _, d := range s.Definitions {
		out = append(out, d.Name)
	}
	return out
}

// Locations tells Discover where to look.
type Locations struct {
	// WorkspaceRoot is the session workspace ("" skips project files).
	WorkspaceRoot string
	// UserDir is the user agents directory (normally ~/.sxh/agents); ""
	// skips it.
	UserDir string
	// Trusted is the trust decision for WorkspaceRoot.
	Trusted bool
	// ManagedDir is the managed agents directory (<folder of the
	// managed settings file>/.claude/agents, Claude Code's policy
	// agents); "" skips it. Its definitions win over every other source.
	ManagedDir string
	// Builtins are the switches of the built-in agents.
	Builtins Builtins
	// NoWorktreeFallback leaves out the main checkout's agents in a
	// linked git worktree (a project configuration root is in use).
	NoWorktreeFallback bool
	// Load reads one agents folder (nil: LoadDir). The daemon passes a
	// reader that holds each folder as first read until a reload, as
	// Claude Code caches its agent definitions.
	Load Loader
}

// Loader reads the definitions of one agents folder: dir, the source
// its definitions get, and the root their real paths must stay under
// ("" for none).
type Loader func(dir, source, root string) ([]Definition, []Diagnostic)

// LoadDir reads one agents folder from disk (recursively).
func LoadDir(dir, source, root string) ([]Definition, []Diagnostic) {
	return loadDir(dir, source, root)
}

func (l Loader) or() Loader {
	if l == nil {
		return LoadDir
	}
	return l
}

// ManagedAgentsDir returns the managed agents directory of a managed
// settings file ("" for "").
func ManagedAgentsDir(managedSettings string) string {
	if managedSettings == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(managedSettings), ".claude", "agents")
}

// ProjectDirs are the project-level agent directories relative to the
// workspace root, in precedence order.
var ProjectDirs = []string{filepath.Join(".sxh", "agents"), filepath.Join(".claude", "agents")}

// UserAgentsDir returns the default user agents directory.
func UserAgentsDir() string { return sxhhome.Path(sxhhome.AgentsDir) }

// Discover loads the agent definitions visible to a session: managed
// files, project files (only when loc.Trusted), then user files, then
// the built-ins. Precedence on equal names, as Claude Code: managed >
// .sxh/agents > .claude/agents > user > builtin (the session's --agents
// JSON goes between managed and project, Overlay). Directories are read
// recursively. It never fails: unreadable or invalid files become
// diagnostics.
func Discover(loc Locations) Set {
	set := Set{WorkspaceTrusted: loc.Trusted}
	load := loc.Load.or()
	var ordered []Definition
	if loc.ManagedDir != "" {
		defs, diags := load(loc.ManagedDir, SourceManaged, "")
		ordered = append(ordered, defs...)
		set.Diagnostics = append(set.Diagnostics, diags...)
	}
	if loc.WorkspaceRoot != "" {
		// Claude Code 2.1.337 reads the project agents as its skills and
		// commands: from the workspace up to its repository root (never
		// the home folder), then, in a linked git worktree without its
		// own .claude/agents, the main checkout's (extensions.
		// ProjectKindDirs).
		for _, pd := range extensions.ProjectKindDirs(loc.WorkspaceRoot, "agents", !loc.NoWorktreeFallback) {
			dir := pd.Dir
			if !loc.Trusted {
				if hasAgentFiles(dir) {
					set.ProjectSkipped = true
				}
				continue
			}
			defs, diags := load(dir, SourceProject, filepath.Dir(filepath.Dir(dir)))
			ordered = append(ordered, defs...)
			set.Diagnostics = append(set.Diagnostics, diags...)
		}
	}
	if loc.UserDir != "" {
		defs, diags := load(loc.UserDir, SourceUser, "")
		ordered = append(ordered, defs...)
		set.Diagnostics = append(set.Diagnostics, diags...)
	}
	ordered = append(ordered, BuiltinFor(loc.Builtins)...)
	seen := map[string]bool{}
	for _, d := range ordered {
		if seen[d.Name] {
			set.Shadowed = append(set.Shadowed, d)
			continue
		}
		seen[d.Name] = true
		set.Definitions = append(set.Definitions, d)
	}
	SortDefinitions(set.Definitions)
	return set
}

// SortDefinitions puts agent definitions in the one order every list of
// them has: by name, case ignored, as Claude Code lists the agent types
// (Explore, general-purpose, Plan); names that differ only by case go
// by their bytes. Discover, Overlay (--agents) and the plugins' agents
// all end with it, so agent.definitions.list keeps its order whatever
// the sources.
func SortDefinitions(defs []Definition) {
	sort.SliceStable(defs, func(i, j int) bool {
		a, b := strings.ToLower(defs[i].Name), strings.ToLower(defs[j].Name)
		if a != b {
			return a < b
		}
		return defs[i].Name < defs[j].Name
	})
}

// WithDirs adds the project agent files of extra folders (a session's
// additional directories, the folders inside its working directory that
// /add-dir loaded) to a set, as Claude Code 2.1.341 does: a name the set
// already has keeps its definition, and an earlier folder wins over a
// later one. The set stays sorted by name.
func WithDirs(set Set, dirs []string) Set { return WithDirsLoad(set, dirs, nil) }

// WithDirsLoad is WithDirs reading each folder with load (nil: LoadDir).
func WithDirsLoad(set Set, dirs []string, load Loader) Set {
	read := load.or()
	added := false
	for _, dir := range dirs {
		root := dir
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			root = real
		}
		for _, rel := range ProjectDirs {
			defs, diags := read(filepath.Join(dir, rel), SourceProject, root)
			set.Diagnostics = append(set.Diagnostics, diags...)
			for _, d := range defs {
				if _, dup := set.Get(d.Name); dup {
					set.Shadowed = append(set.Shadowed, d)
					continue
				}
				set.Definitions = append(set.Definitions, d)
				added = true
			}
		}
	}
	if added {
		sort.SliceStable(set.Definitions, func(i, j int) bool {
			a, b := strings.ToLower(set.Definitions[i].Name), strings.ToLower(set.Definitions[j].Name)
			if a != b {
				return a < b
			}
			return set.Definitions[i].Name < set.Definitions[j].Name
		})
	}
	return set
}

func hasAgentFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			return true
		}
	}
	return false
}

// loadDir reads dir/**/*.md (subdirectories included, as Claude Code;
// symlinked directories are not followed). When root is set, files whose
// real path leaves root (symlinks out of the workspace) are refused.
func loadDir(dir, source, root string) ([]Definition, []Diagnostic) {
	var defs []Definition
	var diags []Diagnostic
	inDir := map[string]string{}
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		entries, err := os.ReadDir(d)
		if err != nil || depth > 16 {
			return // a missing directory is not a problem
		}
		var names, subdirs []string
		for _, e := range entries {
			switch {
			case e.IsDir():
				if !strings.HasPrefix(e.Name(), ".") {
					subdirs = append(subdirs, e.Name())
				}
			case strings.HasSuffix(e.Name(), ".md"):
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		sort.Strings(subdirs)
		for _, name := range names {
			path := filepath.Join(d, name)
			def, diag, ok := loadFile(path, source, root)
			if !ok {
				diags = append(diags, diag)
				continue
			}
			if prev, dup := inDir[def.Name]; dup {
				if filepath.Dir(prev) != d {
					diags = append(diags, Diagnostic{Path: path, Reason: fmt.Sprintf("duplicate name %q (already defined by %s)", def.Name, prev)})
					continue
				}
				// Two files of one folder with one name: the file that
				// sorts last is the agent (Claude Code 2.1.358, live:
				// adup.md, ztools.md and zzdup.md all `name: ztools`
				// give zzdup.md, whatever order the folder lists them
				// in; auto-agent-dups).
				diags = append(diags, Diagnostic{Path: prev, Reason: fmt.Sprintf("duplicate name %q (already defined by %s)", def.Name, path)})
				for i := range defs {
					if defs[i].Name == def.Name {
						defs[i] = def
					}
				}
				inDir[def.Name] = path
				continue
			}
			inDir[def.Name] = path
			defs = append(defs, def)
		}
		for _, sub := range subdirs {
			walk(filepath.Join(d, sub), depth+1)
		}
	}
	walk(dir, 0)
	return defs, diags
}

// loadFile reads one definition file.
func loadFile(path, source, root string) (Definition, Diagnostic, bool) {
	fail := func(reason string) (Definition, Diagnostic, bool) {
		return Definition{}, Diagnostic{Path: path, Reason: reason}, false
	}
	if root != "" {
		if err := insideRoot(root, path); err != nil {
			return fail(err.Error())
		}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fail("not a regular file")
	}
	if info.Size() > MaxDefinitionBytes {
		return fail(fmt.Sprintf("exceeds %d bytes", MaxDefinitionBytes))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fail("unreadable: " + err.Error())
	}
	if source == SourceProject && frontyaml.TooLarge(string(data)) {
		return fail(frontyaml.OverLimit) // Claude Code 2.1.340
	}
	def, err := ParseDefinition(data)
	if err != nil {
		return fail(err.Error())
	}
	def.Source, def.Path = source, path
	return def, Diagnostic{}, true
}

func insideRoot(root, path string) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("workspace root: %w", err)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("unreadable: %w", err)
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("resolves outside the workspace")
	}
	return nil
}

// TypesNotice is Claude Code 2.1.337's system message listing the agent
// types the Agent tool can select ("" without any).
func TypesNotice(defs []Definition) string {
	text, _ := TypesDelta("", defs)
	return text
}

// typeLine is an agent's line of the listing.
func typeLine(d Definition) string {
	// The description as written, its line breaks kept (2.1.358, live,
	// told/auto-agent-files: a quoted "…\nSecond line").
	desc := strings.TrimSpace(d.Description)
	// Claude Code 2.1.341 (live): a definition that names no tools reads
	// "All tools" (a file's, a plugin's registered type), a built-in one
	// "*" (its tools: ["*"]).
	tools := "All tools"
	if d.Source == SourceBuiltin {
		tools = "*"
	}
	// 2.1.358 (live, told/auto-agent-files): `tools: "*"` reads "All
	// tools", and a tool the definition also disallows is not listed
	// (tools Read, Bash, Write with disallowedTools Bash: "Read, Write").
	listed := slices.DeleteFunc(slices.Clone(d.Tools), func(t string) bool {
		name, _ := ToolEntry(t)
		return slices.Contains(d.DisallowedTools, name)
	})
	star := slices.Contains(d.Tools, "*")
	switch {
	case len(listed) > 0 && !star:
		tools = strings.Join(listed, ", ")
	case len(d.DisallowedTools) > 0:
		tools = "All tools except " + strings.Join(d.DisallowedTools, ", ")
	}
	return fmt.Sprintf("- %s: %s (Tools: %s)", d.Name, desc, tools)
}

// ambientNote closes a notice of things gone (Claude Code's gW).
const ambientNote = ccprompt.AmbientNote

// ParallelAgentsNote ends the first listing of the agent types.
const ParallelAgentsNote = "\n\nWhen you launch multiple agents for independent work, send them in a single message with multiple tool uses so they run concurrently."

// TypesDelta is Claude Code's agent_listing_delta: the whole listing
// the first time (announced ""), then the agent types added and removed
// since the listing announced (its state, the lines). It returns the
// text ("" when nothing changed) and the new state.
func TypesDelta(announced string, defs []Definition) (string, string) {
	var lines []string
	for _, d := range defs {
		lines = append(lines, typeLine(d))
	}
	state := strings.Join(lines, "\n")
	if state == announced {
		return "", announced
	}
	if announced == "" {
		if len(lines) == 0 {
			return "", ""
		}
		return "Available agent types for the Agent tool:\n" + state + ParallelAgentsNote, state
	}
	// By name: a type whose description changed (another model's text of
	// Explore) is no new type (Claude Code 2.1.354, live, zhk).
	had := map[string]bool{}
	for _, l := range strings.Split(announced, "\n") {
		if name, _, ok := strings.Cut(strings.TrimPrefix(l, "- "), ":"); ok && strings.HasPrefix(l, "- ") {
			had[name] = true
		}
	}
	names := map[string]bool{}
	var added []string
	for _, l := range lines {
		name, _, _ := strings.Cut(strings.TrimPrefix(l, "- "), ":")
		names[name] = true
		if !had[name] {
			added = append(added, l)
		}
	}
	var removed []string
	for name := range had {
		if !names[name] {
			removed = append(removed, name)
		}
	}
	sort.Strings(removed)
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "New agent types are now available for the Agent tool:\n"+strings.Join(added, "\n"))
	}
	if len(removed) > 0 {
		parts = append(parts, "The following agent types are no longer available:\n- "+strings.Join(removed, "\n- "), ambientNote)
	}
	return strings.Join(parts, "\n\n"), state
}
