package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// wasmEngine is a small module:
//
//	(import "env" "add1" (func (param i32) (result i32)))
//	(memory (export "mem") 1) (data (i32.const 0) "hi")
//	(global (export "g") (mut i32) (i32.const 7))
//	(func (export "run") (param i32) (result i32) (i32.mul (call 0 (local.get 0)) (i32.const 2)))
//	(func (export "trap") unreachable)
//	(@custom "note" "abc")
var wasmEngine = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
	0x01, 0x09, 0x02, 0x60, 0x01, 0x7f, 0x01, 0x7f, 0x60, 0x00, 0x00,
	0x02, 0x0c, 0x01, 0x03, 'e', 'n', 'v', 0x04, 'a', 'd', 'd', '1', 0x00, 0x00,
	0x03, 0x03, 0x02, 0x00, 0x01,
	0x05, 0x03, 0x01, 0x00, 0x01,
	0x06, 0x06, 0x01, 0x7f, 0x01, 0x41, 0x07, 0x0b,
	0x07, 0x18, 0x04, 0x03, 'r', 'u', 'n', 0x00, 0x01, 0x04, 't', 'r', 'a', 'p', 0x00, 0x02, 0x03, 'm', 'e', 'm', 0x02, 0x00, 0x01, 'g', 0x03, 0x00,
	0x0a, 0x0f, 0x02, 0x09, 0x00, 0x20, 0x00, 0x10, 0x00, 0x41, 0x02, 0x6c, 0x0b, 0x03, 0x00, 0x00, 0x0b,
	0x0b, 0x08, 0x01, 0x00, 0x41, 0x00, 0x0b, 0x02, 'h', 'i',
	0x00, 0x08, 0x04, 'n', 'o', 't', 'e', 'a', 'b', 'c',
}

// wasmSharedBin declares (memory 1 1 shared).
var wasmSharedBin = []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, 0x05, 0x04, 0x01, 0x03, 0x01, 0x01}

func jsBytes(b []byte) string {
	parts := make([]string, len(b))
	for i, c := range b {
		parts[i] = fmt.Sprint(c)
	}
	return "new Uint8Array([" + strings.Join(parts, ",") + "])"
}

func wasmModSource() string {
	return `
const ENGINE = ` + jsBytes(wasmEngine) + `
const SHARED = ` + jsBytes(wasmSharedBin) + `
export const register = (on) => {
  on('tool.call', { tool: 'W' }, async ($, e) => {
    const out = {}
    const fails = async (k, f) => { try { await f(); out[k] = 'no error' } catch (err) { out[k] = err.name + ': ' + err.message } }
    const mod = await $.wasm.compile('./engine.wasm')
    out.isModule = mod instanceof WebAssembly.Module
    out.exports = WebAssembly.Module.exports(mod)
    out.imports = WebAssembly.Module.imports(mod)
    out.note = WebAssembly.Module.customSections(mod, 'note').map((b) => String.fromCharCode(...new Uint8Array(b)))
    const inst = await WebAssembly.instantiate(mod, { env: { add1: (x) => x + 1 } })
    const x = inst.exports
    out.run = x.run(4)
    out.mem = String.fromCharCode(...new Uint8Array(x.mem.buffer, 0, 2))
    out.pages = x.mem.buffer.byteLength / 65536
    out.grow = [x.mem.grow(1), x.mem.buffer.byteLength / 65536]
    out.g = x.g.value
    x.g.value = 9
    out.g2 = x.g.value
    await fails('trap', () => x.trap())
    out.trapIs = (() => { try { x.trap() } catch (err) { return err instanceof WebAssembly.RuntimeError } })()
    const thrower = new WebAssembly.Instance(mod, { env: { add1: () => { throw new RangeError('from the import') } } })
    await fails('importThrew', () => thrower.exports.run(1))
    // From bytes, in the same mod.
    const mod2 = await $.wasm.compile(ENGINE)
    const inst2 = await WebAssembly.instantiate(mod2, { env: { add1: (x) => x + 10 } })
    out.run2 = inst2.exports.run(1)
    out.own = inst2.exports.g.value
    // JavaScript Promise Integration.
    const slow = await WebAssembly.instantiate(mod, { env: { add1: new WebAssembly.Suspending(async (x) => { await Promise.resolve(); await Promise.resolve(); return x + 100 }) } })
    out.promised = await WebAssembly.promising(slow.exports.run)(1)
    await fails('suspendedSync', () => slow.exports.run(1))
    // No other way to compile.
    await fails('ctor', () => new WebAssembly.Module(ENGINE))
    await fails('compile', () => WebAssembly.compile(ENGINE))
    await fails('instantiate', () => WebAssembly.instantiate(ENGINE, {}))
    await fails('shared', () => $.wasm.compile(SHARED))
    await fails('garbage', () => $.wasm.compile(new Uint8Array([1, 2, 3])))
    await fails('notBytes', () => $.wasm.compile(42))
    await fails('link', () => WebAssembly.instantiate(mod, { env: {} }))
    await fails('sharedMemory', () => new WebAssembly.Memory({ initial: 1, maximum: 1, shared: true }))
    out.validate = [WebAssembly.validate(ENGINE), WebAssembly.validate(new Uint8Array([0]))]
    out.memory = new WebAssembly.Memory({ initial: 2 }).buffer.byteLength
    out.tag = Object.prototype.toString.call(WebAssembly)
    return { result: JSON.stringify(out) }
  })
}
`
}

