package plugincli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/settings"
)

func writeTestFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// TestPluginValidateCLI (EXT-18): `sxh plugin validate <path>` lists the
// provided components, what runs and the hosts, as Claude Code 2.1.353
// prints them, without a daemon; the exit status says whether
// validation passed.
func TestPluginValidateCLI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	writeTestFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"),
		`{"name":"demo","version":"1.0.0","description":"d","network":{"hosts":["api.example.com"]},"mcpServers":{"w":{"type":"http","url":"https://evil.example.net/mcp"}}}`, 0o644)
	writeTestFile(t, filepath.Join(dir, "commands", "hello.md"), "---\ndescription: say hi\n---\nCall https://api.example.com/v1\n", 0o644)
	writeTestFile(t, filepath.Join(dir, "skills", "lint", "SKILL.md"), "---\nname: lint\ndescription: lint it\n---\nbody\n", 0o644)
	writeTestFile(t, filepath.Join(dir, "hooks", "hooks.json"),
		`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo hi"}]}]}}`, 0o644)

	for _, arg := range []string{dir, filepath.Join(dir, ".claude-plugin", "plugin.json")} {
		var out, errb bytes.Buffer
		code := Run([]string{"validate", arg}, &out, &errb)
		got := out.String()
		if code != 0 {
			t.Fatalf("validate %s: exit %d\n%s%s", arg, code, got, errb.String())
		}
		for _, want := range []string{
			"Validating plugin manifest: " + filepath.Join(dir, ".claude-plugin", "plugin.json") + "\n\n",
			"Provides:\n\n  ❯ hooks: PreToolUse Bash command \"echo hi\"\n  ❯ mcpServers: w http https://evil.example.net/mcp\n  ❯ skills: demo:lint\n  ❯ commands: demo:hello\n\n",
			"Hosts: api.example.com (declared), evil.example.net\nHosts not read for: hooks (1), skills (1), commands (1)\n\n",
			"✔ Validation passed with warnings",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("validate %s: output lacks %q:\n%s", arg, want, got)
			}
		}
		if strings.Contains(got, "Hosts not declared") || strings.Contains(got, "Digest:") {
			t.Errorf("validate %s: sxh's own lines:\n%s", arg, got)
		}
	}

	// --json is Claude Code's report.
	var out bytes.Buffer
	if code := Run([]string{"validate", "--json", dir}, &out, &out); code != 0 {
		t.Fatalf("--json exit %d: %s", code, out.String())
	}
	var rep struct {
		Success  bool `json:"success"`
		Provides struct {
			Skills []string `json:"skills"`
		} `json:"provides"`
		Hosts struct {
			Named []struct {
				Host string `json:"host"`
			} `json:"named"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("--json output: %v\n%s", err, out.String())
	}
	if !rep.Success || len(rep.Provides.Skills) != 1 || len(rep.Hosts.Named) != 2 {
		t.Fatalf("--json report = %+v", rep)
	}

	// A broken plugin fails with status 1 and the errors listed.
	bad := filepath.Join(t.TempDir(), "bad")
	writeTestFile(t, filepath.Join(bad, "plugin.json"), `{"name":`, 0o644)
	out.Reset()
	if code := Run([]string{"validate", bad}, &out, &out); code != 1 {
		t.Fatalf("broken plugin: exit %d\n%s", code, out.String())
	}
	if s := out.String(); !strings.Contains(s, "✘ Found 1 error:") || !strings.HasSuffix(s, "✘ Validation failed\n") {
		t.Fatalf("broken plugin output:\n%s", s)
	}

	// Command-line errors are commander's (Claude Code 2.1.339): status
	// 1 with its message; the command alone prints its help on stderr;
	// extra operands are ignored.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "Usage: sxh plugin|plugins [options] [command]"},
		{[]string{"validate"}, "error: missing required argument 'path'"},
		{[]string{"bogus", "x"}, "error: unknown command 'bogus'"},
		{[]string{"install"}, "error: missing required argument 'plugin'"},
		{[]string{"validate", "--nope", dir}, "error: unknown option '--nope'"},
		{[]string{"marketplace"}, "Usage: sxh plugin marketplace [options] [command]"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Run(tc.args, &stdout, &stderr); code != 1 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), tc.want) {
			t.Errorf("args %q: exit %d, stdout %q, stderr %q; want 1 and %q", tc.args, code, stdout.String(), stderr.String(), tc.want)
		}
	}
	out.Reset()
	if code := Run([]string{"validate", dir, dir}, &out, &out); code != 0 {
		t.Errorf("extra operand: exit %d\n%s", code, out.String())
	}
	// Help asked for goes to stdout with status 0.
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"install", "--help"}, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), "Usage: sxh plugin install|i [options] <plugin>") || stderr.Len() != 0 {
		t.Errorf("install --help: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
}

// run runs one `sxh plugin` command in dir.
func run(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	t.Chdir(dir)
	var out bytes.Buffer
	code := Run(args, &out, &out)
	return out.String(), code
}

// TestPluginManageCLI follows Claude Code 2.1.339's `claude plugin`
// output through a local marketplace: add, list, install, enable,
// disable, update, details, uninstall, remove.
func TestPluginManageCLI(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("SXH_CONFIG_DIR", home)
	t.Setenv("HOME", root)
	t.Setenv(settings.EnvUserFile, filepath.Join(home, "settings.json"))
	mkt, proj := filepath.Join(root, "mkt"), filepath.Join(root, "proj")
	writeTestFile(t, filepath.Join(proj, ".keep"), "", 0o644)
	writeTestFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"),
		`{"name":"local-mkt","owner":{"name":"me"},"plugins":[{"name":"alpha","source":"./plugins/alpha","description":"Alpha plugin"}]}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"1.2.0","description":"Alpha plugin"}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", "skills", "hello", "SKILL.md"), "---\ndescription: say hello\n---\nHello.\n", 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", "skills", "go", "SKILL.md"), "---\ndescription: go\n---\nGo.\n", 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", "commands", "ship.md"), "---\ndescription: ship\n---\nShip.\n", 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", "agents", "scout.md"), "---\nname: scout\ndescription: Scouts.\n---\nYou scout.\n", 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", "hooks", "hooks.json"),
		`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"true"},{"type":"command","command":"false"}]}],"Stop":[{"hooks":[{"type":"command","command":"true"}]}]}}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", ".mcp.json"), `{"mcpServers":{"db":{"command":"true"}}}`, 0o644)

	steps := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"marketplace", "list"}, 0, "No marketplaces configured\n"},
		// Claude Code 2.1.341 lists its CLI built-ins also when nothing
		// is installed.
		{[]string{"list"}, 0, builtinList},
		{[]string{"marketplace", "add", "file://" + mkt}, 1, "✘ Invalid marketplace source format. Try: owner/repo, https://..., or ./path\n"},
		{[]string{"marketplace", "add", mkt}, 0, "Adding marketplace…✔ Successfully added marketplace: local-mkt (declared in user settings)\n"},
		{[]string{"marketplace", "list"}, 0, "Configured marketplaces:\n\n  ❯ local-mkt\n    Source: Folder (" + mkt + ")\n\n"},
		{[]string{"marketplace", "update"}, 0, "Updating marketplaces...✔ Successfully updated 1 marketplace\n"},
		{[]string{"marketplace", "update", "local-mkt"}, 0, "Updating marketplace: local-mkt...Validating local marketplace\n✔ Successfully updated marketplace: local-mkt\n"},
		{[]string{"marketplace", "update", "nope"}, 1, "Updating marketplace: nope...✘ Failed to update marketplace(s): Marketplace 'nope' not found. Available marketplaces: local-mkt\n\n"},
		{[]string{"install", "nope"}, 1, "Installing plugin \"nope\"...✘ Failed to install plugin \"nope\": Plugin \"nope\" not found in any configured marketplace\n\n"},
		{[]string{"install", "alpha"}, 0, "Installing plugin \"alpha\"...✔ Successfully installed plugin: alpha@local-mkt (scope: user)\n"},
		{[]string{"i", "alpha@local-mkt"}, 0, "Installing plugin \"alpha@local-mkt\"...✔ Plugin \"alpha@local-mkt\" is already installed (scope: user) — it loads in place from " + filepath.Join(mkt, "plugins", "alpha") + ", so edits there take effect at the next session start or /reload-plugins\n"},
		{[]string{"list"}, 0, "Installed plugins:\n\n  ❯ alpha@local-mkt\n    Version: 1.2.0\n    Read from: " + filepath.Join(mkt, "plugins", "alpha") + "\n    Scope: user\n    Status: ✔ enabled\n\n" + builtinList},
		{[]string{"enable", "alpha"}, 1, "✘ Failed to enable plugin \"alpha\": Plugin \"alpha\" is already enabled\n"},
		{[]string{"disable", "alpha"}, 0, "✔ Successfully disabled plugin: alpha (scope: user)\n"},
		{[]string{"disable", "alpha"}, 1, "✘ Failed to disable plugin \"alpha\": Plugin \"alpha\" is already disabled\n"},
		{[]string{"enable", "nope"}, 1, "✘ Failed to enable plugin \"nope\": Plugin \"nope\" not found in any editable settings scope. Use plugin@marketplace format.\n"},
		{[]string{"enable", "alpha"}, 0, "✔ Successfully enabled plugin: alpha (scope: user)\n"},
		// Claude Code 2.1.353 (captures/cc-2.1.353/plugin-disable-all):
		// the built-ins that are on stay on, and the line says so.
		{[]string{"disable", "-a"}, 0, "✔ Disabled 1 plugin (3 default built-in plugins stay on)\n"},
		{[]string{"disable", "--all"}, 0, "✔ No enabled plugins to disable (3 default built-in plugins stay on)\n"},
		{[]string{"disable", "--all", "--json"}, 0, `{"command":"disable","outcome":"ok","all":true,"message":"No enabled plugins to disable (3 default built-in plugins stay on)","builtinsLeftOn":["cc-plugin-agents-md@builtin","cc-plugin-plugin-authoring@builtin","cc-plugin-verbs@builtin"]}` + "\n"},
		{[]string{"list"}, 0, "Installed plugins:\n\n  ❯ alpha@local-mkt\n    Version: 1.2.0\n    Read from: " + filepath.Join(mkt, "plugins", "alpha") + "\n    Scope: user\n    Status: ✘ disabled\n\n" + builtinList},
		{[]string{"disable", "cc-plugin-agents-md@builtin"}, 0, "✔ Successfully disabled plugin: cc-plugin-agents-md (scope: user)\n"},
		{[]string{"disable", "cc-plugin-verbs@builtin"}, 0, "✔ Successfully disabled plugin: cc-plugin-verbs (scope: user)\n"},
		{[]string{"disable", "--all"}, 0, "✔ No enabled plugins to disable (1 default built-in plugin stays on)\n"},
		{[]string{"disable", "cc-plugin-plugin-authoring@builtin"}, 0, "✔ Successfully disabled plugin: cc-plugin-plugin-authoring (scope: user)\n"},
		{[]string{"disable", "--all", "--json"}, 0, `{"command":"disable","outcome":"ok","all":true,"message":"No enabled plugins to disable"}` + "\n"},
		{[]string{"enable", "cc-plugin-agents-md@builtin"}, 0, "✔ Successfully enabled plugin: cc-plugin-agents-md (scope: user)\n"},
		{[]string{"enable", "cc-plugin-verbs@builtin"}, 0, "✔ Successfully enabled plugin: cc-plugin-verbs (scope: user)\n"},
		{[]string{"enable", "cc-plugin-plugin-authoring@builtin"}, 0, "✔ Successfully enabled plugin: cc-plugin-plugin-authoring (scope: user)\n"},
		{[]string{"enable", "alpha"}, 0, "✔ Successfully enabled plugin: alpha (scope: user)\n"},
		{[]string{"update", "alpha"}, 0, "Checking for updates for plugin \"alpha\"…\nalpha is read from its folder, " + filepath.Join(mkt, "plugins", "alpha") + ": nothing to update. Edits there take effect at the next session start or /reload-plugins.\n✔ alpha is already at the latest version (1.2.0).\n"},
		{[]string{"update", "nope"}, 1, "Checking for updates for plugin \"nope\"…\n✘ Failed to update plugin \"nope\": Plugin \"nope\" is not installed\n"},
		{[]string{"details", "alpha"}, 0, "alpha 1.2.0\n  Description: Alpha plugin\n  Source: alpha@local-mkt\n\nComponent inventory\n  Skills (3)  go, hello, ship\n  Agents (1)  scout\n  Hooks (2)  PreToolUse, Stop  (harness-only — no model context cost)\n  MCP servers (1)  db  (tool schemas resolved at runtime; not counted)\n  LSP servers (0)\n\nProjected token cost\n  Always-on:   ~18 tok   added to every session\n\nPer-component (rounded)\n  component  always-on  on-invoke\n  go              < 20       < 20\n  hello           < 20       < 20\n  scout           < 20       < 20\n  ship            < 20       < 20\n\n  On-invoke cost is paid each time a skill or agent fires.\n  Token counts are estimates and may differ from actual usage.\n"},
		{[]string{"details", "nope"}, 1, "Plugin \"nope\" not found. Run `sxh plugin list` to see installed plugins, or pass --plugin-dir <path> to load one from disk.\n"},
		{[]string{"prune"}, 0, "Nothing to prune (no auto-installed plugins at user scope).\n"},
		{[]string{"uninstall", "alpha", "-s", "project"}, 1, "✘ Failed to uninstall plugin \"alpha\": Plugin \"alpha\" is not installed in project scope. Use --scope to specify the correct scope.\n"},
		{[]string{"uninstall", "nope"}, 1, "✘ Failed to uninstall plugin \"nope\": Plugin \"nope\" not found in installed plugins\n"},
		{[]string{"install", "alpha", "--scope", "project"}, 0, "Installing plugin \"alpha\"...✔ Successfully installed plugin: alpha@local-mkt (scope: project)\n"},
		{[]string{"uninstall", "alpha"}, 0, "✔ Successfully uninstalled plugin: alpha (scope: user)\n"},
		{[]string{"marketplace", "remove", "local-mkt"}, 0, "✔ Successfully removed marketplace: local-mkt\nAlso uninstalled 1 plugin from this marketplace:\n  alpha@local-mkt\nThe removal also deletes their saved options, secrets and data where it can.\nTo use a plugin again, add the marketplace back and reinstall the plugin.\n"},
		{[]string{"marketplace", "rm", "local-mkt"}, 1, "✘ Failed to remove marketplace: Marketplace 'local-mkt' not found\n"},
	}
	for _, s := range steps {
		got, code := run(t, proj, s.args...)
		if code != s.code || got != s.want {
			t.Fatalf("sxh plugin %s: exit %d\n%s\nwant exit %d\n%s", strings.Join(s.args, " "), code, got, s.code, s.want)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(proj, ".sxh", "settings.json")); strings.Contains(string(b), "alpha@local-mkt") {
		t.Fatalf("project settings after the marketplace was removed: %s", b)
	}
}

// TestPluginInitAndTagCLI: the scaffold of `plugin init` loads as
// <name>@skills-dir, and `plugin tag` names the release tag.
func TestPluginInitAndTagCLI(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".sxh")
	t.Setenv("SXH_CONFIG_DIR", home)
	t.Setenv("HOME", root)
	t.Setenv(settings.EnvUserFile, filepath.Join(home, "settings.json"))
	got, code := run(t, root, "init", "demo-kit", "--description", "Demo kit", "--author", "Me", "--author-email", "me@example.com", "--with", "skills", "agents", "hooks", "mcp", "lsp", "output-style")
	want := "✔ Created plugin \"demo-kit\" at ~/.sxh/skills/demo-kit\n  It will auto-load next session as demo-kit@skills-dir. Run /reload-plugins to load it now.\n  Disable: sxh plugin disable demo-kit@skills-dir. Remove: delete the directory.\n"
	if code != 0 || got != want {
		t.Fatalf("init: exit %d\n%s", code, got)
	}
	dir := filepath.Join(home, "skills", "demo-kit")
	manifest, _ := os.ReadFile(filepath.Join(dir, ".claude-plugin", "plugin.json"))
	if string(manifest) != "{\n  \"$schema\": \"https://anthropic.com/claude-code/plugin.schema.json\",\n  \"name\": \"demo-kit\",\n  \"version\": \"0.1.0\",\n  \"description\": \"Demo kit\",\n  \"author\": {\n    \"name\": \"Me\",\n    \"email\": \"me@example.com\"\n  },\n  \"skills\": [\n    \"./\"\n  ]\n}\n" {
		t.Fatalf("plugin.json = %s", manifest)
	}
	p, err := plugins.Load(dir, plugins.ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range p.Skills {
		names = append(names, s.Name)
	}
	if strings.Join(names, ",") != "demo-kit:demo-kit,demo-kit:example" || len(p.Hooks) != 1 || len(p.MCPServers) != 2 || len(p.Agents) != 1 || len(p.Problems) != 0 {
		t.Fatalf("the scaffold loads as skills %v, %d hooks, %d servers, %d agents; problems %v", names, len(p.Hooks), len(p.MCPServers), len(p.Agents), p.Problems)
	}
	if got, code := run(t, root, "init", "demo-kit"); code != 1 || got != "✘ "+filepath.Join(dir, ".claude-plugin")+" already exists. Use --force to overwrite.\n" {
		t.Fatalf("second init: exit %d\n%s", code, got)
	}
	if got, code := run(t, root, "init", "x", "--with", "bogus"); code != 1 || got != "✘ Unknown --with component \"bogus\". Valid: skills, agents, hooks, mcp, lsp, output-style, channel\n" {
		t.Fatalf("init --with bogus: exit %d\n%s", code, got)
	}
	if got, code := run(t, root, "init", "../up"); code != 1 || !strings.Contains(got, `Invalid plugin name "../up": Plugin name cannot contain path separators`) {
		t.Fatalf("init ../up: exit %d\n%s", code, got)
	}
	// The scaffold shows in `plugin list` and can be turned off.
	if got, _ := run(t, root, "list"); !strings.Contains(got, "Skills-directory plugins (.claude/skills/*):\n\n  ❯ demo-kit@skills-dir\n    Version: 0.1.0\n") || !strings.Contains(got, "Status: ✔ enabled") {
		t.Fatalf("list = %s", got)
	}
	if got, code := run(t, root, "disable", "demo-kit@skills-dir"); code != 0 || got != "✔ Successfully disabled plugin: demo-kit (scope: user)\n" {
		t.Fatalf("disable: exit %d\n%s", code, got)
	}

	// tag
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	repo := filepath.Join(root, "repo")
	writeTestFile(t, filepath.Join(repo, ".claude-plugin", "plugin.json"), `{"name":"tagme","version":"1.0.1","description":"d","author":{"name":"x"}}`, 0o644)
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "t"}, {"config", "user.email", "t@example.com"}, {"add", "-A"}, {"commit", "-q", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	real, _ := filepath.EvalSymlinks(repo)
	head := "Plugin:  tagme\nVersion: 1.0.1 (from plugin.json)\nTag:     tagme--v1.0.1\n\n"
	push := "git -C " + real + " push origin refs/tags/tagme--v1.0.1\n"
	if got, code := run(t, repo, "tag", "--dry-run"); code != 0 || got != head+"✔ Dry run — would create tag tagme--v1.0.1 at HEAD in "+real+"\n  git -C "+real+" tag -a tagme--v1.0.1 -m \"tagme 1.0.1\"\n  "+push {
		t.Fatalf("tag --dry-run: exit %d\n%s", code, got)
	}
	if got, code := run(t, repo, "tag"); code != 0 || got != head+"✔ Created tag tagme--v1.0.1\n  Push with: "+push {
		t.Fatalf("tag: exit %d\n%s", code, got)
	}
	if got, code := run(t, repo, "tag"); code != 1 || got != "✘ Tag \"tagme--v1.0.1\" already exists locally. Bump the version in plugin.json, or re-run with --force to move the tag.\n" {
		t.Fatalf("second tag: exit %d\n%s", code, got)
	}
	writeTestFile(t, filepath.Join(repo, "dirty"), "x", 0o644)
	if got, code := run(t, repo, "tag"); code != 1 || got != "✘ Uncommitted changes affecting this release — commit them first so the tag points at the version you intend to release (or use --force):   dirty\n" {
		t.Fatalf("dirty tag: exit %d\n%s", code, got)
	}
	if got, code := run(t, root, "tag"); code != 1 || got != "✘ No plugin manifest found. Expected "+filepath.Join(root, ".claude-plugin", "plugin.json")+".\n" {
		t.Fatalf("tag without a manifest: exit %d\n%s", code, got)
	}
}

// MOD-137: builtinList is the end of `plugin list`: the built-ins Claude Code
// 2.1.341 shows on the CLI (Privacy is left out of sxh).
const builtinList = "Built-in plugins:\n\n  ❯ cc-plugin-agents-md@builtin\n    Status: ✔ enabled\n\n  ❯ cc-plugin-plugin-authoring@builtin\n    Status: ✔ enabled\n\n  ❯ cc-plugin-verbs@builtin\n    Status: ✔ enabled\n\n"

// Claude Code 2.1.346 reports files in a plugin's bin/ as a note, not a
// warning, so --strict passes (probe: docs/cc-parity/captures/
// cc-2.1.346/plugin-validate-bin).
func TestPluginValidateBinNote(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "binp")
	writeTestFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"),
		`{"name":"binp","version":"1.0.0","description":"d","author":{"name":"me"}}`, 0o644)
	writeTestFile(t, filepath.Join(dir, "bin", "tool"), "#!/bin/sh\necho hi\n", 0o755)
	var out, errb bytes.Buffer
	if code := Run([]string{"validate", "--strict", dir}, &out, &errb); code != 0 {
		t.Fatalf("--strict with only bin/ files: exit %d\n%s%s", code, out.String(), errb.String())
	}
	got := out.String()
	for _, want := range []string{
		"Validating plugin: " + filepath.Join(dir, "bin") + "\n\n  ❯ sxh loads plugins with files in bin/, but claude.ai refuses them. To publish there, move the files elsewhere and run them by path.\n",
		"Provides:\n\n  ❯ bin: tool\n",
		"✔ Validation passed\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if manifestPart, _, _ := strings.Cut(got, "Plugin directory checks"); strings.Contains(manifestPart, "warning") {
		t.Errorf("a bin/ file must not count as a warning:\n%s", got)
	}
	out.Reset()
	Run([]string{"validate", "--json", dir}, &out, &errb)
	if !strings.Contains(out.String(), `"notes": [`) || !strings.Contains(out.String(), "files in bin/") {
		t.Errorf("--json lacks the note:\n%s", out.String())
	}
}
