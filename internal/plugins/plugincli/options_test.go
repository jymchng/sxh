package plugincli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

func mcpbArchive(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// TestPluginOptionsCLI follows Claude Code 2.1.351 (captures
// cc-2.1.351/r2-plugopts/install-optp.txt, install-mbp.txt,
// configure-optp.txt, probe2.txt, uninstall-reinstall-optp.txt,
// marketplace-remove.txt): `plugin install --config` and `plugin
// configure` save options in the user settings' pluginConfigs and
// sensitive ones in the credential store's pluginSecrets; uninstall and
// marketplace remove delete them.
func TestPluginOptionsCLI(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("SXH_CONFIG_DIR", home)
	t.Setenv("HOME", root)
	t.Setenv("SXH_CREDENTIAL_STORE", "file")
	t.Setenv("CLAUDE_CODE_PLUGIN_MCPB_DIR", filepath.Join(root, "mcpb"))
	userFile := filepath.Join(home, "settings.json")
	t.Setenv(settings.EnvUserFile, userFile)
	mkt, proj := filepath.Join(root, "mkt"), filepath.Join(root, "proj")
	writeTestFile(t, filepath.Join(proj, ".keep"), "", 0o644)
	writeTestFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"),
		`{"name":"optm","owner":{"name":"x"},"plugins":[{"name":"optp","source":"./plugins/optp"},{"name":"mbp","source":"./plugins/mbp"},{"name":"plain","source":"./plugins/plain"}]}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "optp", ".claude-plugin", "plugin.json"), `{"name":"optp","version":"1.0.0","userConfig":{
  "api_token":{"type":"string","title":"API token","description":"The service token","sensitive":true,"required":true},
  "region":{"type":"string","title":"Region","description":"Service region","required":true},
  "level":{"type":"number","title":"Level","description":"A number","default":3,"min":1,"max":9},
  "verbose":{"type":"boolean","title":"Verbose","description":"Talk more"}}}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "plain", ".claude-plugin", "plugin.json"), `{"name":"plain","version":"1.0.0"}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "mbp", ".claude-plugin", "plugin.json"), `{"name":"mbp","version":"1.0.0","mcpServers":"./srv.mcpb"}`, 0o644)
	writeTestFile(t, filepath.Join(mkt, "plugins", "mbp", "srv.mcpb"), mcpbArchive(t, map[string]string{"manifest.json": `{"manifest_version":"0.2","name":"bunsrv","version":"1.0.0","author":{"name":"x"},
 "server":{"type":"python","entry_point":"srv.py","mcp_config":{"command":"python3","args":["${__dirname}/srv.py"],"env":{"GREETING":"${user_config.greeting}","SECRET":"${user_config.secret}"}}},
 "user_config":{"greeting":{"type":"string","title":"Greeting","required":true},"secret":{"type":"string","title":"Secret","sensitive":true,"required":true},"opt":{"type":"string","title":"Optional","default":"dflt"}}}`, "srv.py": ""}), 0o644)

	inPlace := " — it loads in place from " + filepath.Join(mkt, "plugins", "optp") + ", so edits there take effect at the next session start or /reload-plugins\n"
	already := "Installing plugin \"optp@optm\"...✔ Plugin \"optp@optm\" is already installed (scope: user)" + inPlace
	notApplied := "‼ Installed, but --config not applied: "
	steps := []struct {
		args  []string
		stdin string
		code  int
		want  string
	}{
		{[]string{"marketplace", "add", mkt}, "", 0, "Adding marketplace…✔ Successfully added marketplace: optm (declared in user settings)\n"},
		{[]string{"install", "optp@optm"}, "", 0, "Installing plugin \"optp@optm\"...✔ Successfully installed plugin: optp@optm (scope: user)\n4 userConfig options not yet set (2 required) — run /plugin configure optp@optm in sxh, or pass --config KEY=VALUE.\n"},
		{[]string{"install", "optp@optm", "--config", "bogus=1"}, "", 0, already + notApplied + "--config key \"bogus\" isn't declared in this plugin's userConfig. Known keys: api_token, region, level, verbose.\n"},
		{[]string{"install", "optp@optm", "--config", "level=abc"}, "", 0, already + notApplied + "--config level: \"abc\" is not a number\n"},
		{[]string{"install", "optp@optm", "--config", "level=12"}, "", 0, already + notApplied + "--config validation failed: Level must be at most 9\n"},
		{[]string{"install", "optp@optm", "--config", "verbose=maybe"}, "", 0, already + notApplied + "--config verbose: \"maybe\" is not a boolean (use true/false, 1/0, yes/no, on/off)\n"},
		{[]string{"install", "optp@optm", "--config", "noeq"}, "", 0, already + notApplied + "--config expects KEY=VALUE, got \"noeq\". Use --config key=value (repeatable).\n"},
		{[]string{"install", "optp@optm", "--config", "region="}, "", 0, already + notApplied + "--config region: value is empty. Omit the flag to leave \"region\" unset.\n"},
		{[]string{"install", "optp@optm", "--config", "region=us", "--config", "verbose=true"}, "", 0, already + "Configuration saved.\n2 userConfig options not yet set (1 required) — run /plugin configure optp@optm in sxh, or pass --config KEY=VALUE.\n"},
		{[]string{"install", "optp@optm", "--config", "api_token=sekret1"}, "", 0, already + "Configuration saved.\n1 userConfig option not yet set — run /plugin configure optp@optm in sxh, or pass --config KEY=VALUE.\n"},
		{[]string{"install", "optp@optm", "--config", "region=us", "--json"}, "", 0, `{"command":"install","outcome":"ok","plugin":"optp@optm","pluginId":"optp@optm","scope":"user","message":"Plugin \"optp@optm\" is already installed (scope: user) — it loads in place from ` + filepath.Join(mkt, "plugins", "optp") + `, so edits there take effect at the next session start or /reload-plugins\nConfiguration saved.","installedVersion":"1.0.0","availableVersion":"1.0.0","configApplied":true}` + "\n"},
		{[]string{"install", "plain@optm", "--config", "a=1"}, "", 0, "Installing plugin \"plain@optm\"...✔ Successfully installed plugin: plain@optm (scope: user)\n" + notApplied + "--config was given but plugin \"plain@optm\" declares no userConfig options.\n"},
		{[]string{"configure", "optp@optm"}, "", 0, "Options for optp (optp@optm):\n  > api_token — API token (required, sensitive, set)\n  > region — Region (required, set)\n  > level — Level (optional, not set)\n  > verbose — Verbose (optional, set)\n\nSet values with /plugin configure <plugin> in sxh, or pipe a JSON object to `sxh plugin configure <plugin> --values-stdin`.\n"},
		{[]string{"configure", "optp"}, "", 1, "No installed plugin has the id \"optp\". Use its full id (name@marketplace), as `sxh plugin list` shows it.\n"},
		{[]string{"configure", "plain@optm"}, "", 0, "plain (plain@optm) has no options to set.\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, `{"level":"5"}`, 0, "Configuration saved. Restart sxh to apply it.\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, `{}`, 0, "No configuration changes.\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, `{"level":5}`, 1, "The input on stdin isn't a JSON object of strings. Example: sxh plugin configure <plugin> --values-stdin < values.json\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, ``, 1, "The input on stdin isn't a JSON object of strings. Example: sxh plugin configure <plugin> --values-stdin < values.json\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, `{"zzz":"1"}`, 1, "Failed to save configuration: This plugin has no option \"zzz\". Known options: api_token, region, level, verbose.\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, `{"api_token":"sekret2","region":""}`, 1, "Failed to save configuration: Region is required but not provided\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, `{"verbose":"maybe"}`, 1, "Failed to save configuration: Verbose must be true or false (or 1/0, yes/no, on/off).\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, `{"level":"x"}`, 1, "Failed to save configuration: Level: It takes a number between 1 and 9.\n"},
		{[]string{"configure", "optp@optm", "--values-stdin"}, `{"region":"a\nb"}`, 1, "Failed to save configuration: Region must be a single line.\n"},
		{[]string{"install", "mbp@optm", "--config", "greeting=hi"}, "", 0, "Installing plugin \"mbp@optm\"...✔ Successfully installed plugin: mbp@optm (scope: user)\nConfiguration saved.\nMCP server \"bunsrv\" needs configuration before it can start: set bunsrv.secret with --config KEY=VALUE, or in sxh run /plugin, select \"mbp\" in the Installed tab, and choose Configure.\n"},
		{[]string{"install", "mbp@optm", "--config", "bunsrv.secret=s3", "--config", "bunsrv.nope=1"}, "", 0, "Installing plugin \"mbp@optm\"...✔ Plugin \"mbp@optm\" is already installed (scope: user) — it loads in place from " + filepath.Join(mkt, "plugins", "mbp") + ", so edits there take effect at the next session start or /reload-plugins\n" + notApplied + "--config key \"bunsrv.nope\" isn't declared in this plugin's userConfig or by its bundled MCP servers. Known keys: bunsrv.greeting, bunsrv.secret, bunsrv.opt.\n"},
		{[]string{"install", "mbp@optm", "--config", "bunsrv.secret=s3"}, "", 0, "Installing plugin \"mbp@optm\"...✔ Plugin \"mbp@optm\" is already installed (scope: user) — it loads in place from " + filepath.Join(mkt, "plugins", "mbp") + ", so edits there take effect at the next session start or /reload-plugins\nConfiguration saved.\n"},
		{[]string{"configure", "mbp@optm"}, "", 0, "mbp (mbp@optm) has no options to set.\n"},
	}
	for _, s := range steps {
		stdinIn = strings.NewReader(s.stdin)
		got, code := run(t, proj, s.args...)
		if os.Getenv("DBG") != "" {
			b, _ := os.ReadFile(userFile)
			t.Logf("%v\n%s", s.args, b)
		}
		if code != s.code || got != s.want {
			t.Fatalf("sxh plugin %s: exit %d\n%s\nwant exit %d\n%s", strings.Join(s.args, " "), code, got, s.code, s.want)
		}
	}
	stdinIn = os.Stdin

	// Claude Code 2.1.352 (D352-59; captures/cc-2.1.353/plugin-list-mcpb):
	// `plugin list --json` shows an MCPB server with its
	// ${user_config.*} placeholders, never the saved values.
	listed, code := run(t, proj, "list", "--json")
	var rows []struct {
		ID         string `json:"id"`
		MCPServers map[string]struct {
			Command   string            `json:"command"`
			Args      []string          `json:"args"`
			Env       map[string]string `json:"env"`
			Templated bool              `json:"pluginEndpointTemplated"`
		} `json:"mcpServers"`
		Namespace     string `json:"mcpServerNamespace"`
		HasUserConfig bool   `json:"hasUserConfig"`
	}
	if err := json.Unmarshal([]byte(listed), &rows); err != nil || code != 0 {
		t.Fatalf("list --json: %v\n%s", err, listed)
	}
	seen := 0
	for _, r := range rows {
		switch r.ID {
		case "mbp@optm":
			seen++
			srv := r.MCPServers["bunsrv"]
			if r.Namespace != "mbp" || !r.HasUserConfig || !srv.Templated || srv.Command != "python3" || len(srv.Args) != 1 ||
				!strings.HasSuffix(srv.Args[0], "/srv.py") || strings.Contains(srv.Args[0], "${__dirname}") ||
				srv.Env["GREETING"] != "${user_config.greeting}" || srv.Env["SECRET"] != "${user_config.secret}" {
				t.Fatalf("mbp row: %+v", r)
			}
		case "optp@optm":
			seen++
			if !r.HasUserConfig || r.MCPServers != nil {
				t.Fatalf("optp row: %+v", r)
			}
		}
	}
	if seen != 2 || strings.Contains(listed, `"hi"`) || strings.Contains(listed, "s3") || strings.Contains(listed, "sekret") {
		t.Fatalf("list --json shows saved values or lacks rows:\n%s", listed)
	}

	var user struct {
		PluginConfigs map[string]any `json:"pluginConfigs"`
	}
	b, _ := os.ReadFile(userFile)
	_ = json.Unmarshal(b, &user)
	got, _ := json.Marshal(user.PluginConfigs)
	if string(got) != `{"mbp@optm":{"mcpServers":{"bunsrv":{"greeting":"hi"}}},"optp@optm":{"options":{"level":5,"region":"us","verbose":true}}}` {
		t.Fatalf("pluginConfigs %s", got)
	}
	creds, _ := os.ReadFile(filepath.Join(home, "credentials.json"))
	if !strings.Contains(string(creds), `"pluginSecrets"`) || !strings.Contains(string(creds), `"optp@optm":{"api_token":"sekret1"}`) && !strings.Contains(string(creds), `"api_token": "sekret1"`) || !strings.Contains(string(creds), "mbp@optm/bunsrv") {
		t.Fatalf("credentials %s", creds)
	}
	if strings.Contains(string(b), "sekret1") || strings.Contains(string(b), "s3\"") {
		t.Fatalf("a secret in settings: %s", b)
	}
	// --json lists the schema in its order and hides secrets.
	out, code := run(t, proj, "configure", "optp@optm", "--json")
	var view map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &view) != nil {
		t.Fatalf("--json: %d %s", code, out)
	}
	if !strings.Contains(out, `"inputs": {
    "api_token": "",
    "region": "us",
    "level": "5",
    "verbose": "true"
  }`) || !strings.Contains(out, `"choices": {
    "verbose": [
      "true",
      "false"
    ]
  }`) || !strings.Contains(out, `"unconfigured": []`) {
		t.Fatalf("--json:\n%s", out)
	}
	// Uninstall deletes the options and secrets of the plugin.
	if out, code := run(t, proj, "uninstall", "optp@optm"); code != 0 {
		t.Fatal(out)
	}
	b, _ = os.ReadFile(userFile)
	creds, _ = os.ReadFile(filepath.Join(home, "credentials.json"))
	if strings.Contains(string(b), "optp@optm\":{") || strings.Contains(string(creds), "sekret1") {
		t.Fatalf("left after uninstall:\n%s\n%s", b, creds)
	}
	// Removing the marketplace deletes the rest.
	if out, code := run(t, proj, "marketplace", "remove", "optm"); code != 0 {
		t.Fatal(out)
	}
	b, _ = os.ReadFile(userFile)
	creds, _ = os.ReadFile(filepath.Join(home, "credentials.json"))
	if strings.Contains(string(b), "mbp@optm\"") || strings.Contains(string(creds), "s3") {
		t.Fatalf("left after marketplace remove:\n%s\n%s", b, creds)
	}
}
