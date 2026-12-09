package instructions

import (
	"os"
	"path/filepath"
	"strings"
)

// AGENTS.md as project instructions, as Claude Code 2.1.337's built-in
// plugin cc-plugin-agents-md loads it (gate tengu_agents_md_mod, on by
// default). Its option instructionFiles chooses:
//
//   - "claude-md-or-agents-md" (default): AGENTS.md and .claude/AGENTS.md
//     load where the project has no CLAUDE.md: none of CLAUDE.md,
//     .claude/CLAUDE.md, CLAUDE.local.md in the workspace root or any
//     directory above it. A directory of --instruction-dirs loads its
//     AGENTS.md when it has no CLAUDE file of its own; so does a nested
//     directory touched later (on demand), unless the project is a
//     CLAUDE.md project;
//   - "claude-md-and-agents-md": AGENTS.md loads beside CLAUDE.md;
//   - "claude-md": AGENTS.md is left out;
//   - "managed-only": the project instructions are dropped: only the
//     organization's files (and auto-memory) load at start.
//
// Placement (h2s/tta): the AGENTS.md files of a directory, with their
// imports, go before the first project or local file of a deeper
// directory, else after the last project or local file. A file whose
// content repeats a loaded project file is skipped.
//
// The legacy option projectInstructions (none, claude, agents-fallback,
// both) is read when instructionFiles is unset. sxh's own .sxh/AGENTS.md
// and .sxh/instructions.md are not affected.
const (
	AgentsFallback    = "claude-md-or-agents-md"
	AgentsBoth        = "claude-md-and-agents-md"
	AgentsClaudeOnly  = "claude-md"
	AgentsManagedOnly = "managed-only"
)

// AgentsPluginID is the plugin's id in enabledPlugins and pluginConfigs.
const AgentsPluginID = "cc-plugin-agents-md@builtin"

// agentsNames are the plugin's files (Oeo); claudeNames are the files
// that make a directory a CLAUDE.md project (nBt).
var (
	agentsNames = []string{"AGENTS.md", filepath.Join(".claude", "AGENTS.md")}
	claudeNames = []string{"CLAUDE.md", filepath.Join(".claude", "CLAUDE.md"), "CLAUDE.local.md"}
)

// AgentsMode resolves the plugin's mode from its options (sRn, rRn):
// instructionFiles when valid, else the legacy projectInstructions
// (an unknown legacy value reads as "claude-md"), else the default. A
// disabled plugin loads no AGENTS.md ("claude-md").
func AgentsMode(enabled bool, instructionFiles, projectInstructions any) string {
	if !enabled {
		return AgentsClaudeOnly
	}
	mode := AgentsFallback
	if s, ok := instructionFiles.(string); ok {
		switch s {
		case AgentsFallback, AgentsBoth, AgentsClaudeOnly, AgentsManagedOnly:
			mode = s
		}
	}
	if mode == AgentsFallback && projectInstructions != nil {
		legacy := map[string]string{"none": AgentsManagedOnly, "claude": AgentsClaudeOnly, "agents-fallback": AgentsFallback, "both": AgentsBoth}
		if s, ok := projectInstructions.(string); ok && legacy[s] != "" {
			return legacy[s]
		}
		return AgentsClaudeOnly
	}
	return mode
}