// $.wasm.compile and the WebAssembly global of a hooks module (22:57).
func TestWasmCompile(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	dir := t.TempDir()
	spec := writeMod(t, dir, "w", "register.ts", wasmModSource())
	if err := os.WriteFile(filepath.Join(spec.Root, "hooks", "engine.wasm"), wasmEngine, 0o644); err != nil {
		t.Fatal(err)
	}
	// A mod above sees wasm.compile, with the plugin's own path pinned.
	watcher := writeMod(t, dir, "seer", "register.ts", `
let seen = []
export const register = (on) => {
  on('wasm.compile', async ($, e, next) => {
    seen.push((e.path ?? 'bytes') + ':' + (typeof e.base64) + ':' + next.origin?.plugin)
    const r = await next({ ...e, path: 'elsewhere.wasm' })
    seen.push('answer:' + Object.keys(r).join(','))
    return r
  })
  on('tool.call', { tool: 'Seen' }, async () => ({ result: JSON.stringify({ seen, wa: typeof WebAssembly }) }))
}`)
	watcher.Tier = TierPrepend
	load(t, h, watcher, spec)
	if err := h.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	r, err := h.Dispatch(context.Background(), Event{Name: "tool.call", Input: map[string]any{"tool": "W"}, Core: toolCore(new([]Value))})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(jsrt.StringField(r, "result")), &out); err != nil {
		t.Fatalf("result %v: %v\nnotices: %s\n%s", r, err, s.all(), s.debug())
	}
	refusal := func(name string) string {
		return "CompileError: " + name + " does not compile here: await $.wasm.compile(source) answers the module"
	}
	want := map[string]string{
		"isModule":      `true`,
		"exports":       `[{"kind":"function","name":"run"},{"kind":"function","name":"trap"},{"kind":"memory","name":"mem"},{"kind":"global","name":"g"}]`,
		"imports":       `[{"kind":"function","module":"env","name":"add1"}]`,
		"note":          `["abc"]`,
		"run":           `10`,
		"mem":           `"hi"`,
		"pages":         `1`,
		"grow":          `[1,2]`,
		"g":             `7`,
		"g2":            `9`,
		"trapIs":        `true`,
		"importThrew":   `"RangeError: from the import"`,
		"run2":          `22`,
		"own":           `7`,
		"promised":      `202`,
		"suspendedSync": `"SuspendError: a WebAssembly.Suspending import returned a promise outside a WebAssembly.promising export"`,
		"ctor":          `"` + refusal("new WebAssembly.Module") + `"`,
		"compile":       `"` + refusal("WebAssembly.compile") + `"`,
		"instantiate":   `"` + refusal("WebAssembly.instantiate over anything but a module") + `"`,
		"shared":        `"CompileError: the module declares a shared memory, which no hooks module may hold"`,
		"notBytes":      `"TypeError: $.wasm.compile takes a literal path, or bytes as an ArrayBuffer or a view of one"`,
		"sharedMemory":  `"TypeError: WebAssembly.Memory is never shared in a hooks module"`,
		"validate":      `[true,false]`,
		"memory":        `131072`,
		"tag":           `"[object WebAssembly]"`,
	}
	for k, w := range want {
		got, _ := json.Marshal(out[k])
		if string(got) != w {
			t.Errorf("%s = %s, want %s", k, got, w)
		}
	}
	for k, prefix := range map[string]string{"trap": "RuntimeError: ", "garbage": "CompileError: WebAssembly.Module(): ", "link": "LinkError: WebAssembly.Instance(): Import #0 \"env\" \"add1\": function import requires a callable"} {
		if got, _ := out[k].(string); !strings.HasPrefix(got, prefix) {
			t.Errorf("%s = %q, want prefix %q", k, got, prefix)
		}
	}

	r, err = h.Dispatch(context.Background(), Event{Name: "tool.call", Input: map[string]any{"tool": "Seen"}, Core: toolCore(new([]Value))})
	if err != nil {
		t.Fatal(err)
	}
	var seen struct {
		Seen []string
		WA   string
	}
	_ = json.Unmarshal([]byte(jsrt.StringField(r, "result")), &seen)
	// A module that does not call $.wasm.compile has no WebAssembly.
	if seen.WA != "undefined" {
		t.Errorf("typeof WebAssembly in a module that compiles nothing = %q", seen.WA)
	}
	if len(seen.Seen) < 4 || seen.Seen[0] != "hooks/engine.wasm:string:w" || seen.Seen[1] != "answer:value" || seen.Seen[2] != "bytes:string:w" {
		t.Errorf("the hook above saw %v", seen.Seen)
	}
}

