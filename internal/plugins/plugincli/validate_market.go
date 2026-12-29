package plugincli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/plugins"
)

// marketplaceHooksWarning is Claude Code 2.1.349's warning for a
// marketplace entry whose `hooks` is a file path or an array (D349-29;
// capture cc-2.1.351/r2-gaps-b/plugin-validate-market-hooks.txt).
const marketplaceHooksWarning = "The file-path and array forms are not yet supported in a marketplace entry, so Claude Code loads no hooks from this field, reports a load error for the plugin, and can turn off its pre-approved tools. If the plugin has a plugin.json, remove this field and keep these hooks in that file or in hooks/hooks.json. If not, inline them here as an object mapping hook event names to matcher arrays, which replaces its hooks/hooks.json."

// marketplaceNoDescription is Claude Code's warning for a marketplace
// with no description (top level or metadata).
const marketplaceNoDescription = "No marketplace description provided. Adding a description helps users understand what this marketplace offers"

// marketIssue is one error or warning of a marketplace validation, as
// Claude Code's --json prints it.
type marketIssue struct {
	Path    string  `json:"path"`
	Message string  `json:"message"`
	Code    *string `json:"code"`
}

// marketHook is one hook a marketplace entry declares inline.
type marketHook struct {
	Event   string `json:"event"`
	Matcher string `json:"matcher"`
	Type    string `json:"type"`
	Command string `json:"command"`
}

// marketEntryRuns is what one entry runs ("Runs:" in the text report).
type marketEntryRuns struct {
	Name         string   `json:"name"`
	PathsNotRead []string `json:"pathsNotRead"`
	Provides     struct {
		Hooks []marketHook `json:"hooks"`
	} `json:"provides"`
}

// marketReport is `plugin validate` of a marketplace manifest.
type marketReport struct {
	Success  bool   `json:"success"`
	Strict   bool   `json:"strict"`
	Target   string `json:"target"`
	Manifest struct {
		File     string        `json:"file"`
		Type     string        `json:"type"`
		Errors   []marketIssue `json:"errors"`
		Warnings []marketIssue `json:"warnings"`
	} `json:"manifest"`
	// Contents are the hooks files of the entries' folders that are not
	// JSON, each a section of its own (Claude Code 2.1.358, live, text
	// report; the member's JSON shape is the plugin report's, not seen
	// for a marketplace).
	Contents []marketContent `json:"contents,omitempty"`
	Runs     struct {
		Entries []marketEntryRuns `json:"entries"`
	} `json:"runs"`
}

// marketContent is one file of an entry's folder with its errors.
type marketContent struct {
	File     string        `json:"file"`
	Type     string        `json:"type"`
	Errors   []marketIssue `json:"errors"`
	Warnings []marketIssue `json:"warnings"`
}

// marketplaceTarget returns the marketplace manifest the argument names:
// a marketplace.json file, or a directory with
// .claude-plugin/marketplace.json and no plugin manifest.
func marketplaceTarget(arg string) string {
	abs, err := filepath.Abs(arg)
	if err != nil {
		abs = arg
	}
	st, err := os.Stat(abs)
	if err != nil {
		return ""
	}
	if st.Mode().IsRegular() {
		if filepath.Base(abs) == "marketplace.json" {
			return abs
		}
		return ""
	}
	if _, m := pluginTarget(abs); m != "" {
		return ""
	}
	m := filepath.Join(abs, ".claude-plugin", "marketplace.json")
	if st, err := os.Stat(m); err == nil && st.Mode().IsRegular() {
		return m
	}
	return ""
}

