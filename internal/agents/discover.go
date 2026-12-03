package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
	// UserDir is the user agents directory (normally
	// $XDG_CONFIG_HOME/sxh/agents); "" skips it.
	UserDir string
	// Trusted is the trust decision for WorkspaceRoot.
	Trusted bool
}

// ProjectDirs are the project-level agent directories relative to the
// workspace root, in precedence order.
var ProjectDirs = []string{filepath.Join(".sxh", "agents"), filepath.Join(".claude", "agents")}

// UserAgentsDir returns the default user agents directory.
func UserAgentsDir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "sxh", "agents")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "sxh", "agents")
}

// Discover loads the agent definitions visible to a session: project
// files (only when loc.Trusted), then user files, then the built-ins.
// Precedence on equal names: .sxh/agents > .claude/agents > user >
// builtin. It never fails: unreadable or invalid files become
// diagnostics.
func Discover(loc Locations) Set {
	set := Set{WorkspaceTrusted: loc.Trusted}
	var ordered []Definition
	if loc.WorkspaceRoot != "" {
		for _, rel := range ProjectDirs {
			dir := filepath.Join(loc.WorkspaceRoot, rel)
			if !loc.Trusted {
				if hasAgentFiles(dir) {
					set.ProjectSkipped = true
				}
				continue
			}
			defs, diags := loadDir(dir, SourceProject, loc.WorkspaceRoot)
			ordered = append(ordered, defs...)
			set.Diagnostics = append(set.Diagnostics, diags...)
		}
	}
	if loc.UserDir != "" {
		defs, diags := loadDir(loc.UserDir, SourceUser, "")
		ordered = append(ordered, defs...)
		set.Diagnostics = append(set.Diagnostics, diags...)
	}
	ordered = append(ordered, Builtin()...)
	seen := map[string]bool{}
	for _, d := range ordered {
		if seen[d.Name] {
			set.Shadowed = append(set.Shadowed, d)
			continue
		}
		seen[d.Name] = true
		set.Definitions = append(set.Definitions, d)
	}
	sort.SliceStable(set.Definitions, func(i, j int) bool {
		return set.Definitions[i].Name < set.Definitions[j].Name
	})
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

// loadDir reads dir/*.md. When root is set, files whose real path leaves
// root (symlinks out of the workspace) are refused.
func loadDir(dir, source, root string) ([]Definition, []Diagnostic) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil // a missing directory is not a problem
	}
	var defs []Definition
	var diags []Diagnostic
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	inDir := map[string]string{}
	for _, name := range names {
		path := filepath.Join(dir, name)
		if root != "" {
			if err := insideRoot(root, path); err != nil {
				diags = append(diags, Diagnostic{Path: path, Reason: err.Error()})
				continue
			}
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			diags = append(diags, Diagnostic{Path: path, Reason: "not a regular file"})
			continue
		}
		if info.Size() > MaxDefinitionBytes {
			diags = append(diags, Diagnostic{Path: path, Reason: fmt.Sprintf("exceeds %d bytes", MaxDefinitionBytes)})
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			diags = append(diags, Diagnostic{Path: path, Reason: "unreadable: " + err.Error()})
			continue
		}
		def, err := ParseDefinition(data)
		if err != nil {
			diags = append(diags, Diagnostic{Path: path, Reason: err.Error()})
			continue
		}
		if prev, dup := inDir[def.Name]; dup {
			diags = append(diags, Diagnostic{Path: path, Reason: fmt.Sprintf("duplicate name %q (already defined by %s)", def.Name, prev)})
			continue
		}
		inDir[def.Name] = path
		def.Source, def.Path = source, path
		defs = append(defs, def)
	}
	return defs, diags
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

// ToolDescription renders the `task` tool description listing the agent
// types available to a session.
//
// background says whether subagents may run in the background (false
// when agents.disable_background_tasks / SXH_DISABLE_BACKGROUND_TASKS is
// set); the wording follows Claude Code's Agent tool.
func ToolDescription(defs []Definition, background bool) string {
	var b strings.Builder
	b.WriteString("Delegate a self-contained task to a subagent that runs in its own child session " +
		"with its own context. The subagent does not see this conversation: put everything it needs in `prompt`.\n")
	if background {
		b.WriteString("- Subagents run in the background by default; you'll be notified when one completes. " +
			"Pass `run_in_background: false` only when your very next action depends on the result and nothing " +
			"else could usefully happen while it runs \u2014 otherwise background it so the user can interject. " +
			"Never fabricate or predict a pending agent's results \u2014 the notification is never something you " +
			"write yourself; if the user asks before it arrives, say it's still running.\n")
	} else {
		b.WriteString("- `run_in_background` is unavailable here \u2014 only synchronous subagents: the call " +
			"waits and returns the subagent's final report.\n")
	}
	b.WriteString("Available subagent types (subagent_type):\n")
	for _, d := range defs {
		desc := strings.Join(strings.Fields(d.Description), " ")
		if len(desc) > 400 {
			desc = desc[:400] + "…"
		}
		fmt.Fprintf(&b, "- %s: %s", d.Name, desc)
		if len(d.Tools) > 0 {
			fmt.Fprintf(&b, " (tools: %s)", strings.Join(d.Tools, ", "))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
