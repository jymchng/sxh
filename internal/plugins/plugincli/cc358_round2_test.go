package plugincli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// TestPluginCLI358 follows Claude Code 2.1.358's `claude plugin` through
// a local marketplace (OWN-122, second round; every text seen live:
// docs/cc-parity/captures/cc-2.1.358/extensions-cli).
func TestPluginCLI358(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("SXH_CONFIG_DIR", home)
	t.Setenv("HOME", root)
	t.Setenv(settings.EnvUserFile, filepath.Join(home, "settings.json"))
	// Dependencies of a local marketplace are installed with
	// non-essential traffic off.
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
	mkt, proj := filepath.Join(root, "mk"), filepath.Join(root, "proj")
	writeTestFile(t, filepath.Join(proj, ".keep"), "", 0o644)
	entries := []string{}
	plugin := func(name, manifest string) {
		entries = append(entries, `{"name":"`+name+`","source":"./plugins/`+name+`"}`)
		writeTestFile(t, filepath.Join(mkt, "plugins", name, ".claude-plugin", "plugin.json"), manifest, 0o644)
	}
	plugin("alpha", `{"name":"alpha","version":"1.2.3"}`)
	plugin("gamma", `{"name":"gamma","version":"0.1.0","dependencies":["alpha"]}`)
	plugin("delta", `{"name":"delta","version":"1.0.0","dependencies":["alpha","zeta"]}`)
	plugin("zeta", `{"name":"zeta","version":"1.0.0"}`)
	plugin("ranged", `{"name":"ranged","version":"1.0.0","dependencies":[{"name":"alpha","version":"^9.0.0"}]}`)
	plugin("broken", `{"name": "broken", "version": 5, bad`)
	plugin("badver", `{"name":"badver","version":5}`)
	plugin("badagents", `{"name":"badagents","agents":"./noagents"}`)
	plugin("arr", `[]`)
	plugin("badauthor", `{"name":"badauthor","author":"str"}`)
	entries = append(entries, `{"name":"missing","source":"./plugins/missing"}`)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", ".mcp.json"), `{"mcpServers":{"asrv":{"command":"python3","args":["${CLAUDE_PLUGIN_ROOT}/srv.py"]}}}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", "commands", "hello.md"), "---\ndescription: hi\n---\nHello\n", 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "alpha", "commands", "sub", "deep.md"), "---\ndescription: deep\n---\nDeep\n", 0o644)
	writeTestFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"localmk","owner":{"name":"me"},"plugins":[`+strings.Join(entries, ",")+`]}`, 0o644)
	alphaDir := filepath.Join(mkt, "plugins", "alpha")
	temp := regexp.MustCompile(`temp_local_\d{13}_[0-9a-z]{6}`)
	inPlace := " — it loads in place from " + alphaDir + ", so edits there take effect at the next session start or /reload-plugins"

	steps := []struct {
		args []string
		code int
		want string
	}{
		// A progress text has no line end: the result follows it, and a
		// failure (on stderr) is followed by the line end on stdout.
		{[]string{"marketplace", "add", filepath.Join(root, "nope")}, 1, "✘ Path does not exist: " + filepath.Join(root, "nope") + "\n"},
		{[]string{"marketplace", "add", filepath.Join(root, "nope"), "--json"}, 1, `{"command":"marketplace-add","outcome":"failed","message":"Path does not exist: ` + filepath.Join(root, "nope") + `","failureCode":"invalid_source"}` + "\n✘ Path does not exist: " + filepath.Join(root, "nope") + "\n"},
		{[]string{"marketplace", "add", mkt, "--json"}, 0, `{"command":"marketplace-add","outcome":"ok","marketplace":"localmk","message":"Successfully added marketplace: localmk (declared in user settings)"}` + "\n"},
		{[]string{"marketplace", "add", mkt}, 0, "Adding marketplace…✔ Marketplace 'localmk' already on disk — declared in user settings\n"},
		{[]string{"marketplace", "list", "--json"}, 0, "[\n  {\n    \"name\": \"localmk\",\n    \"source\": \"directory\",\n    \"path\": \"" + mkt + "\",\n    \"installLocation\": \"" + mkt + "\"\n  }\n]\n"},
		{[]string{"install", "alpha", "-s", "bogus"}, 1, "Unknown scope \"bogus\". Use one of: user, project, local.\n"},
		{[]string{"install", "alpha", "-s", "bogus", "--json"}, 1, "Unknown scope \"bogus\". Use one of: user, project, local.\n"},
		{[]string{"install", "alpha@nomk"}, 1, "Installing plugin \"alpha@nomk\"...✘ Failed to install plugin \"alpha@nomk\": Plugin \"alpha\" not found in marketplace \"nomk\". No marketplace by that name has been added. Check the name. If it's right, ask whoever shared the plugin for the marketplace's source (a GitHub repository, git URL, or path), run `sxh plugin marketplace add <source>`, then run the install again.\n\n"},
		{[]string{"install", "nope@localmk", "--json"}, 1, `{"command":"install","outcome":"failed","plugin":"nope@localmk","scope":"user","message":"Plugin \"nope\" not found in marketplace \"localmk\". Your local copy may be out of date — try ` + "`sxh plugin marketplace update localmk`" + `.","failureCode":"not_found"}` + "\n✘ Failed to install plugin \"nope@localmk\": Plugin \"nope\" not found in marketplace \"localmk\". Your local copy may be out of date — try `sxh plugin marketplace update localmk`.\n"},
		{[]string{"install", "missing@localmk", "--json"}, 1, `{"command":"install","outcome":"failed","plugin":"missing@localmk","scope":"user","message":"Source path does not exist: ` + filepath.Join(mkt, "plugins", "missing") + `","failureCode":"source_missing"}` + "\n✘ Failed to install plugin \"missing@localmk\": Source path does not exist: " + filepath.Join(mkt, "plugins", "missing") + "\n"},
		// Manifests that are not JSON or break the schema are refused.
		{[]string{"install", "broken@localmk"}, 1, "Installing plugin \"broken@localmk\"...✘ Failed to install plugin \"broken@localmk\": Plugin TEMP has a corrupt manifest file at " + filepath.Join(home, "plugins", "cache", "TEMP", ".claude-plugin", "plugin.json") + ".\n\nJSON parse error: JSON Parse error: Property name must be a string literal\n\n"},
		{[]string{"install", "badver@localmk"}, 1, "Installing plugin \"badver@localmk\"...✘ Failed to install plugin \"badver@localmk\": Plugin TEMP has an invalid manifest file at " + filepath.Join(home, "plugins", "cache", "TEMP", ".claude-plugin", "plugin.json") + ".\n\nValidation errors: version: Invalid input: expected string, received number\n\n"},
		{[]string{"install", "badagents@localmk"}, 1, "Installing plugin \"badagents@localmk\"...✘ Failed to install plugin \"badagents@localmk\": Plugin TEMP has an invalid manifest file at " + filepath.Join(home, "plugins", "cache", "TEMP", ".claude-plugin", "plugin.json") + ".\n\nValidation errors: agents: Invalid string: must end with \".md\"\n\n"},
		{[]string{"install", "arr@localmk"}, 1, "Installing plugin \"arr@localmk\"...✘ Failed to install plugin \"arr@localmk\": Plugin TEMP has an invalid manifest file at " + filepath.Join(home, "plugins", "cache", "TEMP", ".claude-plugin", "plugin.json") + ".\n\nValidation errors: manifest must be an object\n\n"},
		{[]string{"install", "badauthor@localmk"}, 0, "Installing plugin \"badauthor@localmk\"...✔ Successfully installed plugin: badauthor@localmk (scope: user)\n"},
		{[]string{"uninstall", "badauthor"}, 0, "✔ Successfully uninstalled plugin: badauthor (scope: user)\n"},
		// Dependencies, named without their marketplace.
		{[]string{"install", "gamma@localmk", "--json"}, 0, `{"command":"install","outcome":"ok","plugin":"gamma@localmk","pluginId":"gamma@localmk","scope":"user","message":"Successfully installed plugin: gamma@localmk (scope: user) (+ 1 dependency: alpha)"}` + "\n"},
		{[]string{"install", "alpha@localmk", "--json"}, 0, `{"command":"install","outcome":"ok","plugin":"alpha@localmk","pluginId":"alpha@localmk","scope":"user","message":"Plugin \"alpha@localmk\" is already installed (scope: user) — marked as manually installed` + inPlace + `","installedVersion":"1.2.3","availableVersion":"1.2.3"}` + "\n"},
		{[]string{"install", "delta"}, 0, "Installing plugin \"delta\"...✔ Successfully installed plugin: delta@localmk (scope: user) (+ 1 dependency: zeta)\n"},
		{[]string{"disable", "alpha"}, 1, "✘ Failed to disable plugin \"alpha\": alpha is still required by delta, gamma. Disable those plugins first, or disable everything together: sxh plugin disable delta@localmk && sxh plugin disable gamma@localmk && sxh plugin disable alpha@localmk\n"},
		{[]string{"disable", "zeta", "--json"}, 1, `{"command":"disable","outcome":"failed","plugin":"zeta","message":"zeta is still required by delta. Disable that plugin first, or disable everything together: sxh plugin disable delta@localmk && sxh plugin disable zeta@localmk","failureCode":"required_by_dependents","reverseDependents":["delta"],"disableFirst":["delta@localmk"]}` + "\n✘ Failed to disable plugin \"zeta\": zeta is still required by delta. Disable that plugin first, or disable everything together: sxh plugin disable delta@localmk && sxh plugin disable zeta@localmk\n"},
		{[]string{"enable", "alpha@localmk"}, 1, "✘ Failed to enable plugin \"alpha@localmk\": Plugin \"alpha@localmk\" is already enabled\n"},
		{[]string{"enable", "alpha", "-s", "project"}, 1, "✘ Failed to enable plugin \"alpha\": Plugin \"alpha\" is already enabled at project scope\n"},
		{[]string{"enable", "alpha@localmk", "--json"}, 1, `{"command":"enable","outcome":"failed","plugin":"alpha@localmk","message":"Plugin \"alpha@localmk\" is already enabled","failureCode":"already_in_goal_state","alreadyInGoalState":true}` + "\n✘ Failed to enable plugin \"alpha@localmk\": Plugin \"alpha@localmk\" is already enabled\n"},
		{[]string{"enable", "nope", "--json"}, 1, `{"command":"enable","outcome":"failed","plugin":"nope","message":"Plugin \"nope\" not found in any editable settings scope. Use plugin@marketplace format.","failureCode":"ambiguous_marketplace"}` + "\n✘ Failed to enable plugin \"nope\": Plugin \"nope\" not found in any editable settings scope. Use plugin@marketplace format.\n"},
		{[]string{"disable", "alpha", "-s", "bogus"}, 1, "Unknown scope \"bogus\". Use one of: user, project, local\n"},
		{[]string{"disable", "delta", "--json"}, 0, `{"command":"disable","outcome":"ok","plugin":"delta","pluginId":"delta@localmk","scope":"user","message":"Successfully disabled plugin: delta (scope: user)"}` + "\n"},
		{[]string{"disable", "zeta"}, 0, "✔ Successfully disabled plugin: zeta (scope: user)\n"},
		{[]string{"enable", "delta"}, 0, "✔ Successfully enabled plugin: delta (scope: user) (also enabled 1 dependency: zeta)\n"},
		// An installed dependency outside the range: the command fails,
		// the plugin is installed and does not load, and holds nothing.
		{[]string{"install", "ranged"}, 1, "Installing plugin \"ranged\"...✘ Failed to install plugin \"ranged\": Dependency \"alpha@localmk\" is installed at 1.2.3, which does not satisfy: ^9.0.0. To look for a version in range, run `sxh plugin update alpha@localmk`\n\n"},
		{[]string{"disable", "alpha"}, 1, "✘ Failed to disable plugin \"alpha\": alpha is still required by delta, gamma. Disable those plugins first, or disable everything together: sxh plugin disable delta@localmk && sxh plugin disable gamma@localmk && sxh plugin disable alpha@localmk\n"},
		// update
		{[]string{"update", "alpha", "-s", "bogus"}, 1, "Unknown scope \"bogus\". Use one of: user, project, local, managed\n"},
		{[]string{"update", "alpha@localmk"}, 0, "Checking for updates for plugin \"alpha@localmk\"…\nalpha is read from its folder, " + alphaDir + ": nothing to update. Edits there take effect at the next session start or /reload-plugins.\n✔ alpha is already at the latest version (1.2.3).\n"},
		{[]string{"update", "alpha", "--json"}, 0, `{"command":"update","outcome":"ok","plugin":"alpha","pluginId":"alpha@localmk","scope":"user","message":"alpha is already at the latest version (1.2.3).","updateOutcome":"up_to_date","oldVersion":"1.2.3","newVersion":"1.2.3"}` + "\n"},
		{[]string{"update", "alpha", "-s", "project", "--json"}, 1, `{"command":"update","outcome":"failed","plugin":"alpha","pluginId":"alpha@localmk","scope":"project","message":"Plugin \"alpha\" is not installed at scope project (` + proj + `)","failureCode":"not_installed_at_scope"}` + "\nChecking… ✘ Failed to update plugin \"alpha\": Plugin \"alpha\" is not installed at scope project (" + proj + ")\n"},
		{[]string{"update", "alpha", "-s", "project"}, 1, "Checking for updates for plugin \"alpha\" at project scope…\n✘ Failed to update plugin \"alpha\": Plugin \"alpha\" is not installed at scope project (" + proj + ")\n"},
		{[]string{"update", "nope", "--json"}, 1, `{"command":"update","outcome":"failed","plugin":"nope","message":"Plugin \"nope\" is not installed","failureCode":"not_installed"}` + "\n✘ Failed to update plugin \"nope\": Plugin \"nope\" is not installed\n"},
		{[]string{"update", "alpha@nomk"}, 1, "Checking for updates for plugin \"alpha@nomk\"…\n✘ Failed to update plugin \"alpha@nomk\": Plugin \"alpha\" not found\n"},
		// details: the commands of sub-folders are not listed; a plugin
		// that is not installed is named on stdout without a mark.
		{[]string{"details", "nope"}, 1, "Plugin \"nope\" not found. Run `sxh plugin list` to see installed plugins, or pass --plugin-dir <path> to load one from disk.\n"},
		// uninstall
		{[]string{"uninstall", "nope", "--json"}, 1, `{"command":"uninstall","outcome":"failed","plugin":"nope","scope":"user","message":"Plugin \"nope\" not found in installed plugins","failureCode":"not_installed"}` + "\n✘ Failed to uninstall plugin \"nope\": Plugin \"nope\" not found in installed plugins\n"},
		{[]string{"uninstall", "alpha", "-s", "bogus"}, 1, "Unknown scope \"bogus\". Use one of: user, project, local.\n"},
		{[]string{"uninstall", "zeta"}, 0, "✔ Successfully uninstalled plugin: zeta (scope: user) — warning: required by delta\n"},
		{[]string{"uninstall", "gamma@localmk", "--keep-data", "--json"}, 0, `{"command":"uninstall","outcome":"ok","plugin":"gamma@localmk","pluginId":"gamma@localmk","scope":"user","keptData":true,"message":"Successfully uninstalled plugin: gamma (scope: user)"}` + "\n"},
		// marketplace update and remove
		{[]string{"marketplace", "update", "--json"}, 1, "✘ --json needs a marketplace name, for example: sxh plugin marketplace update <name> --json\n"},
		{[]string{"marketplace", "update", "localmk"}, 0, "Updating marketplace: localmk...Validating local marketplace\n✔ Successfully updated marketplace: localmk\n"},
		{[]string{"marketplace", "update", "localmk", "--json"}, 0, `{"command":"marketplace-update","outcome":"ok","marketplace":"localmk","message":"Validating local marketplace\nSuccessfully updated marketplace: localmk"}` + "\n"},
		{[]string{"marketplace", "update", "nomk", "--json"}, 1, `{"command":"marketplace-update","marketplace":"nomk","outcome":"failed","message":"Marketplace 'nomk' not found. Available marketplaces: localmk","failureCode":"not_configured"}` + "\n✘ Failed to update marketplace(s): Marketplace 'nomk' not found. Available marketplaces: localmk\n"},
		{[]string{"marketplace", "remove", "nomk", "--json"}, 1, `{"command":"marketplace-remove","marketplace":"nomk","outcome":"failed","message":"Marketplace 'nomk' not found","failureCode":"not_configured"}` + "\n✘ Failed to remove marketplace: Marketplace 'nomk' not found\n"},
	}
	for _, s := range steps {
		got, code := run(t, proj, s.args...)
		got = temp.ReplaceAllString(got, "TEMP")
		want := strings.Replace(s.want, "Checking… ", "", 1)
		if code != s.code || got != want {
			t.Fatalf("sxh plugin %s: exit %d\n%s\nwant exit %d\n%s", strings.Join(s.args, " "), code, got, s.code, want)
		}
	}

	// plugin list: the status and the one error of a plugin whose
	// dependency is not met; --json keeps Claude Code's member order.
	got, _ := run(t, proj, "list")
	for _, want := range []string{
		"  ❯ delta@localmk\n    Version: 1.0.0\n    Read from: " + filepath.Join(mkt, "plugins", "delta") + "\n    Scope: user\n    Status: ✘ failed to load\n    Error: Dependency \"zeta@localmk\" is not installed — run `sxh plugin install zeta@localmk`, or check that its marketplace is added\n\n",
		"    Status: ✘ failed to load\n    Error: Requires \"alpha@localmk\" ^9.0.0, installed 1.2.3\n\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("list lacks %q:\n%s", want, got)
		}
	}
	got, _ = run(t, proj, "list", "--json")
	for _, want := range []string{
		"  {\n    \"id\": \"alpha@localmk\",\n    \"version\": \"1.2.3\",\n    \"scope\": \"user\",\n    \"enabled\": true,\n    \"installPath\": \"" + filepath.Join(home, "plugins", "cache", "localmk", "alpha", "1.2.3") + "\",\n    \"readFromFolder\": \"" + alphaDir + "\",\n    \"folderVersion\": \"1.2.3\",\n    \"installedAt\": \"",
		"    \"mcpServers\": {\n      \"asrv\": {\n        \"command\": \"python3\",\n        \"args\": [\n          \"${CLAUDE_PLUGIN_ROOT}/srv.py\"\n        ]",
		"    \"mcpServerNamespace\": \"alpha\",\n    \"projectEnabled\": false\n  }",
		"    \"errors\": [\n      \"Requires \\\"alpha@localmk\\\" ^9.0.0, installed 1.2.3\"\n    ],\n    \"errorDetails\": [\n      {\n        \"type\": \"dependency-version-unsatisfied\",\n        \"plugin\": \"ranged\",\n        \"dependency\": \"alpha@localmk\",\n        \"required\": \"^9.0.0\"\n      }\n    ],\n    \"projectEnabled\": false",
		"        \"type\": \"dependency-unsatisfied\",\n        \"plugin\": \"delta\",\n        \"dependency\": \"zeta@localmk\",\n        \"cause\": \"not-found\"\n",
		"  {\n    \"id\": \"cc-plugin-agents-md@builtin\",\n    \"version\": \"unknown\",\n    \"scope\": \"user\",\n    \"enabled\": true,\n    \"hasUserConfig\": true,\n    \"displayName\": \"AGENTS.md\",",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("list --json lacks %q:\n%s", want, got)
		}
	}
	got, _ = run(t, proj, "list", "--available", "--json")
	if !strings.HasPrefix(got, "{\n  \"installed\": [") || !strings.Contains(got, "    {\n      \"pluginId\": \"zeta@localmk\",\n      \"name\": \"zeta\",\n      \"marketplaceName\": \"localmk\",\n      \"source\": \"./plugins/zeta\"\n    }") {
		t.Errorf("list --available --json:\n%s", got)
	}
	got, _ = run(t, proj, "details", "alpha")
	if !strings.Contains(got, "  Skills (1)  hello\n") {
		t.Errorf("details alpha:\n%s", got)
	}
	// An in-place plugin whose folder has a new version is updated.
	if err := os.WriteFile(filepath.Join(alphaDir, ".claude-plugin", "plugin.json"), []byte(`{"name":"alpha","version":"1.4.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, code := run(t, proj, "update", "alpha@localmk", "--json")
	if want := `{"command":"update","outcome":"ok","plugin":"alpha@localmk","pluginId":"alpha@localmk","scope":"user","message":"Plugin \"alpha\" updated from 1.2.3 to 1.4.0 for scope user. Restart to apply changes.","updateOutcome":"updated","oldVersion":"1.2.3","newVersion":"1.4.0"}` + "\n"; code != 0 || got != want {
		t.Errorf("update: %d %s", code, got)
	}
	// The installs record an auto-installed dependency as "auto".
	got, _ = run(t, proj, "install", "gamma")
	if !strings.HasSuffix(got, "✔ Successfully installed plugin: gamma@localmk (scope: user)\n") {
		t.Errorf("install gamma: %s", got)
	}
	b, _ := os.ReadFile(filepath.Join(home, "plugins", "installed_plugins.json"))
	if strings.Contains(string(b), "autoInstalled") {
		t.Errorf("installed_plugins.json: %s", b)
	}
}

