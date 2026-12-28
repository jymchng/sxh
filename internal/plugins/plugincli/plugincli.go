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
	"slices"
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
	dir, _ := pluginTarget(path)
	r := plugins.Validate(dir)
	verdict, code := validationVerdict(r, strict, profile)
	if asJSON {
		b, _ := json.MarshalIndent(ccReport(r, strict, profile, code == 0), "", "  ")
		fmt.Fprintln(stdout, string(b))
	} else {
		writeValidation(stdout, r, profile)
		fmt.Fprintln(stdout, verdict)
	}
	return code
}

// validationVerdict is the last line and the exit status, as Claude
// Code 2.1.353 words them: errors fail; --strict fails on warnings;
// --profile directory fails on what the plugin directory refuses and,
// with --strict, on its warnings.
func validationVerdict(r plugins.Report, strict, profile bool) (string, int) {
	warnings := r.WarningCount()
	switch {
	case !r.Valid:
		return "✘ Validation failed", 1
	case strict && warnings > 0:
		return "✘ Validation failed (--strict treats warnings as errors)", 1
	case profile && r.Directory.Blocking() > 0:
		return "✘ Validation failed (--profile directory: the plugin directory would refuse a submission of this plugin)", 1
	case profile && len(undecidedFileRules(r)) > 0:
		codes := undecidedFileRules(r)
		what := "a plugin directory rule"
		if len(codes) > 1 {
			what = "plugin directory rules"
		}
		return fmt.Sprintf("✘ Validation failed (--profile directory: %s could not be decided, because MCP or hooks files were not checked or could not be used: %s)", what, strings.Join(codes, ", ")), 1
	case profile && strict && r.Directory.Warnings() > 0:
		return "✘ Validation failed (--profile directory with --strict treats the plugin directory's warnings as errors)", 1
	case warnings > 0:
		return "✔ Validation passed with warnings", 0
	}
	return "✔ Validation passed", 0
}

