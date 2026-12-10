package modjs

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

func examplesDir(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "bundledskills", "skills", "plugin-authoring", "files")
}

// plugin lays one skill example out as a mod's hooks module.
func plugin(t *testing.T, example string) string {
	t.Helper()
	src := examplesDir(t)
	root := t.TempDir()
	hooks := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(src, "examples", example))
	if err != nil {
		t.Fatal(err)
	}
	name := "register" + filepath.Ext(example)
	if err := os.WriteFile(filepath.Join(hooks, name), b, 0o644); err != nil {
		t.Fatal(err)
	}
	mc, _ := os.ReadFile(filepath.Join(src, "make-colors.js"))
	_ = os.WriteFile(filepath.Join(hooks, "make-colors.js"), mc, 0o644)
	return root
}

func runBundle(t *testing.T, b *Bundle) *goja.Object {
	t.Helper()
	vm := goja.New()
	vm.Set("__claudeCode", map[string]any{"atom": func(ref, init goja.Value) goja.Value { return ref }})
	v, err := vm.RunString(b.Code)
	if err != nil {
		t.Fatal(err)
	}
	p := v.Export().(*goja.Promise)
	if p.State() != goja.PromiseStateFulfilled {
		t.Fatalf("module: %v %v", p.State(), p.Result())
	}
	return p.Result().ToObject(vm)
}

func TestExamplesBundle(t *testing.T) {
	for _, ex := range []string{"band.tsx", "look.ts", "menu.tsx", "pane.tsx", "tool-call.ts"} {
		t.Run(ex, func(t *testing.T) {
			root := plugin(t, ex)
			b, err := Build(Options{Root: root, Entry: "hooks/register" + filepath.Ext(ex)})
			if err != nil {
				t.Fatal(err)
			}
			exp := runBundle(t, b)
			if _, ok := goja.AssertFunction(exp.Get("register")); !ok {
				t.Fatalf("no register in %v", exp.Keys())
			}
			if ex == "look.ts" && len(b.Files) != 2 {
				t.Fatalf("files = %v", b.Files)
			}
		})
	}
}

func TestBuildRefusals(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("hooks/dyn.ts", `export function register(on) { import("./x.js") }`)
	write("hooks/x.js", `export const x = 1`)
	write("hooks/bare.ts", `import x from "lodash"; export function register(on) { return x }`)
	write("hooks/out.ts", `import { y } from "../../y.js"; export function register(on) { return y }`)
	write("hooks/broken.ts", `export function register(on) { on("x", (`)
	write("hooks/tla.ts", `const v = await Promise.resolve(2); export function register(on) { return v }`)
	cases := map[string]string{
		"hooks/dyn.ts":    "a dynamic import()",
		"hooks/bare.ts":   `"lodash": a hooks module imports only`,
		"hooks/out.ts":    "resolves outside the plugin's folder",
		"hooks/broken.ts": "hooks/broken.ts does not parse: ",
	}
	for entry, want := range cases {
		_, err := Build(Options{Root: root, Entry: entry})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", entry, err, want)
		}
	}
	if b, err := Build(Options{Root: root, Entry: "hooks/tla.ts"}); err != nil {
		t.Fatal(err)
	} else {
		vm := goja.New()
		v, err := vm.RunString(b.Code)
		if err != nil {
			t.Fatal(err)
		}
		p := v.Export().(*goja.Promise)
		// The await settles on the microtask queue, which RunString drains.
		if p.State() != goja.PromiseStateFulfilled {
			t.Fatal(p.State(), p.Result())
		}
	}
}

func TestSourceMapLines(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "hooks"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "hooks", "register.ts"), []byte("type T = string\n\nexport function register(on: T) {\n  throw new Error('boom')\n}\n"), 0o644)
	b, err := Build(Options{Root: root, Entry: "hooks/register.ts"})
	if err != nil {
		t.Fatal(err)
	}
	exp := runBundle(t, b)
	f, _ := goja.AssertFunction(exp.Get("register"))
	_, err = f(goja.Undefined())
	if err == nil || !strings.Contains(err.Error(), "register.ts:4") {
		t.Fatalf("stack does not name the source line: %v", err)
	}
}
