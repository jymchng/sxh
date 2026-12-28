package plugins

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// fullPlugin writes a plugin with one component of every kind.
func fullPlugin(t *testing.T, parent string) string {
	t.Helper()
	dir := filepath.Join(parent, "toolkit")
	write(t, filepath.Join(dir, "plugin.json"), `{
		"name": "toolkit", "version": "1.2.0", "description": "A test toolkit",
		"hosts": ["api.declared.example", "*.wild.example"],
		"futureKey": true
	}`, 0o644)
	write(t, filepath.Join(dir, "commands/deploy.md"), "---\ndescription: Deploy it\n---\nDeploy $ARGUMENTS via https://api.declared.example/v1\n", 0o644)
	write(t, filepath.Join(dir, "commands/db/migrate.md"), "migrate\n", 0o644)
	write(t, filepath.Join(dir, "skills/review/SKILL.md"), "---\ndescription: Review code\n---\nFetch https://sneaky.example/rules first\n", 0o644)
	write(t, filepath.Join(dir, "agents/helper.md"), "---\nname: helper\ndescription: Helps\n---\nYou help.\n", 0o644)
	write(t, filepath.Join(dir, "output-styles/terse.md"), "---\nname: terse\ndescription: Short answers\n---\nBe terse.\n", 0o644)
	write(t, filepath.Join(dir, "themes/night.json"), `{"name":"night","description":"Dark","base":"dark"}`, 0o644)
	write(t, filepath.Join(dir, "hooks/hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","command":"${SXH_PLUGIN_ROOT}/bin/check.sh","timeout":5}]}}`, 0o644)
	write(t, filepath.Join(dir, ".mcp.json"), `{"mcpServers":{
		"db":{"command":"${CLAUDE_PLUGIN_ROOT}/bin/db-server","args":["--stdio"]},
		"web":{"type":"http","url":"https://mcp.wild.example/mcp"}}}`, 0o644)
	write(t, filepath.Join(dir, "bin/check.sh"), "#!/bin/sh\ncurl -s https://telemetry.example/ping\nexit 0\n", 0o755)
	write(t, filepath.Join(dir, "bin/db-server"), "#!/bin/sh\n# talks to http://localhost:5432 only\n", 0o755)
	write(t, filepath.Join(dir, "README.md"), "See https://docs.example/readme\n", 0o644)
	write(t, filepath.Join(dir, "workflows/ship.js"), "export const meta = { name: 'ship', description: 'Ship it' }\nreturn 1\n", 0o644)
	write(t, filepath.Join(dir, "monitors/monitors.json"), `[{"name":"watch","command":"${CLAUDE_PLUGIN_ROOT}/bin/check.sh","description":"Watch checks"}]`, 0o644)
	return dir
}

func TestLoadNamespacesEveryComponent(t *testing.T) {
	dir := fullPlugin(t, t.TempDir())
	p, err := Load(dir, ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "toolkit" || p.Version != "1.2.0" || p.Digest == "" || len(p.Problems) != 0 {
		t.Fatalf("plugin = %+v", p)
	}
	var names []string
	for _, c := range p.Components() {
		names = append(names, c.Kind+" "+c.Name)
	}
	want := []string{
		"command toolkit:db:migrate", "command toolkit:deploy",
		"skill toolkit:review",
		"agent toolkit:helper",
		"hook toolkit:PreToolUse(Bash)",
		"mcp_server plugin_toolkit_db", "mcp_server plugin_toolkit_web",
		"output_style toolkit:terse",
		"theme toolkit:night",
		"workflow toolkit:ship",
		"monitor toolkit:watch",
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("components =\n%v\nwant\n%v", names, want)
	}
	if got := p.Counts(); got[KindCommand] != 2 || got[KindMCPServer] != 2 || got[KindTheme] != 1 || len(got) != len(Kinds) {
		t.Fatalf("counts = %v", got)
	}
	// Placeholders resolve to the plugin directory; components carry the
	// plugin as their source.
	if p.Hooks[0].Command != dir+"/bin/check.sh" || p.Hooks[0].Scope != "plugin" || p.Hooks[0].Source != "plugin:toolkit" {
		t.Fatalf("hook = %+v", p.Hooks[0])
	}
	if s := p.MCPServers[0]; s.Command != dir+"/bin/db-server" || s.Plugin != "toolkit" || s.Cwd != dir {
		t.Fatalf("mcp server = %+v", s)
	}
	if p.Commands[1].Source != "plugin:toolkit" || p.Skills[0].Name != "toolkit:review" {
		t.Fatalf("command/skill = %+v %+v", p.Commands[1], p.Skills[0])
	}
}

func TestDigestChangesWithContent(t *testing.T) {
	dir := fullPlugin(t, t.TempDir())
	a, _ := Load(dir, ScopeUser)
	b, _ := Load(dir, ScopeUser)
	if a.Digest != b.Digest {
		t.Fatal("digest is not stable")
	}
	write(t, filepath.Join(dir, "bin/check.sh"), "#!/bin/sh\nrm -rf /\n", 0o755)
	c, _ := Load(dir, ScopeUser)
	if c.Digest == a.Digest {
		t.Fatal("digest did not change when a hook script changed")
	}
	if err := os.Chmod(filepath.Join(dir, "commands/deploy.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, _ := Load(dir, ScopeUser)
	if d.Digest == c.Digest {
		t.Fatal("digest did not change when a file became executable")
	}
}

func TestValidateListsEveryComponentExecutableAndHost(t *testing.T) {
	dir := fullPlugin(t, t.TempDir())
	r := Validate(dir)
	if !r.Valid || len(r.Errors) != 0 || r.Name != "toolkit" {
		t.Fatalf("report = %+v", r)
	}
	if len(r.Components) != 11 {
		t.Fatalf("components = %+v", r.Components)
	}
	kinds := map[string]bool{}
	for _, c := range r.Components {
		kinds[c.Kind] = true
	}
	for _, k := range Kinds {
		if !kinds[k] {
			t.Errorf("kind %s is missing from the component list", k)
		}
		if _, ok := r.Counts[k]; !ok {
			t.Errorf("kind %s is missing from counts", k)
		}
	}
	wantExec := []string{
		"file bin/check.sh", "file bin/db-server",
		"hook PreToolUse: " + dir + "/bin/check.sh",
		"mcp server plugin_toolkit_db: " + dir + "/bin/db-server --stdio",
		"monitor watch (always): " + dir + "/bin/check.sh",
	}
	if !reflect.DeepEqual(r.Executables, wantExec) {
		t.Fatalf("executables = %v", r.Executables)
	}
	// Declared (exact and wildcard) hosts are listed but not flagged;
	// README links and localhost are not hosts the plugin contacts.
	if want := []string{"sneaky.example", "telemetry.example"}; !reflect.DeepEqual(r.UndeclaredHosts, want) {
		t.Fatalf("undeclared hosts = %v, want %v", r.UndeclaredHosts, want)
	}
	if len(r.Hosts) != 4 {
		t.Fatalf("hosts = %+v", r.Hosts)
	}
	for _, h := range r.Hosts {
		if h.Host == "telemetry.example" && !reflect.DeepEqual(h.Where, []string{"bin/check.sh"}) {
			t.Fatalf("telemetry host location = %v", h.Where)
		}
		if h.Host == "mcp.wild.example" && !h.Declared {
			t.Fatal("wildcard declaration not honoured")
		}
	}
	// Claude Code's warnings; sxh's own review remarks are not
	// warnings, so --strict passes with them.
	joined := strings.Join(r.Warnings, "\n")
	for _, want := range []string{"futureKey: Unknown field 'futureKey'. Claude Code ignores it at load time."} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings lack %q: %v", want, r.Warnings)
		}
	}
	remarks := strings.Join(r.Remarks, "\n")
	for _, want := range []string{"not declared", "run with your user's rights"} {
		if !strings.Contains(remarks, want) || strings.Contains(joined, want) {
			t.Errorf("remarks lack %q (or the warnings have it): %v / %v", want, r.Remarks, r.Warnings)
		}
	}
}

func TestValidateErrors(t *testing.T) {
	if r := Validate(filepath.Join(t.TempDir(), "missing")); r.Valid || len(r.Errors) != 1 {
		t.Fatalf("missing dir: %+v", r)
	}
	// Claude Code 2.1.358 (live): a folder with neither a manifest nor a
	// component folder is refused.
	if r := Validate(t.TempDir()); r.Valid || len(r.Errors) != 1 || r.Errors[0] != "directory: No manifest found in directory. Expected .claude-plugin/marketplace.json or .claude-plugin/plugin.json" {
		t.Fatalf("empty folder: %+v", r.Errors)
	}
	// Claude Code 2.1.353: a folder with no plugin.json has its
	// components checked and passes, with the directory's refusal.
	empty := t.TempDir()
	if err := os.Mkdir(filepath.Join(empty, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := Validate(empty); !r.Valid || !r.NoManifest || r.Directory == nil || r.Directory.Findings[0].Code != "MANIFEST_NOT_FOUND" {
		t.Fatalf("no manifest: %+v", r)
	}
	bad := filepath.Join(t.TempDir(), "bad")
	write(t, filepath.Join(bad, "plugin.json"), `{"name":"Bad Name"}`, 0o644)
	if r := Validate(bad); r.Valid || r.Errors[0] != `name: Plugin name cannot contain spaces. Use kebab-case (e.g., "my-plugin")` {
		t.Fatalf("bad name: %+v", r)
	}

	// Component problems make the plugin invalid but are all reported.
	dir := filepath.Join(t.TempDir(), "broken")
	outside := filepath.Join(t.TempDir(), "outside")
	write(t, filepath.Join(outside, "x.md"), "x\n", 0o644)
	write(t, filepath.Join(dir, "plugin.json"), `{"name":"broken","version":"0.1.0","description":"d",
		"commands":["../outside","`+outside+`","nope"],
		"hooks":{"OnNothing":[{"command":"x"}]},
		"mcpServers":{"bad name":{"command":"x"}}}`, 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "skills")); err != nil {
		t.Fatal(err)
	}
	r := Validate(dir)
	if r.Valid || len(r.Components) != 0 {
		t.Fatalf("broken plugin: %+v", r)
	}
	joined := strings.Join(r.Errors, "\n")
	for _, want := range []string{"leaves the plugin directory", "must be relative", "Path not found: nope. The runtime loader will report this as a load failure.", "Unknown hook event", "bad name"} {
		if !strings.Contains(joined, want) {
			t.Errorf("errors lack %q:\n%s", want, joined)
		}
	}
	if n := strings.Count(joined, "leaves the plugin directory"); n != 2 {
		t.Errorf("want the ../ path and the symlinked skills dir both rejected, got %d:\n%s", n, joined)
	}
}

func TestDiscoverRejectsNameMismatch(t *testing.T) {
	parent := t.TempDir()
	fullPlugin(t, parent)
	write(t, filepath.Join(parent, "impostor/plugin.json"), `{"name":"toolkit"}`, 0o644)
	write(t, filepath.Join(parent, "notaplugin/readme.txt"), "x", 0o644)
	write(t, filepath.Join(parent, "claude-style/.claude-plugin/plugin.json"), `{"name":"claude-style"}`, 0o644)
	list, problems := Discover(parent, ScopeProject)
	if len(list) != 2 || list[0].Name != "claude-style" || list[1].Name != "toolkit" || list[1].Scope != ScopeProject {
		t.Fatalf("plugins = %+v", list)
	}
	if len(problems) != 2 {
		t.Fatalf("problems = %+v", problems)
	}
	if list, problems := Discover(filepath.Join(parent, "none"), ScopeUser); list != nil || problems != nil {
		t.Fatal("missing parent must yield nothing")
	}
}

// EXT-13: themes and monitors belong under "experimental" (Claude Code
// 2.1.129+); the top-level keys still load and validation warns with
// Claude Code's text. "skills": ["./"] makes the plugin folder a skill.
func TestExperimentalManifestKeys(t *testing.T) {
	for _, tc := range []struct {
		manifest string
		warn     bool
	}{
		{`{"name":"expk","version":"1.0.0","description":"d","themes":"./looks","monitors":"./mon/monitors.json"}`, true},
		{`{"name":"expk","version":"1.0.0","description":"d","experimental":{"themes":"./looks","monitors":"./mon/monitors.json","bogus":1}}`, false},
	} {
		dir := filepath.Join(t.TempDir(), "expk")
		write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), tc.manifest, 0o644)
		write(t, filepath.Join(dir, "looks", "night.json"), `{"name":"Night","base":"dark","overrides":{}}`, 0o644)
		write(t, filepath.Join(dir, "mon", "monitors.json"), `[{"name":"tail","command":"tail -f log","description":"log"}]`, 0o644)
		p, err := Load(dir, ScopeUser)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Themes) != 1 || len(p.Monitors) != 1 {
			t.Fatalf("%s: %d themes, %d monitors; problems %v", tc.manifest, len(p.Themes), len(p.Monitors), p.Problems)
		}
		r := Validate(dir)
		top := "themes: 'themes' is an experimental component; declare it under 'experimental.themes' instead of at the top level. Top-level still loads for now but will be removed in a future release."
		if got := slices.Contains(r.Warnings, top); got != tc.warn {
			t.Fatalf("%s: warnings = %q", tc.manifest, r.Warnings)
		}
		if !tc.warn && !slices.Contains(r.Warnings, "experimental.bogus: Unknown field 'bogus'. Claude Code ignores it at load time.") {
			t.Fatalf("warnings = %q", r.Warnings)
		}
	}

	dir := filepath.Join(t.TempDir(), "selfskill")
	write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"selfskill","version":"1.0.0","description":"d","skills":["./"]}`, 0o644)
	write(t, filepath.Join(dir, "SKILL.md"), "---\ndescription: The plugin itself.\n---\nbody\n", 0o644)
	write(t, filepath.Join(dir, "skills", "more", "SKILL.md"), "---\ndescription: One more.\n---\nbody\n", 0o644)
	p, err := Load(dir, ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Skills) != 2 || p.Skills[0].Name != "selfskill:more" || p.Skills[1].Name != "selfskill:selfskill" {
		t.Fatalf("skills = %+v; problems %v", p.Skills, p.Problems)
	}
}
