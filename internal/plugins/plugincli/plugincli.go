// Package plugincli is `sxh plugin …`: validate (this file) and Claude
// Code's plugin commands (manage.go). It runs inside the
// sxh-daemon binary (`sxh-daemon plugin validate …`), because it reads
// plugins with the daemon's extension loaders; the sxh client execs it
// so that the client links no daemon package (ARCH-01).
package plugincli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/plugins"
)

// Run runs `sxh plugin <verb>` and returns the exit status: 0 on
// success (validation passed, warnings allowed), 1 when the command
// failed or its command line is wrong (commander's errors, tree.go). It
// needs no daemon: the commands read and write the plugin files and
// settings, which a running daemon notices.
func Run(args []string, stdout, stderr io.Writer) int {
	return runTree(args, stdout, stderr)
}

// runValidate is `sxh plugin validate [--json] [--strict] <path>` with
// its arguments as tree.go rebuilds them.
func runValidate(args []string, stdout, stderr io.Writer) int {
	o, err := parse(args, map[string]string{"--json": "json", "--strict": "strict", "--profile": "profile="})
	if err != nil || len(o.pos) == 0 {
		fmt.Fprintln(stderr, "error: missing required argument 'path'")
		return 1
	}
	path, asJSON := o.pos[0], o.bools["json"]
	strict, profile := o.bools["strict"], o.vals["profile"] == "directory"
	if mf := marketplaceTarget(path); mf != "" {
		r := validateMarketplace(mf, o.bools["strict"])
		if asJSON {
			b, _ := json.MarshalIndent(r, "", "  ")
			fmt.Fprintln(stdout, string(b))
		} else {
			writeMarketValidation(stdout, r)
		}
		if !r.Success {
			return 1
		}
		return 0
	}
	dir, manifest := pluginTarget(path)
	r := plugins.Validate(dir)
	verdict, code := validationVerdict(r, strict, profile)
	if asJSON {
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(stdout, string(b))
	} else {
		writeValidation(stdout, r, manifest, profile)
		fmt.Fprintln(stdout, verdict)
	}
	return code
}

// validationVerdict is the last line and the exit status, as Claude
// Code 2.1.353 words them: errors fail; --strict fails on warnings;
// --profile directory fails on what the plugin directory refuses and,
// with --strict, on its warnings.
func validationVerdict(r plugins.Report, strict, profile bool) (string, int) {
	switch {
	case !r.Valid:
		return "✘ Validation failed", 1
	case strict && len(r.Warnings) > 0:
		return "✘ Validation failed (--strict treats warnings as errors)", 1
	case profile && r.Directory.Blocking() > 0:
		return "✘ Validation failed (--profile directory: the plugin directory would refuse a submission of this plugin)", 1
	case profile && strict && r.Directory.Warnings() > 0:
		return "✘ Validation failed (--profile directory with --strict treats the plugin directory's warnings as errors)", 1
	case len(r.Warnings) > 0:
		return "✔ Validation passed with warnings", 0
	}
	return "✔ Validation passed", 0
}

// writeDirectoryChecks prints the plugin directory checks block.
func writeDirectoryChecks(w io.Writer, r plugins.Report, profile bool) {
	d := r.Directory
	if d == nil {
		return
	}
	fmt.Fprintf(w, "Plugin directory checks for %s. The plugin directory is the catalog that plugins are submitted to; this is a subset of what it runs.\n\n", r.Path)
	list := func(blocking bool) {
		for _, f := range d.Findings {
			if f.Blocking != blocking {
				continue
			}
			where := f.File
			if f.Field != "" {
				where += " " + f.Field
			}
			fmt.Fprintf(w, "  ❯ %s: %s (%s). %s\n", where, f.Title, f.Code, f.Message)
			if f.Fix != "" {
				fmt.Fprintf(w, "    Fix: %s\n", f.Fix)
			}
		}
		fmt.Fprintln(w)
	}
	if n := d.Blocking(); n > 0 {
		fmt.Fprintf(w, "✘ Found %d problem%s the plugin directory refuses a submission for:\n\n", n, plural(n))
		list(true)
	}
	if n := d.Warnings(); n > 0 {
		fmt.Fprintf(w, "⚠ Found %d plugin directory warning%s:\n\n", n, plural(n))
		list(false)
	}
	if !profile {
		fmt.Fprint(w, "These plugin directory checks do not change the result below. To fail on problems the directory refuses a submission for, run this command with --profile directory.\n\n")
	}
	fmt.Fprint(w, "The directory also runs a safety scan and a policy review that this command does not.\n\n")
}

