package plugins

import (
	"os"
	"path/filepath"
	"runtime"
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
	if !r.Valid || r.Module == nil || len(r.Module.Notes) != 9 || len(r.Warnings) != 0 {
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
	_ = os.WriteFile(mp, []byte(`{"name":"m","userConfig":{"depth":{"type":"number","default":2,"min":1,"max":5},"token":{"type":"string","required":true}}}`), 0o644)
	p := &Plugin{Name: "m", Dir: root, ManifestPath: mp}
	if _, err := ModuleOptions(p, nil); err == nil || err.Error() != "options do not fit plugin.json userConfig: token is required and has no value" {
		t.Fatal(err)
	}
	o, err := ModuleOptions(p, map[string]any{"token": "x"})
	if err != nil || o["depth"] != 2.0 || o["token"] != "x" {
		t.Fatal(o, err)
	}
	if _, err := ModuleOptions(p, map[string]any{"token": "x", "depth": 9.0}); err == nil {
		t.Fatal("range")
	}
}
