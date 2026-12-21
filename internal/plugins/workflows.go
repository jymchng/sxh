package plugins

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/workflow"
)

// KindWorkflow is a plugin workflow component: a named workflow script
// (Claude Code's `workflows` manifest key, default folder workflows/).
const KindWorkflow = "workflow"

// SourcePluginWorkflow is workflow.Named.Source of a plugin's workflow.
const SourcePluginWorkflow = "plugin"

// loadWorkflows reads a plugin's workflow scripts from the resolved
// entries of its `workflows` list (or the default workflows/ folder),
// as Claude Code 2.1.353 does (captures/cc-2.1.353/plugin-workflows):
//
//   - a folder gives its own *.js files (lowercase extension; its
//     subfolders are not read), a listed file loads only when it ends
//     in lowercase .js (`plugin validate` warns about the others);
//   - the workflow is named "<plugin>:<meta.name>": the name of the
//     script's meta block, not the file's;
//   - a script without a valid meta block, or over the script size
//     limit, is left out without a word;
//   - the first script that gives a name keeps it.
//
// Within a folder the scripts are taken in file name order (Claude
// Code takes them in the order the folder lists them).
func loadWorkflows(plugin string, entries []string) []workflow.Named {
	var out []workflow.Named
	seen := map[string]bool{}
	for _, entry := range entries {
		st, err := os.Stat(entry)
		if err != nil {
			continue
		}
		var files []string
		if st.IsDir() {
			ents, _ := os.ReadDir(entry)
			for _, e := range ents {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".js") {
					files = append(files, filepath.Join(entry, e.Name()))
				}
			}
			sort.Strings(files)
		} else if strings.HasSuffix(entry, ".js") {
			files = []string{entry}
		}
		for _, f := range files {
			st, err := os.Stat(f)
			if err != nil || !st.Mode().IsRegular() || st.Size() > workflow.MaxScriptBytes {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			script := strings.TrimPrefix(string(b), "\uFEFF")
			meta, _, err := workflow.ParseMeta(script, false)
			if err != nil || meta.Name == "" {
				continue
			}
			name := plugin + ":" + meta.Name
			if seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, workflow.Named{
				Source: SourcePluginWorkflow, Name: name, Description: meta.Description, WhenToUse: meta.WhenToUse,
				Phases: meta.Phases, Script: script, FilePath: f,
			})
		}
	}
	return out
}

// MergeWorkflows puts plugin workflows into a session's named
// workflows (workflow.Discover's list: the built-in ones, then the
// saved ones), in Claude Code 2.1.353's order: built-in, plugin, saved
// (`Workflow "x" not found. Available: deep-research, probe:alpha,
// ab:single, aa-proj, zz-proj`). A saved workflow whose name is a
// plugin workflow's full name stands in its place.
func MergeWorkflows(named, fromPlugins []workflow.Named) []workflow.Named {
	if len(fromPlugins) == 0 {
		return named
	}
	taken := map[string]bool{}
	for _, n := range named {
		taken[n.Name] = true
	}
	split := 0
	for split < len(named) && named[split].Source == "built-in" {
		split++
	}
	out := make([]workflow.Named, 0, len(named)+len(fromPlugins))
	out = append(out, named[:split]...)
	for _, n := range fromPlugins {
		if !taken[n.Name] {
			taken[n.Name] = true
			out = append(out, n)
		}
	}
	return append(out, named[split:]...)
}
