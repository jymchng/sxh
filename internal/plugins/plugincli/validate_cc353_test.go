package plugincli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.353 `plugin validate` (D353-50; captures/
// cc-2.1.353/plugin-validate): the warnings for listed files that never
// load and for a missing author, the plugin directory checks, and the
// verdicts of --strict and --profile directory.
func TestPluginValidateCC353(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pv")
	writeTestFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"),
		`{"name":"pv","version":"1.0.0","description":"d","commands":["./x/cmd.txt"],"outputStyles":["./x/style.txt"],"workflows":["./x/wf.txt"]}`, 0o644)
	for _, f := range []string{"cmd.txt", "style.txt", "wf.txt"} {
		writeTestFile(t, filepath.Join(dir, "x", f), "x\n", 0o644)
	}
	warnings := "⚠ Found 4 warnings:\n\n" +
		"  ❯ commands[0]: Entry is ignored; a file listed in commands must end in lowercase .md: ./x/cmd.txt\n" +
		"  ❯ outputStyles[0]: Entry is ignored; a file listed in outputStyles must end in lowercase .md: ./x/style.txt\n" +
		"  ❯ workflows[0]: Entry is ignored; a file listed in workflows must end in lowercase .js: ./x/wf.txt\n" +
		"  ❯ author: No author information provided. Consider adding author details for plugin attribution\n\n"
	checks := "Plugin directory checks for " + dir + ". The plugin directory is the catalog that plugins are submitted to; this is a subset of what it runs.\n\n" +
		"✘ Found 2 problems the plugin directory refuses a submission for:\n\n" +
		"  ❯ README.md: README missing (README_MISSING). This plugin has no README.md. People who install it and the directory's automated review read the README to learn what it does; the first line of a README in the plugin folder also stands in as the listing summary when plugin.json has no description.\n" +
		"    Fix: Add a README.md to the plugin folder describing what the plugin does, how to use it, and any setup it needs, in at least 40 words. A README at the repository root also counts for a plugin in a sub-folder.\n" +
		"  ❯ LICENSE: License missing (LICENSE_MISSING). This plugin has no LICENSE file and plugin.json has no `license`. The directory requires one of them.\n" +
		"    Fix: Add a LICENSE file to the plugin folder, or set `license` (an SPDX id) in plugin.json. A LICENSE at the repository root also counts for a plugin in a sub-folder.\n\n" +
		"⚠ Found 1 plugin directory warning:\n\n" +
		"  ❯ .claude-plugin/plugin.json icon: No icon (ICON_MISSING). No icon found in the plugin. The validator looked for `icon` in plugin.json and for a file at .claude-plugin/icon.png or .svg, assets/icon.png or .svg, or a similar path.\n" +
		"    Fix: Add a square PNG to the plugin folder at .claude-plugin/icon.png, or a square JPEG at .claude-plugin/icon.jpg with `icon` in plugin.json set to it: 512 to 2048 px on each side, under 2 MB. SVG and WebP are not accepted. That file may become the listing icon only once: the first time the plugin is saved or submitted in the developer portal. Adding or changing it later does not change the icon.\n\n"
	noChange := "These plugin directory checks do not change the result below. To fail on problems the directory refuses a submission for, run this command with --profile directory.\n\n"
	scan := "The directory also runs a safety scan and a policy review that this command does not.\n\n"
	for _, tc := range []struct {
		args []string
		code int
		want []string
		not  string
	}{
		{[]string{"validate", dir}, 0, []string{warnings, checks + noChange + scan + "✔ Validation passed with warnings\n"}, ""},
		{[]string{"validate", "--strict", dir}, 1, []string{warnings, checks + noChange + scan + "✘ Validation failed (--strict treats warnings as errors)\n"}, ""},
		{[]string{"validate", "--profile", "directory", dir}, 1, []string{warnings, checks + scan + "✘ Validation failed (--profile directory: the plugin directory would refuse a submission of this plugin)\n"}, noChange},
	} {
		var out bytes.Buffer
		code := Run(tc.args, &out, &out)
		got := out.String()
		if code != tc.code {
			t.Errorf("%v: exit %d, want %d\n%s", tc.args, code, tc.code, got)
		}
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%v: output lacks\n%s\ngot\n%s", tc.args, w, got)
			}
		}
		if tc.not != "" && strings.Contains(got, tc.not) {
			t.Errorf("%v: output has %q", tc.args, tc.not)
		}
	}

	// With the refusals fixed, --profile directory passes, and fails
	// with --strict on the directory's warning (no icon).
	writeTestFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"pv","version":"1.0.0","description":"d","author":{"name":"me"},"license":"MIT"}`, 0o644)
	writeTestFile(t, filepath.Join(dir, "README.md"), strings.Repeat("word ", 45), 0o644)
	var out bytes.Buffer
	// The README advice comes after the directory checks, before the
	// verdict (capture profile_directory_d2.txt).
	advice := "ℹ Advice (does not change the verdict):\n\n  ❯ " + filepath.Join(dir, "README.md") + `: This README has no line that installs "pv" from a marketplace.`
	if code := Run([]string{"validate", "--profile", "directory", dir}, &out, &out); code != 0 || !strings.Contains(out.String(), scan+advice) || !strings.HasSuffix(out.String(), "/plugin install pv --marketplace <owner>/<repo>\n\n✔ Validation passed\n") {
		t.Errorf("--profile directory: exit %d\n%s", code, out.String())
	}
	out.Reset()
	if code := Run([]string{"validate", "--profile", "directory", "--strict", dir}, &out, &out); code != 1 ||
		!strings.HasSuffix(out.String(), "✘ Validation failed (--profile directory with --strict treats the plugin directory's warnings as errors)\n") {
		t.Errorf("--profile directory --strict: exit %d\n%s", code, out.String())
	}
	out.Reset()
	if code := Run([]string{"validate", "--strict", dir}, &out, &out); code != 0 || !strings.HasSuffix(out.String(), "✔ Validation passed\n") {
		t.Errorf("--strict with sxh's remarks only: exit %d\n%s", code, out.String())
	}
}