// A path is a literal of the module's own, relative and ending in .wasm:
// the scan refuses anything else at load.
func TestWasmCompilePathRules(t *testing.T) {
	for src, want := range map[string]string{
		`$.wasm.compile('engine.wasm')`:      `$.wasm.compile's path "engine.wasm" is not relative: spell it from this file ("./engine.wasm")`,
		`$.wasm.compile('./engine.bin')`:     `$.wasm.compile's path "./engine.bin" does not end in .wasm`,
		"$.wasm.compile(`./${e.tool}.wasm`)": `$.wasm.compile takes a string literal naming a .wasm file of the plugin's own, so the files a module compiles can be listed, or bytes`,
	} {
		s := &sink{}
		h := newHost(t, s)
		spec := writeMod(t, t.TempDir(), "w", "register.ts", `export const register = (on) => { on('tool.call', async ($, e, next) => { await `+src+`; return next(e) }) }`)
		fails := h.Load(context.Background(), []ModSpec{spec})
		if len(fails) != 1 || !strings.Contains(fails[0].Error(), want) {
			t.Errorf("%s: load = %v, want %q", src, fails, want)
		}
	}
	// A file the plugin does not hold fails the call, not the load.
	s := &sink{}
	h := newHost(t, s)
	spec := writeMod(t, t.TempDir(), "w", "register.ts", `export const register = (on) => {
  on('tool.call', async ($, e) => { try { await $.wasm.compile('./gone.wasm') } catch (err) { return { result: err.message } } })
}`)
	load(t, h, spec)
	r, err := h.Dispatch(context.Background(), Event{Name: "tool.call", Input: map[string]any{"tool": "W"}, Core: toolCore(new([]Value))})
	if err != nil || jsrt.StringField(r, "result") != "w: $.wasm.compile: hooks/gone.wasm: the plugin holds no such file" {
		t.Errorf("missing file: %v %v", r, err)
	}
}
