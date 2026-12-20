//go:build ekuma

package ekumaspike

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/hajimehoshi/ekuma"
)

// go test -tags ekuma -run '^$' -bench . -benchmem ./internal/jsrt/ekumaspike/

const loopSrc = `(() => { let s = 0; for (let i = 0; i < 1000000; i++) { s += i % 7 } return s })()`

// A host call per iteration, as mods and workflow scripts call the host.
const hostCallSrc = `(() => { let s = 0; for (let i = 0; i < 10000; i++) { s += add(i, 1) } return s })()`

// Objects, closures, strings and arrays: a mid-sized mixed workload.
const mixedSrc = `(() => {
  class P { constructor(x, y) { this.x = x; this.y = y } len() { return Math.hypot(this.x, this.y) } }
  const out = [];
  for (let i = 0; i < 20000; i++) out.push(new P(i, i + 1));
  const m = new Map();
  for (const p of out) m.set("k" + (p.x % 100), (m.get("k" + (p.x % 100)) || 0) + p.len());
  return [...m.keys()].sort().join(",").length + out.filter((p) => p.x % 3 === 0).map((p) => p.y).reduce((a, b) => a + b, 0);
})()`

const awaitSrc = `(async () => { let s = 0; for (let i = 0; i < 1000; i++) { s += await i } return s })()`

func jsonDoc() string {
	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{"id": i, "name": fmt.Sprintf("item-%d", i), "tags": []string{"a", "b", "c"},
			"nested": map[string]any{"ok": i%2 == 0, "score": float64(i) / 3, "text": strings.Repeat("x", 20)}}
	}
	b, _ := json.Marshal(map[string]any{"items": items, "total": len(items)})
	return string(b)
}

func globalsSrc(b *testing.B) string {
	src, err := os.ReadFile(filepath.Join("..", "globals.js"))
	if err != nil {
		b.Fatal(err)
	}
	return string(src)
}

// A JavaScript host object of no-op functions for globals.js.
const stubHost = `({ encode() { return new ArrayBuffer(0) }, decode() { return "" }, random(n) { return new ArrayBuffer(n) },
  digest() { return new ArrayBuffer(32) }, b64enc() { return "" }, b64dec() { return new ArrayBuffer(0) },
  parseURL() { return {} }, encodeQuery(s) { return s }, decodeQuery(s) { return s }, log() {} })`

