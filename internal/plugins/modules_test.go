package plugins

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func samplesDir() string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "..", "..", "docs", "mods", "samples")
}

func TestModulesInFolderOfPlugins(t *testing.T) {
	dir := samplesDir()
	if IsPluginFolder(dir) {
		t.Fatal("samples/ is a folder of plugins")
	}
	list, _ := PluginDirPlugins(dir, "session")
	refs, probs := ModuleRefs(list, ModulePluginDir, true)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	byName := map[string]ModuleRef{}
	for _, r := range refs {
		byName[r.Name] = r
	}
	p, ok := byName["probe"]
	if !ok || p.ID != "probe@inline" || filepath.Base(p.Module) != "register.tsx" || !p.HotReload {
		t.Fatalf("probe: %+v (all %d)", p, len(refs))
	}
	if ModuleTier(p, []string{"probe"}, nil) != "prepend" || ModuleTier(p, nil, []string{"probe@inline"}) != "append" || ModuleTier(p, nil, nil) != "user" {
		t.Fatal("tiers")
	}
}

func TestHooksModuleRefusals(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755)
		_ = os.WriteFile(filepath.Join(root, rel), []byte(s), 0o644)
	}
	write(".claude-plugin/plugin.json", `{"name":"m"}`)
	for hooks, want := range map[string]string{
		`{"modules":["./a.ts","./b.ts"]}`: `hooks.json "modules" lists 2 paths; a plugin has one hooks module`,
		`{"modules":["../../x.ts"]}`:      `the hooks module "../../x.ts" is outside the plugin's folder`,
		`{"modules":["./a.py"]}`:          `the hooks module "./a.py" is not a code file (.ts .tsx .jsx .js .mjs .cjs .mts .cts)`,
		`{"modules":["./none.ts"]}`:       `the hooks module "./none.ts" does not exist`,
	} {
		write("hooks/hooks.json", hooks)
		p, err := Load(root, "session")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := HooksModule(p); err == nil || err.Error() != want {
			t.Errorf("%s: %v", hooks, err)
		}
	}
	write("hooks/hooks.json", `{"modules":["./a.ts"]}`)
	write("hooks/a.ts", `export function register() {}`)
	p, _ := Load(root, "session")
	if m, err := HooksModule(p); err != nil || m != filepath.Join(root, "hooks", "a.ts") {
		t.Fatal(m, err)
	}
	if len(p.Problems) > 0 {
		t.Fatalf("a modules key is no classic hooks problem: %v", p.Problems)
	}
	t.Setenv("SXH_PLUGIN_DIRS", root+string(os.PathListSeparator)+"~/x")
	if d := EnvPluginDirs(nil); len(d) != 2 || d[0] != root {
		t.Fatal(d)
	}
	if DevModsDir("/c", "s1") != "/c/dev-mods/s1" {
		t.Fatal(DevModsDir("/c", "s1"))
	}
}

func TestValidateModuleLines(t *testing.T) {
	r := Validate(filepath.Join(samplesDir(), "probe"))
	if !r.Valid || r.Module == nil || len(r.Module.Notes) != 9 || len(r.Warnings) != 1 || !strings.HasPrefix(r.Warnings[0], "author: ") {
		t.Fatalf("%+v %+v", r, r.Module)
	}
	if r.Module.Notes[2] != "./register.tsx gating hook without .catch: tool.run{tool=mcp__probe__echo}" {
		t.Fatal(r.Module.Notes[2])
	}
	bad := Validate(filepath.Join(samplesDir(), "broken-syntax"))
	if bad.Valid {
		t.Fatal("broken-syntax validated")
	}
}

func TestModuleOptions(t *testing.T) {
	root := t.TempDir()
	mp := filepath.Join(root, "plugin.json")
	_ = os.WriteFile(mp, []byte(`{"name":"m","userConfig":{"depth":{"type":"number","default":2,"min":1,"max":5},"token":{"type":"string","title":"Token","required":true},"flag":{"type":"boolean","title":"Flag"},"dir":{"type":"directory"}}}`), 0o644)
	p := &Plugin{Name: "m", Dir: root, ManifestPath: mp}
	if _, err := ModuleOptions(p, nil); err == nil || err.Error() != `options do not fit plugin.json userConfig: Token is required but not provided (settings.json pluginConfigs["m" or "m@inline"].options)` {
		t.Fatal(err)
	}
	o, err := ModuleOptions(p, map[string]any{"token": "x"})
	if err != nil || o["depth"] != 2.0 || o["token"] != "x" {
		t.Fatal(o, err)
	}
	// Claude Code 2.1.339's words, observed live (the field's title).
	for _, c := range []struct {
		v    map[string]any
		want string
	}{
		{map[string]any{"token": "x", "depth": 9.0}, "depth must be at most 5"},
		{map[string]any{"token": "x", "depth": 0.0}, "depth must be at least 1"},
		{map[string]any{"token": "x", "depth": "abc"}, "depth must be a number"},
		{map[string]any{"token": 5.0}, "Token must be a string"},
		{map[string]any{"token": "x", "flag": "yes"}, "Flag must be a boolean"},
		{map[string]any{"token": "x", "dir": 7.0}, "dir must be a path string"},
	} {
		_, err := ModuleOptions(p, c.v)
		want := "options do not fit plugin.json userConfig: " + c.want + ` (settings.json pluginConfigs["m" or "m@inline"].options)`
		if err == nil || err.Error() != want {
			t.Errorf("%v: %v, want %s", c.v, err, want)
		}
	}
}

// What marks a --plugin-dir as one plugin, as Claude Code 2.1.339 decides
// it live (docs/mods/live-captures.md §1.1).
func TestPluginFolderMarkers(t *testing.T) {
	cases := map[string]struct {
		files []string
		want  string
	}{
		"hooks":       {[]string{"hooks/hooks.json"}, "hooks"},
		"hooks file":  {[]string{"hooks"}, "hooks"},
		"skills":      {[]string{"skills/s/SKILL.md"}, "skills"},
		"commands":    {[]string{"commands/c.md"}, "commands"},
		"agents":      {[]string{"agents/a.md"}, "agents"},
		"output":      {[]string{"output-styles/o.md"}, "output-styles"},
		"monitors":    {[]string{"monitors/m.json"}, "monitors"},
		"themes":      {[]string{"themes/t.json"}, "themes"},
		"mcp":         {[]string{".mcp.json"}, ".mcp.json"},
		"lsp":         {[]string{".lsp.json"}, ".lsp.json"},
		"manifest":    {[]string{".claude-plugin/plugin.json"}, ".claude-plugin"},
		"other in cp": {[]string{".claude-plugin/other.json"}, ".claude-plugin"},
		"market only": {[]string{".claude-plugin/marketplace.json"}, ""},
		"market+plug": {[]string{".claude-plugin/marketplace.json", ".claude-plugin/plugin.json"}, ".claude-plugin"},
		"root json":   {[]string{"plugin.json"}, ""},
		"settings":    {[]string{"settings.json"}, ""},
		"bin":         {[]string{"bin/x"}, ""},
	}
	for name, c := range cases {
		dir := t.TempDir()
		for _, f := range c.files {
			p := filepath.Join(dir, f)
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if got := PluginFolderMarker(dir); got != c.want {
			t.Errorf("%s: marker %q, want %q", name, got, c.want)
		}
	}
}