// pluginTarget resolves the argument to the plugin directory and the
// manifest file shown in the heading. A plugin.json path names its
// plugin (the parent, or the grandparent for .claude-plugin/plugin.json).
func pluginTarget(arg string) (dir, manifest string) {
	abs, err := filepath.Abs(arg)
	if err != nil {
		abs = arg
	}
	if st, err := os.Stat(abs); err == nil && st.Mode().IsRegular() && filepath.Base(abs) == plugins.ManifestName {
		dir = filepath.Dir(abs)
		if filepath.Base(dir) == ".claude-plugin" {
			dir = filepath.Dir(dir)
		}
		return dir, abs
	}
	for _, m := range []string{filepath.Join(abs, plugins.ManifestName), filepath.Join(abs, ".claude-plugin", plugins.ManifestName)} {
		if st, err := os.Stat(m); err == nil && st.Mode().IsRegular() {
			return abs, m
		}
	}
	return abs, ""
}

// kindLabel names a component kind as a manifest key does.
var kindLabel = map[string]string{
	plugins.KindCommand: "commands", plugins.KindSkill: "skills", plugins.KindAgent: "agents",
	plugins.KindHook: "hooks", plugins.KindMCPServer: "mcpServers", plugins.KindOutputStyle: "outputStyles",
	plugins.KindTheme: "themes",
}

// writeValidation prints the report in Claude Code's layout: heading,
// errors and warnings, "Provides:", "Runs:", hosts, sxh's own remarks,
// then the plugin directory checks. The caller prints the verdict.
func writeValidation(w io.Writer, r plugins.Report, manifest string, profile bool) {
	if manifest != "" {
		fmt.Fprintf(w, "Validating plugin manifest: %s\n\n", manifest)
	} else {
		fmt.Fprintf(w, "Validating plugin in: %s\n\n", r.Path)
	}
	if r.Name != "" {
		line := "Plugin: " + r.Name
		if r.Version != "" {
			line += " " + r.Version
		}
		fmt.Fprintf(w, "%s\nDigest: %s\n\n", line, r.Digest)
	}
	if len(r.Errors) > 0 {
		fmt.Fprintf(w, "✘ Found %d error%s:\n\n", len(r.Errors), plural(len(r.Errors)))
		for _, e := range r.Errors {
			fmt.Fprintf(w, "  ❯ %s\n", e)
		}
		fmt.Fprintln(w)
	}
	if len(r.Warnings) > 0 {
		fmt.Fprintf(w, "⚠ Found %d warning%s:\n\n", len(r.Warnings), plural(len(r.Warnings)))
		for _, e := range r.Warnings {
			fmt.Fprintf(w, "  ❯ %s\n", e)
		}
		fmt.Fprintln(w)
	}
	if r.Module != nil && len(r.Module.Notes) > 0 {
		fmt.Fprintf(w, "Validating hooks: %s\n\n", r.Module.HooksFile)
		for _, n := range r.Module.Notes {
			fmt.Fprintf(w, "  ❯ %s\n", n)
		}
		fmt.Fprintln(w)
	}
	if len(r.Bin) > 0 {
		// A note, not a warning: no count line, and --strict passes
		// (Claude Code 2.1.346).
		fmt.Fprintf(w, "Validating plugin: %s\n\n  ❯ %s\n\n", filepath.Join(r.Path, "bin"), plugins.BinNote)
	}
	if len(r.Components) > 0 || len(r.Bin) > 0 {
		fmt.Fprint(w, "Provides:\n\n")
		for _, c := range r.Components {
			fmt.Fprintf(w, "  ❯ %s: %s\n", kindLabel[c.Kind], c.Name)
		}
		if len(r.Bin) > 0 {
			fmt.Fprintf(w, "  ❯ bin: %s\n", strings.Join(r.Bin, ", "))
		}
		fmt.Fprintln(w)
	}
	if len(r.Executables) > 0 {
		fmt.Fprint(w, "Runs (with your user's rights):\n\n")
		for _, e := range r.Executables {
			fmt.Fprintf(w, "  ❯ %s\n", e)
		}
		fmt.Fprintln(w)
	}
	if len(r.Hosts) > 0 {
		names := make([]string, 0, len(r.Hosts))
		for _, h := range r.Hosts {
			if h.Declared {
				names = append(names, h.Host+" (declared)")
			} else {
				names = append(names, h.Host)
			}
		}
		fmt.Fprintf(w, "Hosts: %s\n", strings.Join(names, ", "))
		if len(r.UndeclaredHosts) > 0 {
			fmt.Fprintf(w, "Hosts not declared: %s\n", strings.Join(r.UndeclaredHosts, ", "))
		}
		fmt.Fprintln(w)
	}
	if len(r.Remarks) > 0 {
		fmt.Fprint(w, "Notes:\n\n")
		for _, e := range r.Remarks {
			fmt.Fprintf(w, "  ❯ %s\n", e)
		}
		fmt.Fprintln(w)
	}
	writeDirectoryChecks(w, r, profile)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