// validateMarketplace checks a marketplace manifest as Claude Code
// 2.1.351 does for the parts sxh reads: the description, each entry's
// inline hooks (a file path or array never loads: D349-29), and the
// plugin.json of each entry kept in the marketplace itself.
func validateMarketplace(file string, strict bool) marketReport {
	var r marketReport
	r.Strict, r.Target = strict, file
	r.Manifest.File, r.Manifest.Type = file, "marketplace"
	r.Manifest.Errors, r.Manifest.Warnings = []marketIssue{}, []marketIssue{}
	r.Runs.Entries = []marketEntryRuns{}
	errorf := func(path, msg string) {
		r.Manifest.Errors = append(r.Manifest.Errors, marketIssue{Path: path, Message: msg})
	}
	warnf := func(path, msg string) {
		r.Manifest.Warnings = append(r.Manifest.Warnings, marketIssue{Path: path, Message: msg})
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		errorf("file", err.Error())
		return r
	}
	var m struct {
		Description string `json:"description"`
		Metadata    struct {
			Description string `json:"description"`
		} `json:"metadata"`
		Plugins []map[string]json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		errorf("json", "Invalid JSON syntax: "+err.Error())
		return r
	}
	root := filepath.Dir(file)
	if filepath.Base(root) == ".claude-plugin" {
		root = filepath.Dir(root)
	}
	for i, e := range m.Plugins {
		var name string
		_ = json.Unmarshal(e["name"], &name)
		run := marketEntryRuns{Name: name, PathsNotRead: []string{}}
		run.Provides.Hooks = []marketHook{}
		if h, ok := e["hooks"]; ok {
			switch t := strings.TrimSpace(string(h)); {
			case strings.HasPrefix(t, `"`):
				var p string
				_ = json.Unmarshal(h, &p)
				run.PathsNotRead = append(run.PathsNotRead, p)
				warnf(fmt.Sprintf("plugins[%d].hooks", i), marketplaceHooksWarning)
			case strings.HasPrefix(t, "["):
				var ps []any
				_ = json.Unmarshal(h, &ps)
				for _, p := range ps {
					if s, ok := p.(string); ok {
						run.PathsNotRead = append(run.PathsNotRead, s)
					}
				}
				warnf(fmt.Sprintf("plugins[%d].hooks", i), marketplaceHooksWarning)
			default:
				hooks, ok := inlineHooks(h)
				if !ok {
					errorf(fmt.Sprintf("plugins.%d.hooks", i), "Invalid input")
				}
				run.Provides.Hooks = append(run.Provides.Hooks, hooks...)
			}
		}
		r.Runs.Entries = append(r.Runs.Entries, run)
		var src string
		if json.Unmarshal(e["source"], &src) == nil && strings.HasPrefix(src, "./") {
			dir := filepath.Join(root, filepath.FromSlash(src))
			// A hooks file that is not JSON, with or without a manifest
			// beside it.
			hf := filepath.Join(dir, "hooks", "hooks.json")
			if msg := plugins.JSONFileProblem(hf); msg != "" {
				r.Contents = append(r.Contents, marketContent{File: hf, Type: "hooks", Warnings: []marketIssue{},
					Errors: []marketIssue{{Path: "json", Message: "Invalid JSON syntax: " + msg + ". At runtime this breaks the entire plugin load."}}})
			}
			if _, man := pluginTarget(dir); man != "" {
				// The entry's version beside the manifest's.
				var ev string
				if json.Unmarshal(e["version"], &ev) == nil && ev != "" {
					if mv := plugins.ManifestVersion(man); mv != "" && mv != ev {
						rel, _ := filepath.Rel(root, man)
						warnf(fmt.Sprintf("plugins[%d].version", i), fmt.Sprintf("Entry declares version %q but %s says %q. At install time, plugin.json wins (calculatePluginVersion precedence) — the entry version is silently ignored. Update this entry to %q to match.", ev, filepath.ToSlash(rel), mv, mv))
					}
				}
				pr := plugins.Validate(dir)
				for _, x := range pr.Errors {
					if strings.HasPrefix(x, "hooks/hooks.json: json: ") && plugins.JSONFileProblem(hf) != "" {
						continue // told in the file's own section
					}
					errorf(fmt.Sprintf("plugins[%d] plugin.json", i), x)
				}
				for _, x := range pr.Warnings {
					warnf(fmt.Sprintf("plugins[%d] plugin.json", i), x)
				}
			}
		}
	}
	// Claude Code names a missing description only when the schema
	// passed (capture plugin-validate-market-hooks.txt has no such line).
	if m.Description == "" && m.Metadata.Description == "" && len(r.Manifest.Errors) == 0 {
		r.Manifest.Warnings = append([]marketIssue{{Path: "description", Message: marketplaceNoDescription}}, r.Manifest.Warnings...)
	}
	r.Success = len(r.Manifest.Errors) == 0 && len(r.Contents) == 0 && (!strict || len(r.Manifest.Warnings) == 0)
	return r
}