func agentsMode(opts Options) string {
	if opts.AgentsMode == "" {
		return AgentsFallback
	}
	return opts.AgentsMode
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// hasClaudeFile reports whether dir holds a CLAUDE file.
func hasClaudeFile(dir string) bool {
	for _, n := range claudeNames {
		if isFile(filepath.Join(dir, n)) {
			return true
		}
	}
	return false
}

// claudeProject reports whether the workspace root or a directory above
// it holds a CLAUDE file.
func claudeProject(lay layout) bool {
	for _, dir := range lay.chain {
		if hasClaudeFile(dir) {
			return true
		}
	}
	return false
}

// instructionDir is the directory a file speaks for (Peo): the parent of
// its .claude or .sxh folder, else its own directory.
func instructionDir(p string) string {
	p = filepath.ToSlash(p)
	at := -1
	for _, f := range []string{"/.claude/", "/.sxh/"} {
		if i := strings.LastIndex(p, f); i > at {
			at = i
		}
	}
	if at == -1 {
		at = strings.LastIndex(p, "/")
	}
	if at <= 0 {
		return "/"
	}
	return filepath.FromSlash(p[:at])
}

// projectLike reports whether a loaded file counts as a project or local
// file for placement (Claude Code's kinds "project" and "local").
func projectLike(f File) bool {
	switch f.Scope {
	case ScopeProject, ScopeAncestor, ScopeLocal, ScopeRule:
		return !f.OnDemand
	}
	return false
}

// rootOf follows a file's importers to the discovered file.
func rootOf(files []File, f File) File {
	byPath := map[string]File{}
	for _, g := range files {
		byPath[g.Path] = g
	}
	seen := map[string]bool{f.Path: true}
	for f.ImportedBy != "" {
		g, ok := byPath[f.ImportedBy]
		if !ok || seen[g.Path] {
			break
		}
		seen[g.Path] = true
		f = g
	}
	return f
}

// agentsSlot is where the AGENTS.md files of dir go (tta).
func agentsSlot(files []File, dir string) int {
	last := -1
	for i, f := range files {
		if !projectLike(f) {
			continue
		}
		if within(dir, instructionDir(rootOf(files, f).Path)) && instructionDir(rootOf(files, f).Path) != dir {
			return i
		}
		last = i
	}
	if last >= 0 {
		return last + 1
	}
	return len(files)
}

// loadAgents loads the AGENTS.md files at start, in their places.
func (ld *loader) loadAgents(lay layout) {
	mode := agentsMode(ld.opts)
	if mode != AgentsFallback && mode != AgentsBoth {
		return
	}
	fallback := mode == AgentsFallback
	type dirScope struct {
		dir   string
		scope Scope
	}
	var dirs []dirScope
	if (!fallback || !claudeProject(lay)) && !ld.opts.OnlyExplicit {
		for _, dir := range lay.chain {
			scope := ScopeAncestor
			if dir == lay.wsRoot {
				scope = ScopeProject
			}
			dirs = append(dirs, dirScope{dir, scope})
		}
	}
	for _, dir := range ld.opts.InstructionDirs {
		if fallback && hasClaudeFile(dir) {
			continue
		}
		dirs = append(dirs, dirScope{dir, ScopeProject})
	}
	for _, d := range dirs {
		start := len(ld.bundle.Files)
		for _, n := range agentsNames {
			ld.load(filepath.Join(d.dir, n), d.scope, nil, nil)
		}
		if len(ld.bundle.Files) == start {
			continue
		}
		group := append([]File(nil), ld.bundle.Files[start:]...)
		ld.bundle.Files = ld.bundle.Files[:start]
		group = dropRepeats(ld.bundle.Files, group)
		if len(group) == 0 {
			continue
		}
		at := agentsSlot(ld.bundle.Files, d.dir)
		ld.bundle.Files = append(ld.bundle.Files[:at], append(group, ld.bundle.Files[at:]...)...)
	}
}

// dropRepeats removes the files of a group whose content repeats a
// loaded project or local file (Ieo), with the files they import.
func dropRepeats(loaded, group []File) []File {
	have := map[string]bool{}
	for _, f := range loaded {
		if projectLike(f) {
			if c := strings.TrimSpace(f.Content); c != "" {
				have[c] = true
			}
		}
	}
	dropped := map[string]bool{}
	out := group[:0]
	for _, f := range group {
		c := strings.TrimSpace(f.Content)
		if dropped[f.ImportedBy] || (f.ImportedBy == "" && c != "" && have[c]) {
			dropped[f.Path] = true
			continue
		}
		out = append(out, f)
	}
	return out
}

// nestedAgents lists the AGENTS.md files of a nested directory touched
// later, as the mode allows (de): none in a CLAUDE.md project under the
// default mode, nor in a directory that has a CLAUDE file.
func nestedAgents(opts Options, lay layout, dir string, isClaude *bool) []string {
	mode := agentsMode(opts)
	if mode != AgentsFallback && mode != AgentsBoth {
		return nil
	}
	if mode == AgentsFallback {
		if *isClaude || hasClaudeFile(dir) {
			return nil
		}
	}
	var out []string
	for _, n := range agentsNames {
		out = append(out, filepath.Join(dir, n))
	}
	return out
}

func isAgentsFile(p string) bool {
	return filepath.Base(p) == "AGENTS.md" && filepath.Base(filepath.Dir(p)) != ".sxh"
}

// nestedAgentsAllowed reports whether an activated nested AGENTS.md may
// load under the mode.
func nestedAgentsAllowed(opts Options, lay layout, p string) bool {
	isClaude := agentsMode(opts) == AgentsFallback && claudeProject(lay)
	for _, q := range nestedAgents(opts, lay, instructionDir(p), &isClaude) {
		if filepath.Clean(q) == filepath.Clean(p) {
			return true
		}
	}
	return false
}
