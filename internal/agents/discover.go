package agents

import (
	"context"
	"fmt"
	"github.com/sxh-io/sxh/internal/sxhhome"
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
	// UserDir is the user agents directory (normally ~/.sxh/agents); ""
	// skips it.
	UserDir string
	// Trusted is the trust decision for WorkspaceRoot.
	Trusted bool
}

// ProjectDirs are the project-level agent directories relative to the
// workspace root, in precedence order.
var ProjectDirs = []string{filepath.Join(".sxh", "agents"), filepath.Join(".claude", "agents")}

// UserAgentsDir returns the default user agents directory.
func UserAgentsDir() string { return sxhhome.Path(sxhhome.AgentsDir) }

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
	// Claude Code lists the agent types by name, case ignored
	// (Explore, general-purpose, Plan).
	sort.SliceStable(set.Definitions, func(i, j int) bool {
		a, b := strings.ToLower(set.Definitions[i].Name), strings.ToLower(set.Definitions[j].Name)
		if a != b {
			return a < b
		}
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

// TypesNotice is Claude Code 2.1.337's system message listing the agent
// types the Agent tool can select ("" without any).
func TypesNotice(defs []Definition) string {
	text, _ := TypesDelta("", defs)
	return text
}

// typeLine is an agent's line of the listing.
func typeLine(d Definition) string {
	desc := strings.Join(strings.Fields(d.Description), " ")
	tools := "*"
	switch {
	case len(d.Tools) > 0:
		tools = strings.Join(d.Tools, ", ")
	case len(d.DisallowedTools) > 0:
		tools = "All tools except " + strings.Join(d.DisallowedTools, ", ")
	}
	return fmt.Sprintf("- %s: %s (Tools: %s)", d.Name, desc, tools)
}

// ambientNote closes a notice of things gone (Claude Code's gW).
const ambientNote = "This is ambient context \u2014 do not narrate it to the user unless they ask or it is directly relevant to their request."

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
		return "Available agent types for the Agent tool:\n" + state +
			"\n\nWhen you launch multiple agents for independent work, send them in a single message with multiple tool uses so they run concurrently.", state
	}
	had := map[string]string{} // line -> name
	for _, l := range strings.Split(announced, "\n") {
		if name, _, ok := strings.Cut(strings.TrimPrefix(l, "- "), ":"); ok && strings.HasPrefix(l, "- ") {
			had[l] = name
		}
	}
	now := map[string]bool{}
	names := map[string]bool{}
	var added []string
	for _, l := range lines {
		now[l] = true
		name, _, _ := strings.Cut(strings.TrimPrefix(l, "- "), ":")
		names[name] = true
		if _, ok := had[l]; !ok {
			added = append(added, l)
		}
	}
	var removed []string
	for l, name := range had {
		if !now[l] && !names[name] {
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
