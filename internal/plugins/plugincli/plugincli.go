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

// pluginUsage follows Claude Code's `/plugin validate` help.
const pluginUsage = `Usage: sxh plugin validate [--json] <path>
Validate a plugin directory (or its plugin.json) without enabling it:
list every component it provides, what runs with your user's rights,
and the network hosts it references, flagging hosts its manifest does
not declare.
Examples:
  sxh plugin validate ./my-plugin
  sxh plugin validate ./my-plugin/.claude-plugin/plugin.json`

// Run runs `sxh plugin <verb>` and returns the exit status: 0 on
// success (validation passed, warnings allowed), 1 when the command
// failed, 2 on a usage error. It needs no daemon: the commands read and
// write the plugin files and settings, which a running daemon notices.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "validate" {
		return runManage(args, stdout, stderr)
	}
	var path string
	asJSON := false
	for _, a := range args[1:] {
		switch {
		case a == "--json":
			asJSON = true
		case a == "-h" || a == "--help":
			fmt.Fprintln(stdout, pluginUsage)
			return 0
		case strings.HasPrefix(a, "-") && a != "-":
			fmt.Fprintf(stderr, "sxh plugin validate: unknown flag %s\n%s\n", a, pluginUsage)
			return 2
		case path != "":
			fmt.Fprintf(stderr, "sxh plugin validate: unexpected argument %q\n%s\n", a, pluginUsage)
			return 2
		default:
			path = a
		}
	}
	if path == "" {
		fmt.Fprintln(stderr, pluginUsage)
		return 2
	}
	dir, manifest := pluginTarget(path)
	r := plugins.Validate(dir)
	if asJSON {
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(stdout, string(b))
	} else {
		writeValidation(stdout, r, manifest)
	}
	if !r.Valid {
		return 1
	}
	return 0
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
// errors and warnings, "Provides:", "Runs:", hosts, then the verdict.
func writeValidation(w io.Writer, r plugins.Report, manifest string) {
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
	if len(r.Components) > 0 {
		fmt.Fprint(w, "Provides:\n\n")
		for _, c := range r.Components {
			fmt.Fprintf(w, "  ❯ %s: %s\n", kindLabel[c.Kind], c.Name)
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
	switch {
	case !r.Valid:
		fmt.Fprintln(w, "✘ Validation failed")
	case len(r.Warnings) > 0:
		fmt.Fprintln(w, "✔ Validation passed with warnings")
	default:
		fmt.Fprintln(w, "✔ Validation passed")
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
