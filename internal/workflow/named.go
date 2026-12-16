package workflow

import (
	_ "embed"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Named is a saved or built-in workflow (Claude Code's workflow
// registry entry).
type Named struct {
	// Source is "built-in", "userSettings" or "projectSettings".
	Source      string
	Name        string
	Description string
	WhenToUse   string
	Phases      []Phase
	Script      string
	FilePath    string
	// DisableModelInvocation hides the workflow from the model (it stays
	// a slash command).
	DisableModelInvocation bool
}

//go:embed builtin/deep-research.js
var deepResearchScript string

// Builtins are the workflows that ship with Claude Code 2.1.337 (r6l):
// deep-research, offered as /deep-research and hidden from the model
// (tengu_sorrel_avocet off).
func Builtins() []Named {
	b := builtins()
	if b == nil {
		return nil
	}
	return []Named{*b}
}

// builtins parses the embedded script once (PERF-DMN-05: it was parsed
// at every model call).
var builtins = sync.OnceValue(func() *Named {
	m, _, err := ParseMeta(deepResearchScript, false)
	if err != nil {
		return nil
	}
	return &Named{Source: "built-in", Name: m.Name, Description: m.Description, WhenToUse: m.WhenToUse,
		Phases: m.Phases, Script: deepResearchScript, DisableModelInvocation: true}
})

// Discovery counts what discovery skipped (Claude Code's
// workflow_discover diagnostics).
type Discovery struct {
	SkippedInvalidMeta int
	SkippedOversize    int
	SkippedUnreadable  int
	NearMissExt        int
	Warnings           []string
}

// ProjectDirs are the saved-workflow folders of a workspace, the one
// that wins first: .sxh/workflows, then Claude Code's .claude/workflows.
func ProjectDirs(workspace string) []string {
	if workspace == "" {
		return nil
	}
	return []string{filepath.Join(workspace, ".sxh", "workflows"), filepath.Join(workspace, ".claude", "workflows")}
}

// UserDir is the user's saved-workflow folder.
func UserDir(configDir string) string {
	if configDir == "" {
		return ""
	}
	return filepath.Join(configDir, "workflows")
}

// loadDir reads the *.js workflows of one folder (Claude Code's w).
func loadDir(dir, source string, d *Discovery) []Named {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Named
	for _, e := range ents {
		if !(e.Type().IsRegular() || e.Type()&os.ModeSymlink != 0) {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".js") {
			for _, ext := range []string{".mjs", ".cjs", ".ts"} {
				if strings.HasSuffix(name, ext) {
					d.NearMissExt++
				}
			}
			continue
		}
		p := filepath.Join(dir, name)
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			d.Warnings = append(d.Warnings, "Workflow "+p+" is a link to no regular file, or one refused for where it leads — skipping")
			d.SkippedUnreadable++
			continue
		}
		if st.Size() > MaxScriptBytes {
			d.Warnings = append(d.Warnings, "Workflow "+p+" exceeds 524288 bytes — skipping")
			d.SkippedOversize++
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			d.SkippedUnreadable++
			continue
		}
		script := strings.TrimPrefix(string(b), "\ufeff")
		m, _, err := ParseMeta(script, false)
		if err != nil {
			d.Warnings = append(d.Warnings, "Workflow "+p+" has invalid meta: "+err.Error()+" — skipping")
			d.SkippedInvalidMeta++
			continue
		}
		out = append(out, Named{Source: source, Name: m.Name, Description: m.Description, WhenToUse: m.WhenToUse,
			Phases: m.Phases, Script: script, FilePath: p})
	}
	return out
}

// overrides is Claude Code's q1o: a workflow replaces an earlier one of
// the same name only when its script parses.
func overrides(n Named, prev *Named, d *Discovery) bool {
	if prev == nil || ValidScript(n.Script) {
		return true
	}
	where := n.FilePath
	if where == "" {
		where = n.Name
	}
	d.Warnings = append(d.Warnings, "Workflow "+where+" ("+n.Source+") would override "+n.Name+" but does not parse — keeping the "+prev.Source+" copy")
	return false
}

// Discover lists the named workflows of a session (Claude Code's yBt
// and Z$r): the built-ins, then the user's, then the project's (the
// project's win), sorted by name within the saved ones.
// includeProject is false for an untrusted workspace.
//
// The result is cached (PERF-DMN-05): it is reused while every folder
// read and every workflow file in it are unchanged (names, sizes,
// modification times and inodes), so an edit is noticed at the next
// call, as before, without reading and parsing every script again.
func Discover(configDir, workspace string, includeProject, includeBuiltins bool) ([]Named, Discovery) {
	return discoverCache.get(configDir, workspace, includeProject, includeBuiltins)
}

func discover(configDir, workspace string, includeProject, includeBuiltins bool) ([]Named, Discovery) {
	var d Discovery
	saved := map[string]Named{}
	add := func(list []Named) {
		for _, n := range list {
			var prev *Named
			if p, ok := saved[n.Name]; ok {
				prev = &p
			}
			if overrides(n, prev, &d) {
				saved[n.Name] = n
			}
		}
	}
	if u := UserDir(configDir); u != "" {
		add(loadDir(u, "userSettings", &d))
	}
	if includeProject {
		dirs := ProjectDirs(workspace)
		for i := len(dirs) - 1; i >= 0; i-- {
			add(loadDir(dirs[i], "projectSettings", &d))
		}
	}
	var custom []Named
	for _, n := range saved {
		custom = append(custom, n)
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].Name < custom[j].Name })
	var out []Named
	if includeBuiltins {
		for _, b := range Builtins() {
			if _, ok := saved[b.Name]; ok {
				var prev = b
				if overrides(saved[b.Name], &prev, &d) {
					continue
				}
				delete(saved, b.Name)
			}
			out = append(out, b)
		}
	}
	for _, n := range custom {
		if _, ok := saved[n.Name]; ok {
			out = append(out, n)
		}
	}
	return out, d
}

// Find returns the named workflow called name.
func Find(list []Named, name string) (Named, bool) {
	for _, n := range list {
		if n.Name == name {
			return n, true
		}
	}
	return Named{}, false
}

// Names lists the workflows' names.
func Names(list []Named) []string {
	var out []string
	for _, n := range list {
		out = append(out, n.Name)
	}
	return out
}