// TestValidate358 are the validator's answers Claude Code 2.1.358 gives
// (live).
func TestValidate358(t *testing.T) {
	root := t.TempDir()
	cases := []struct{ name, manifest, want string }{
		{"arr", `[]`, "  ❯ root: manifest must be an object\n"},
		{"agents", `{"name":"agents","agents":"./noagents"}`, "✘ Found 2 errors:\n\n  ❯ agents: Invalid string: must end with \".md\"\n  ❯ agents[0]: Path not found: ./noagents. The runtime loader will report this as a load failure.\n\n"},
		{"srv", `{"name":"srv","mcpServers":{"x":{"command":5}}}`, "✘ Found 1 error:\n\n  ❯ mcpServers: Invalid input\n\n"},
		{"comma", `{"name": "comma", "version": 5, bad`, "  ❯ json: Invalid JSON syntax: JSON Parse error: Property name must be a string literal\n"},
		{"brace", `{bad`, "  ❯ json: Invalid JSON syntax: JSON Parse error: Expected '}'\n"},
	}
	for _, c := range cases {
		dir := filepath.Join(root, c.name)
		writeTestFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), c.manifest, 0o644)
		got, code := run(t, root, "validate", dir)
		if code != 1 || !strings.Contains(got, c.want) || strings.Contains(got, "No version specified") {
			t.Errorf("%s: exit %d\n%s\nwant %q", c.name, code, got, c.want)
		}
	}
	// A folder with neither a manifest nor a component folder, and a
	// path that is not there.
	bare := filepath.Join(root, "bare")
	writeTestFile(t, filepath.Join(bare, "cmds", "x.md"), "x\n", 0o644)
	got, code := run(t, root, "validate", bare)
	if want := "Validating plugin manifest: " + bare + "\n\n✘ Found 1 error:\n\n  ❯ directory: No manifest found in directory. Expected .claude-plugin/marketplace.json or .claude-plugin/plugin.json\n\n✘ Validation failed\n"; code != 1 || got != want {
		t.Errorf("bare: exit %d\n%s", code, got)
	}
	gone := filepath.Join(root, "gone")
	got, code = run(t, root, "validate", gone)
	if want := "Validating plugin manifest: " + gone + "\n\n✘ Found 1 error:\n\n  ❯ file: File not found: " + gone + "\n\n✘ Validation failed\n"; code != 1 || got != want {
		t.Errorf("gone: exit %d\n%s", code, got)
	}
}