func BenchmarkStartup(b *testing.B) {
	b.Run("goja", func(b *testing.B) {
		for b.Loop() {
			vm := goja.New()
			if _, err := vm.RunString("1 + 1"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ekuma", func(b *testing.B) {
		ctx := context.Background()
		for b.Loop() {
			vm := new(ekuma.VM)
			s, err := vm.ParseScript(ctx, "s.js", "1 + 1")
			if err != nil {
				b.Fatal(err)
			}
			if _, err := s.Evaluate(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// A fresh runtime with internal/jsrt/globals.js installed: what every
// mod, workflow child and REPL realm pays at start. The source is
// compiled once (jsrt.Program, ekuma.ParseUnboundScript).
func BenchmarkStartupGlobals(b *testing.B) {
	src := globalsSrc(b)
	b.Run("goja", func(b *testing.B) {
		prg := goja.MustCompile("globals.js", src, false)
		hostPrg := goja.MustCompile("host.js", stubHost, false)
		for b.Loop() {
			vm := goja.New()
			fv, err := vm.RunProgram(prg)
			if err != nil {
				b.Fatal(err)
			}
			h, _ := vm.RunProgram(hostPrg)
			fn, _ := goja.AssertFunction(fv)
			if _, err := fn(goja.Undefined(), h, vm.ToValue(map[string]any{"console": true, "noCodeGen": true})); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ekuma", func(b *testing.B) {
		ctx := context.Background()
		u, err := ekuma.ParseUnboundScript(ctx, "globals.js", src)
		if err != nil {
			b.Fatal(err)
		}
		hu, _ := ekuma.ParseUnboundScript(ctx, "host.js", stubHost)
		for b.Loop() {
			vm := new(ekuma.VM)
			fv, err := vm.BindScript(u).Evaluate(ctx)
			if err != nil {
				b.Fatal(err)
			}
			h, _ := vm.BindScript(hu).Evaluate(ctx)
			if _, err := fv.Invoke(ctx, h, map[string]any{"console": true, "noCodeGen": true}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func benchScript(b *testing.B, src string, setupGoja func(*goja.Runtime), setupEkuma func(*ekuma.VM)) {
	b.Run("goja", func(b *testing.B) {
		vm := goja.New()
		if setupGoja != nil {
			setupGoja(vm)
		}
		prg := goja.MustCompile("b.js", src, false)
		for b.Loop() {
			v, err := vm.RunProgram(prg)
			if err != nil {
				b.Fatal(err)
			}
			if p, ok := v.Export().(*goja.Promise); ok && p.State() != goja.PromiseStateFulfilled {
				b.Fatal("promise not fulfilled")
			}
		}
	})
	b.Run("ekuma", func(b *testing.B) {
		ctx := context.Background()
		vm := new(ekuma.VM)
		if setupEkuma != nil {
			setupEkuma(vm)
		}
		u, err := ekuma.ParseUnboundScript(ctx, "b.js", src)
		if err != nil {
			b.Fatal(err)
		}
		s := vm.BindScript(u)
		for b.Loop() {
			v, err := s.Evaluate(ctx)
			if err != nil {
				b.Fatal(err)
			}
			if v.IsPromise() {
				if st, _ := v.PromiseState(); st != ekuma.PromiseFulfilled {
					b.Fatal("promise not fulfilled")
				}
			}
		}
	})
}

func BenchmarkLoop(b *testing.B) { benchScript(b, loopSrc, nil, nil) }

func BenchmarkMixed(b *testing.B) { benchScript(b, mixedSrc, nil, nil) }

func BenchmarkAwait(b *testing.B) { benchScript(b, awaitSrc, nil, nil) }

func BenchmarkHostCall(b *testing.B) {
	benchScript(b, hostCallSrc, func(vm *goja.Runtime) {
		_ = vm.Set("add", func(c goja.FunctionCall) goja.Value {
			return vm.ToValue(c.Argument(0).ToInteger() + c.Argument(1).ToInteger())
		})
	}, func(vm *ekuma.VM) {
		_ = vm.Global().Set(context.Background(), "add", vm.FuncOf("add", func(_ context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
			return a[0].Int() + a[1].Int(), nil
		}))
	})
}

// JSON across the Go boundary, as jsrt.Parse and jsrt.Stringify do: a
// Go string parsed in the engine, then stringified back to Go.
func BenchmarkJSONRoundTrip(b *testing.B) {
	doc := jsonDoc()
	b.SetBytes(int64(len(doc)))
	b.Run("goja", func(b *testing.B) {
		vm := goja.New()
		j := vm.Get("JSON").ToObject(vm)
		parse, _ := goja.AssertFunction(j.Get("parse"))
		stringify, _ := goja.AssertFunction(j.Get("stringify"))
		for b.Loop() {
			v, err := parse(goja.Undefined(), vm.ToValue(doc))
			if err != nil {
				b.Fatal(err)
			}
			s, err := stringify(goja.Undefined(), v)
			if err != nil || len(s.String()) != len(doc) {
				b.Fatal(err, len(s.String()), len(doc))
			}
		}
	})
	b.Run("ekuma", func(b *testing.B) {
		ctx := context.Background()
		vm := new(ekuma.VM)
		j, _ := vm.Global().Get(ctx, "JSON")
		for b.Loop() {
			v, err := j.Call(ctx, "parse", doc)
			if err != nil {
				b.Fatal(err)
			}
			s, err := j.Call(ctx, "stringify", v)
			if err != nil || len(s.String()) != len(doc) {
				b.Fatal(err, len(s.String()), len(doc))
			}
		}
	})
}