// undecidedFileRules are the rules of the plugin directory that could
// not be decided because a hooks or MCP file could not be used (the
// privacy rule, which waits on them, is not named).
func undecidedFileRules(r plugins.Report) []string {
	var out []string
	if r.Directory == nil {
		return nil
	}
	for _, c := range r.Directory.Undecided {
		if c != "PRIVACY_URL_MISSING" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// ccFile is one checked file of Claude Code's --json report.
type ccFile struct {
	File        string            `json:"file"`
	Type        string            `json:"type"`
	Errors      []plugins.Finding `json:"errors"`
	Warnings    []plugins.Finding `json:"warnings"`
	Notes       []string          `json:"notes"`
	GatingHooks []ccGatingHook    `json:"gatingHooks"`
	Wasm        []string          `json:"wasm"`
	Modules     []string          `json:"modules"`
}

// ccGatingHook is a gating hook of a hooks module (Claude Code 2.1.358,
// live, capture cc-2.1.358/extensions-runtime, case md2).
type ccGatingHook struct {
	Module   string `json:"module"`
	Pattern  string `json:"pattern"`
	Hook     string `json:"hook"`
	HasCatch bool   `json:"hasCatch"`
}

// ccDirectory is the "directory" member of Claude Code's --json report.
type ccDirectory struct {
	Profile    *string                    `json:"profile"`
	Findings   []plugins.DirectoryFinding `json:"findings"`
	Undecided  []string                   `json:"undecided"`
	Incomplete bool                       `json:"incomplete"`
	Failure    *string                    `json:"failure"`
	Notes      []string                   `json:"notes"`
}

// ccValidation is `plugin validate --json` of a plugin, in Claude Code
// 2.1.353's shape (captures/cc-2.1.353/plugin-validate/pv.json).
type ccValidation struct {
	Success  bool                 `json:"success"`
	Strict   bool                 `json:"strict"`
	Target   string               `json:"target"`
	Manifest *ccFile              `json:"manifest"`
	Contents []ccFile             `json:"contents"`
	Provides *plugins.Provides    `json:"provides"`
	Hosts    *plugins.HostsReport `json:"hosts"`
	Runs     *plugins.Runs        `json:"runs"`
	Advice   []plugins.Advice     `json:"advice"`
	// Directory is null when the manifest could not be read.
	Directory *ccDirectory `json:"directory"`
}

func toCCFile(f plugins.FileReport) ccFile {
	c := ccFile{File: f.File, Type: f.Type, Errors: f.Errors, Warnings: f.Warnings, Notes: f.Notes,
		GatingHooks: []ccGatingHook{}, Wasm: []string{}, Modules: []string{}}
	if c.Errors == nil {
		c.Errors = []plugins.Finding{}
	}
	if c.Warnings == nil {
		c.Warnings = []plugins.Finding{}
	}
	if c.Notes == nil {
		c.Notes = []string{}
	}
	if f.Type == "hooks" {
		c.Modules = nil // Claude Code prints null here
	}
	if m := f.Module; m != nil && m.Uses != nil {
		for _, h := range m.Uses.Hooks {
			if h.IsGate {
				c.GatingHooks = append(c.GatingHooks, ccGatingHook{Module: m.Module, Pattern: h.Pattern, Hook: h.Pattern + h.Matcher, HasCatch: h.HasCatch})
			}
		}
	}
	return c
}

// ccReport is the report in Claude Code's --json shape.
func ccReport(r plugins.Report, strict, profile, success bool) ccValidation {
	out := ccValidation{Success: success, Strict: strict, Target: r.Path, Contents: []ccFile{},
		Provides: r.Provides, Hosts: r.HostsReport, Runs: r.Runs, Advice: r.Advice}
	if out.Advice == nil {
		out.Advice = []plugins.Advice{}
	}
	if r.ManifestFile != "" {
		out.Target = r.ManifestFile
		m := toCCFile(plugins.FileReport{File: r.ManifestFile, Type: "plugin", Errors: r.ManifestErrors, Warnings: r.ManifestWarnings})
		out.Manifest = &m
	}
	for _, c := range r.Contents {
		out.Contents = append(out.Contents, toCCFile(c))
	}
	if d := r.Directory; d != nil {
		cd := &ccDirectory{Findings: d.Findings, Undecided: d.Undecided, Incomplete: d.Incomplete, Notes: d.Notes}
		if profile {
			name := "directory"
			cd.Profile = &name
		}
		out.Directory = cd
	}
	return out
}

// writeDirectoryChecks prints the plugin directory checks block.
func writeDirectoryChecks(w io.Writer, r plugins.Report, profile, session bool) {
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
				where = strings.TrimSpace(where + " " + f.Field)
			}
			title := f.Title
			if title != "" {
				title += " "
			}
			if where != "" {
				where += ": "
			}
			fmt.Fprintf(w, "  ❯ %s%s(%s). %s\n", where, title, f.Code, f.Message)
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
	if len(d.Notes) > 0 {
		fmt.Fprint(w, "About these checks:\n\n")
		for _, n := range d.Notes {
			fmt.Fprintf(w, "  ❯ %s\n", n)
		}
		fmt.Fprintln(w)
	}
	if len(d.Findings) == 0 {
		if len(d.Notes) > 0 {
			fmt.Fprint(w, "✔ These checks found nothing to report in what they looked at. The notes above say what they did not look at or apply.\n\n")
		} else {
			fmt.Fprint(w, "✔ These checks found nothing to report\n\n")
		}
	}
	if !profile && len(d.Findings) > 0 {
		fmt.Fprint(w, "These plugin directory checks do not change the result below.")
		if d.Blocking() > 0 {
			if session {
				// In a session (Claude Code 2.1.353, tui-se8.txt) the
				// command is named.
				fmt.Fprint(w, " To fail on problems the directory refuses a submission for, run sxh plugin validate <path> --profile directory.")
			} else {
				fmt.Fprint(w, " To fail on problems the directory refuses a submission for, run this command with --profile directory.")
			}
		}
		fmt.Fprint(w, "\n\n")
	}
	fmt.Fprint(w, "The directory also runs a safety scan and a policy review that this command does not.\n\n")
	if profile && d.Blocking() == 0 && len(undecidedFileRules(r)) > 0 {
		fmt.Fprint(w, "--profile directory fails this run because one or more rules could not be decided. The notes under \"About these checks\" (directory.notes in --json) name the files and say what to do.\n\n")
	}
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

// writeFindings prints "✘ Found N errors:" and "⚠ Found N warnings:"
// with their rows.
func writeFindings(w io.Writer, errs, warnings []plugins.Finding) {
	row := func(f plugins.Finding) string {
		if f.Path == "" {
			return f.Message
		}
		return f.Path + ": " + f.Message
	}
	if len(errs) > 0 {
		fmt.Fprintf(w, "✘ Found %d error%s:\n\n", len(errs), plural(len(errs)))
		for _, e := range errs {
			fmt.Fprintf(w, "  ❯ %s\n", row(e))
		}
		fmt.Fprintln(w)
	}
	if len(warnings) > 0 {
		fmt.Fprintf(w, "⚠ Found %d warning%s:\n\n", len(warnings), plural(len(warnings)))
		for _, e := range warnings {
			fmt.Fprintf(w, "  ❯ %s\n", row(e))
		}
		fmt.Fprintln(w)
	}
}

// writeValidation prints the report in Claude Code 2.1.353's layout:
// the manifest's errors and warnings, a section per checked file,
// "Provides:", "Runs:", the hosts lines, the plugin directory checks
// and the advice. The caller prints the verdict.
func writeValidation(w io.Writer, r plugins.Report, profile bool) {
	writeValidationAs(w, r, profile, false)
}

// SessionValidationText is `/plugin validate <path>` in a session, as
// Claude Code 2.1.353 prints it (captures/cc-2.1.353/plugin-validate-
// more/tui-*.txt): the command line's report without "Provides:",
// "Runs:" and the hosts lines, "•" in place of "❯", then the verdict.
func SessionValidationText(r plugins.Report) string {
	var b strings.Builder
	writeValidationAs(&b, r, false, true)
	verdict, _ := validationVerdict(r, false, false)
	b.WriteString(verdict)
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		if rest, ok := strings.CutPrefix(l, "  ❯ "); ok {
			lines[i] = "  • " + rest
		}
	}
	return strings.Join(lines, "\n")
}

func writeValidationAs(w io.Writer, r plugins.Report, profile, session bool) {
	switch {
	case r.ManifestFile != "":
		fmt.Fprintf(w, "Validating plugin manifest: %s\n\n", r.ManifestFile)
		writeFindings(w, r.ManifestErrors, r.ManifestWarnings)
	case r.NoManifest:
		fmt.Fprintf(w, "Validating components in: %s\n\n", r.Path)
	default:
		fmt.Fprintf(w, "Validating plugin in: %s\n\n", r.Path)
		writeFindings(w, r.ManifestErrors, r.ManifestWarnings)
	}
	for _, c := range r.Contents {
		fmt.Fprintf(w, "Validating %s: %s\n\n", c.Type, c.File)
		writeFindings(w, c.Errors, c.Warnings)
		for _, n := range c.Notes {
			fmt.Fprintf(w, "  ❯ %s\n", n)
		}
		if len(c.Notes) > 0 {
			fmt.Fprintln(w)
		}
	}
	for _, sec := range []struct {
		head  string
		lines []string
	}{{"Provides:", r.Provides.Lines()}, {"Runs:", r.Runs.Lines()}} {
		if len(sec.lines) == 0 || session {
			continue
		}
		fmt.Fprintf(w, "%s\n\n", sec.head)
		for _, l := range sec.lines {
			fmt.Fprintf(w, "  ❯ %s\n", l)
		}
		fmt.Fprintln(w)
	}
	if lines := r.HostsReport.Lines(); len(lines) > 0 && !session {
		fmt.Fprintf(w, "%s\n\n", strings.Join(lines, "\n"))
	}
	if r.Directory != nil {
		writeDirectoryChecks(w, r, profile, session)
	}
	if len(r.Advice) > 0 {
		fmt.Fprint(w, "ℹ Advice (does not change the verdict):\n\n")
		for _, a := range r.Advice {
			fmt.Fprintf(w, "  ❯ %s: %s\n      %s\n", a.File, a.Message, a.InstallLine)
		}
		fmt.Fprintln(w)
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