// TestValidateHooksModule358: a plugin whose hooks.json names a hooks
// module, as Claude Code 2.1.358 reports it (live, capture
// cc-2.1.358/extensions-runtime, cases md1 and md2).
func TestValidateHooksModule358(t *testing.T) {
	root := t.TempDir()
	mk := func(name, file, code string) string {
		dir := filepath.Join(root, name)
		writeTestFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{ "name": "`+name+`", "version": "0.1.0", "description": "d" }`, 0o644)
		writeTestFile(t, filepath.Join(dir, "hooks", "hooks.json"), `{ "modules": ["./`+file+`"] }`, 0o644)
		writeTestFile(t, filepath.Join(dir, "hooks", file), code, 0o644)
		return dir
	}
	note := "About these checks:\n\n  ❯ hooks/hooks.json names a hooks module (a code file listed under `modules`). The plugin directory has rules of its own for such code, and these checks apply none of them, so passing here does not mean the directory accepts the plugin. The developer portal's own validation applies those rules.\n\n"

	dir := mk("modp", "register.js", "export function register(on) {\n  on('prompt.submit', ($, e, next) => next(e))\n}\n")
	got, code := run(t, root, "validate", dir)
	want := "Validating hooks: " + dir + "/hooks/hooks.json\n\n" +
		"  ❯ ./register.js hooks: prompt.submit\n  ❯ ./register.js gating hook without .catch: prompt.submit\n  ❯ ./register.js calls: nothing on $\n\n" +
		"Provides:\n\n  ❯ modules: hooks/register.js\n\n"
	if code != 0 || !strings.Contains(got, want) || !strings.Contains(got, note) {
		t.Errorf("modp: exit %d\n%s", code, got)
	}
	got, _ = run(t, root, "validate", "--json", dir)
	for _, w := range []string{`"gatingHooks": [
        {
          "module": "./register.js",
          "pattern": "prompt.submit",
          "hook": "prompt.submit",
          "hasCatch": false
        }
      ]`, `"modules": [
      {
        "path": "hooks/register.js"
      }
    ]`, `"./register.js calls: nothing on $"`} {
		if !strings.Contains(got, w) {
			t.Errorf("modp --json lacks %s\n%s", w, got)
		}
	}

	dir = mk("nohook", "register.js", "export function register(on) {\n}\n")
	got, code = run(t, root, "validate", dir)
	if want := "  ❯ ./register.js hooks: nothing\n  ❯ ./register.js calls: nothing on $\n\n"; code != 0 || !strings.Contains(got, want) {
		t.Errorf("nohook: exit %d\n%s", code, got)
	}

	for _, c := range []struct{ name, file, code, text string }{
		{"badmod", "register.js", "export function register(on) {\n  on(\"prompt.submit\", ($, e, next) => next(e)\n}\n", "Unexpected token (3:0)"},
		{"str", "register.js", "export function register(on) {\n  const a = \"unterminated\n}\n", "Unterminated string constant (2:12)"},
		{"tsmod", "register.ts", "export function register(on: any) {\n  let x: = 3\n}\n", "Unexpected = (line 2, column 10)"},
	} {
		dir := mk(c.name, c.file, c.code)
		got, code := run(t, root, "validate", dir)
		// The manifest's warnings first, then the module's error under
		// its hooks.json.
		want := "  ❯ author: No author information provided. Consider adding author details for plugin attribution\n\n" +
			"Validating hooks: " + dir + "/hooks/hooks.json\n\n✘ Found 1 error:\n\n" +
			"  ❯ modules../" + c.file + ": " + c.name + ": " + dir + "/hooks/" + c.file + " does not parse: " + c.text + "\n\n"
		if code != 1 || !strings.Contains(got, want) || !strings.Contains(got, note) || strings.Contains(got, "Provides:") {
			t.Errorf("%s: exit %d\n%s\nwant %s", c.name, code, got, want)
		}
	}
}
