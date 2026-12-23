package moejsspike

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoeForge/moejs"
	"github.com/dop251/goja"
)

// go test -run '^$' -bench . -benchmem .   (the programs of the ekuma study)

const loopSrc = `(() => { let s = 0; for (let i = 0; i < 1000000; i++) { s += i % 7 } return s })()`

const hostCallSrc = `(() => { let s = 0; for (let i = 0; i < 10000; i++) { s += add(i, 1) } return s })()`

const mixedSrc = `(() => {
  class P { constructor(x, y) { this.x = x; this.y = y } len() { return Math.hypot(this.x, this.y) } }
  const out = [];
  for (let i = 0; i < 20000; i++) out.push(new P(i, i + 1));
  const m = new Map();
  for (const p of out) m.set("k" + (p.x % 100), (m.get("k" + (p.x % 100)) || 0) + p.len());
  return [...m.keys()].sort().join(",").length + out.filter((p) => p.x % 3 === 0).map((p) => p.y).reduce((a, b) => a + b, 0);
})()`

const awaitSrc = `(async () => { let s = 0; for (let i = 0; i < 1000; i++) { s += await i } return s })()`

const stubHost = `({ encode() { return new ArrayBuffer(0) }, decode() { return "" }, random(n) { return new ArrayBuffer(n) },
  digest() { return new ArrayBuffer(32) }, b64enc() { return "" }, b64dec() { return new ArrayBuffer(0) },
  parseURL() { return {} }, encodeQuery(s) { return s }, decodeQuery(s) { return s }, log() {} })`

func jsonDoc() string {
	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{"id": i, "name": fmt.Sprintf("item-%d", i), "tags": []string{"a", "b", "c"},
			"nested": map[string]any{"ok": i%2 == 0, "score": float64(i) / 3, "text": strings.Repeat("x", 20)}}
	}
	b, _ := json.Marshal(map[string]any{"items": items, "total": len(items)})
	return string(b)
}

func compileGlobals(t testing.TB, src string) (g, h *moejs.Script) {
	g, err := moejs.CompileScript("globals.js", src)
	must(t, err)
	h, err = moejs.CompileScript("host.js", stubHost)
	must(t, err)
	return g, h
}

func startMoejs(t testing.TB, g, h *moejs.Script) *moejs.Runtime {
	rt := moejs.NewRuntime(moejs.Options{MutableIntrinsics: true})
	f, err := rt.RunScript(g)
	must(t, err)
	host, err := rt.RunScript(h)
	must(t, err)
	opts, err := rt.FromGo(map[string]any{"console": true, "noCodeGen": true})
	must(t, err)
	_, err = rt.CallFunction(f, moejs.Undefined(), host, opts)
	must(t, err)
	return rt
}

func startGoja(t testing.TB, g, h *goja.Program) *goja.Runtime {
	vm := goja.New()
	fv, err := vm.RunProgram(g)
	must(t, err)
	host, err := vm.RunProgram(h)
	must(t, err)
	fn, _ := goja.AssertFunction(fv)
	_, err = fn(goja.Undefined(), host, vm.ToValue(map[string]any{"console": true, "noCodeGen": true}))
	must(t, err)
	return vm
}

func BenchmarkStartup(b *testing.B) {
	b.Run("goja", func(b *testing.B) {
		for b.Loop() {
			_, err := goja.New().RunString("1 + 1")
			must(b, err)
		}
	})
	for name, o := range map[string]moejs.Options{"moejs": {MutableIntrinsics: true}, "moejs-shared": {}} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				s, err := moejs.CompileScript("s.js", "1 + 1")
				must(b, err)
				_, err = moejs.NewRuntime(o).RunScript(s)
				must(b, err)
			}
		})
	}
}

func BenchmarkStartupGlobals(b *testing.B) {
	raw, err := os.ReadFile(filepath.Join("..", "globals.js"))
	must(b, err)
	b.Run("goja", func(b *testing.B) {
		g, h := goja.MustCompile("globals.js", string(raw), false), goja.MustCompile("host.js", stubHost, false)
		for b.Loop() {
			startGoja(b, g, h)
		}
	})
	b.Run("moejs", func(b *testing.B) {
		g, h := compileGlobals(b, string(raw))
		for b.Loop() {
			startMoejs(b, g, h)
		}
	})
}

func benchScript(b *testing.B, src string) {
	b.Run("goja", func(b *testing.B) {
		vm := goja.New()
		_ = vm.Set("add", func(c goja.FunctionCall) goja.Value {
			return vm.ToValue(c.Argument(0).ToInteger() + c.Argument(1).ToInteger())
		})
		prg := goja.MustCompile("b.js", src, false)
		for b.Loop() {
			_, err := vm.RunProgram(prg)
			must(b, err)
		}
	})
	b.Run("moejs", func(b *testing.B) {
		rt := moejs.NewRuntime(moejs.Options{MutableIntrinsics: true})
		must(b, rt.SetGlobal("add", moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			return moejs.Number(a[0].AsNumber() + a[1].AsNumber()), nil
		})))
		s, err := moejs.CompileScript("b.js", src)
		must(b, err)
		for b.Loop() {
			_, err := rt.RunScript(s)
			must(b, err)
		}
	})
}

func BenchmarkLoop(b *testing.B)     { benchScript(b, loopSrc) }
func BenchmarkMixed(b *testing.B)    { benchScript(b, mixedSrc) }
func BenchmarkAwait(b *testing.B)    { benchScript(b, awaitSrc) }
func BenchmarkHostCall(b *testing.B) { benchScript(b, hostCallSrc) }

func BenchmarkJSONRoundTrip(b *testing.B) {
	doc := jsonDoc()
	b.Run("goja", func(b *testing.B) {
		vm := goja.New()
		j := vm.Get("JSON").ToObject(vm)
		parse, _ := goja.AssertFunction(j.Get("parse"))
		stringify, _ := goja.AssertFunction(j.Get("stringify"))
		for b.Loop() {
			v, err := parse(goja.Undefined(), vm.ToValue(doc))
			must(b, err)
			s, err := stringify(goja.Undefined(), v)
			if err != nil || len(s.String()) != len(doc) {
				b.Fatal(err)
			}
		}
	})
	b.Run("moejs", func(b *testing.B) {
		rt := moejs.NewRuntime(moejs.Options{MutableIntrinsics: true})
		for b.Loop() {
			v, err := rt.ParseJSONString(doc)
			must(b, err)
			s, err := rt.AppendJSON(nil, v)
			if err != nil || len(s) != len(doc) {
				b.Fatal(err)
			}
			rt.ReleaseCallData()
		}
	})
}