// inlineHooks reads an entry's hooks object (event → matcher array); ok
// is false when it does not have that shape.
func inlineHooks(raw json.RawMessage) ([]marketHook, bool) {
	var byEvent map[string]json.RawMessage
	if err := json.Unmarshal(raw, &byEvent); err != nil {
		return nil, false
	}
	events := make([]string, 0, len(byEvent))
	for ev := range byEvent {
		events = append(events, ev)
	}
	sort.Strings(events)
	var out []marketHook
	ok := true
	for _, ev := range events {
		var matchers []struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Prompt  string `json:"prompt"`
				URL     string `json:"url"`
			} `json:"hooks"`
		}
		if err := json.Unmarshal(byEvent[ev], &matchers); err != nil {
			ok = false
			continue
		}
		for _, mt := range matchers {
			if mt.Hooks == nil {
				ok = false
			}
			for _, h := range mt.Hooks {
				cmd := h.Command
				if cmd == "" {
					cmd = h.Prompt
				}
				if cmd == "" {
					cmd = h.URL
				}
				out = append(out, marketHook{Event: ev, Matcher: mt.Matcher, Type: h.Type, Command: cmd})
			}
		}
	}
	return out, ok
}

// writeMarketValidation prints a marketplace validation in Claude Code's
// layout.
func writeMarketValidation(w io.Writer, r marketReport) {
	fmt.Fprintf(w, "Validating marketplace manifest: %s\n\n", r.Manifest.File)
	line := func(x marketIssue) string {
		if x.Path == "" {
			return x.Message
		}
		if strings.HasSuffix(x.Path, " plugin.json") {
			return x.Path + " → " + x.Message
		}
		return x.Path + ": " + x.Message
	}
	if n := len(r.Manifest.Errors); n > 0 {
		fmt.Fprintf(w, "✘ Found %d error%s:\n\n", n, plural(n))
		for _, x := range r.Manifest.Errors {
			fmt.Fprintf(w, "  ❯ %s\n", line(x))
		}
		fmt.Fprintln(w)
	}
	if n := len(r.Manifest.Warnings); n > 0 {
		fmt.Fprintf(w, "⚠ Found %d warning%s:\n\n", n, plural(n))
		for _, x := range r.Manifest.Warnings {
			fmt.Fprintf(w, "  ❯ %s\n", line(x))
		}
		fmt.Fprintln(w)
	}
	var runs []string
	for _, e := range r.Runs.Entries {
		for _, h := range e.Provides.Hooks {
			runs = append(runs, strings.Join(nonEmpty("entries:", e.Name, "hooks", h.Event, h.Matcher, h.Type, h.Command), " "))
		}
		for _, p := range e.PathsNotRead {
			runs = append(runs, "entries: "+e.Name+" pathsNotRead "+p)
		}
	}
	if len(r.Manifest.Errors) == 0 && len(runs) > 0 {
		fmt.Fprint(w, "Runs:\n\n")
		for _, x := range runs {
			fmt.Fprintf(w, "  ❯ %s\n", x)
		}
		fmt.Fprintln(w)
	}
	for _, c := range r.Contents {
		fmt.Fprintf(w, "Validating %s: %s\n\n", c.Type, c.File)
		fmt.Fprintf(w, "✘ Found %d error%s:\n\n", len(c.Errors), plural(len(c.Errors)))
		for _, x := range c.Errors {
			fmt.Fprintf(w, "  ❯ %s\n", line(x))
		}
		fmt.Fprintln(w)
	}
	switch {
	case len(r.Manifest.Errors) > 0 || len(r.Contents) > 0:
		fmt.Fprintln(w, "✘ Validation failed")
	case r.Strict && len(r.Manifest.Warnings) > 0:
		fmt.Fprintln(w, "✘ Validation failed (--strict treats warnings as errors)")
	case len(r.Manifest.Warnings) > 0:
		fmt.Fprintln(w, "✔ Validation passed with warnings")
	default:
		fmt.Fprintln(w, "✔ Validation passed")
	}
}

func nonEmpty(xs ...string) []string {
	out := xs[:0:0]
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}
