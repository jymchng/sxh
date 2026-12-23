package moejsspike

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
	"github.com/MoeForge/moejs/syntax"
	"github.com/dop251/goja"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A real workflow script: the body in an async arrow, agent() settled
// from another goroutine through the loop.
func TestWorkflowScript(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "workflow", "testdata", "count-readme-lines.js"))
	must(t, err)
	body := strings.Replace(string(src), "export const meta", "const meta", 1)
	e := New()
	var phases []string
	agents := 0
	must(t, e.RT.SetGlobal("phase", moejs.NativeFunc(func(r *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		phases = append(phases, moejs.Arg(a, 0).String())
		return moejs.Undefined(), nil
	})))
	must(t, e.RT.SetGlobal("agent", moejs.NativeFunc(func(r *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		agents++
		n := 40 + agents
		p, resolve, _ := e.RT.NewPromise()
		go func() {
			time.Sleep(time.Millisecond)
			e.Post(func() error {
				v, err := e.RT.FromGo(map[string]any{"lines": n})
				if err != nil {
					return err
				}
				return resolve(v)
			})
		}()
		return p, nil
	})))
	_, err = e.Run("parallel.js", `globalThis.parallel = (fns) => Promise.all(fns.map((f) => f()))`, time.Second)
	must(t, err)
	p, err := e.Run("workflow.js", "(async () => {'use strict';\n"+body+"\n})()", time.Second)
	must(t, err)
	st, v, err := e.Await(p, time.Second)
	must(t, err)
	out, err := e.RT.AppendJSON(nil, v)
	must(t, err)
	if st != engine.PromiseFulfilled || string(out) != `{"sum":83}` || agents != 2 || strings.Join(phases, ",") != "Count" {
		t.Fatalf("%v %s agents %d phases %v", st, out, agents, phases)
	}
}

// The condition that blocked ekuma (OWN-093): after a timeout, and after
// a memory stop, the realm and what the script defined must survive.
func TestRealmSurvivesAStop(t *testing.T) {
	e := NewWith(moejs.Options{MutableIntrinsics: true, MemoryLimit: 32 << 20})
	_, err := e.Run("def.js", `var kept = { n: 41 }; let lex = 1; function inc() { return ++kept.n }`, time.Second)
	must(t, err)
	_, err = e.Run("spin.js", `kept.n = 41; for (;;) {}`, 50*time.Millisecond)
	if !errors.Is(err, ErrSyncTimeout) {
		t.Fatalf("timeout: %v", err)
	}
	if v, err := e.Run("after.js", `inc() + lex`, time.Second); err != nil || v.AsNumber() != 43 {
		t.Fatalf("after a timeout: %v %v", v, err)
	}
	_, err = e.Run("hog.js", `globalThis.hog = []; for (;;) hog.push(new Array(1000).fill(1.5))`, 20*time.Second)
	if !errors.Is(err, moejs.ErrMemoryLimit) {
		t.Fatalf("memory: %v", err)
	}
	e.RT.ResetAllocation()
	if v, err := e.Run("after2.js", `hog = null; inc() + lex`, time.Second); err != nil || v.AsNumber() != 44 {
		t.Fatalf("after a memory stop: %v %v", v, err)
	}
}

// A catch or finally block cannot swallow the stop.
func TestStopIsUncatchable(t *testing.T) {
	e := New()
	_, err := e.Run("catch.js", `for (;;) { try { for (;;) {} } catch {} finally { continue } }`, 50*time.Millisecond)
	if !errors.Is(err, ErrSyncTimeout) {
		t.Fatal(err)
	}
}

// A long native call must notice the interrupt as well.
func TestStopInsideNatives(t *testing.T) {
	for name, src := range map[string]string{
		"sort":    `const a = Array.from({length: 2e6}, (_, i) => (i * 7919) % 1000003); for (;;) a.slice().sort((x, y) => x - y)`,
		"replace": `let s = "ab".repeat(1e6); for (;;) s.replaceAll("a", "b")`,
	} {
		run := func(engine string, f func() error) {
			start := time.Now()
			err := f()
			t.Logf("%s, %s: %v after %v", name, engine, firstLine(err), time.Since(start).Round(time.Millisecond))
		}
		run("moejs", func() error { _, err := New().Run("n.js", src, 100*time.Millisecond); return err })
		run("goja", func() error {
			vm := goja.New()
			time.AfterFunc(100*time.Millisecond, func() { vm.Interrupt("timeout") })
			done := make(chan error, 1)
			go func() { _, err := vm.RunString(src); done <- err }()
			select {
			case err := <-done:
				return err
			case <-time.After(5 * time.Second):
				return errors.New("still running (goroutine leaked)")
			}
		})
	}
}

func firstLine(err error) string {
	if err == nil {
		return "no error"
	}
	return strings.SplitN(err.Error(), "\n", 2)[0]
}

// Which hook does the code after an await belong to? goja tells the host
// (SetAsyncContextTracker); internal/workflow and internal/mods/host
// need it. moejs has no such hook: the frame is lost at the first await.
func TestAsyncContextIsMissing(t *testing.T) {
	e := New()
	cur := ""
	must(t, e.RT.SetGlobal("who", moejs.NativeFunc(func(*moejs.Realm, moejs.Value, []moejs.Value) (moejs.Value, error) {
		return moejs.String(cur), nil
	})))
	var release []func(moejs.Value) error
	must(t, e.RT.SetGlobal("host", moejs.NativeFunc(func(*moejs.Realm, moejs.Value, []moejs.Value) (moejs.Value, error) {
		p, res, _ := e.RT.NewPromise()
		release = append(release, res)
		return p, nil
	})))
	fn, err := e.Run("hook.js", `(async () => { const a = who(); await host(); return a + ">" + who() })`, time.Second)
	must(t, err)
	var ps []moejs.Value
	for _, f := range []string{"A", "B"} {
		cur = f
		p, err := e.RT.CallFunction(fn, moejs.Undefined())
		must(t, err)
		ps, cur = append(ps, p), ""
	}
	must(t, release[1](moejs.Undefined()))
	must(t, release[0](moejs.Undefined()))
	for i, want := range []string{"A>", "B>"} {
		_, v, _ := moejs.PromiseResult(ps[i])
		if v.String() != want {
			t.Fatalf("moejs has gained an async context (%q): the study is out of date", v.String())
		}
	}
}

var errSentinel = errors.New("sentinel from Go")

func TestExceptions(t *testing.T) {
	e := New()
	must(t, e.RT.SetGlobal("fail", moejs.NativeFunc(func(*moejs.Realm, moejs.Value, []moejs.Value) (moejs.Value, error) {
		return moejs.Undefined(), fmt.Errorf("wrapped: %w", errSentinel)
	})))
	_, err := e.Run("exc.js", `function inner(x) {
  if (x > 2) throw new RangeError("too big: " + x);
  return inner(x + 1);
}
function outer() { return inner(0); }
outer();`, time.Second)
	var ex *moejs.Exception
	if !errors.As(err, &ex) {
		t.Fatal(err)
	}
	txt := e.ErrorText(ex.Value)
	t.Logf("ErrorText:\n%s", txt)
	if !strings.HasPrefix(txt, "RangeError: too big: 3\n") || !strings.Contains(txt, "at inner (exc.js:2:") || !strings.Contains(txt, "at outer (exc.js:5:") {
		t.Fatalf("stack %q", txt)
	}
	if _, err = e.Run("go.js", `fail()`, time.Second); !errors.Is(err, errSentinel) {
		t.Fatalf("the Go error is lost: %v", err)
	}
	_, err = e.Run("bad.js", "let a = 1;\nlet b = ;", time.Second)
	var syn *moejs.SyntaxError
	if !errors.As(err, &syn) || syn.Line != 2 {
		t.Fatalf("syntax: %#v", err)
	}
	t.Logf("SyntaxError: %v", err)
}

func TestDeepRecursion(t *testing.T) {
	const src = `let d = 0; function f() { d++; f() } (() => { try { f() } catch (e) { return e.name + " " + e.message + " at depth " + d } })()`
	e := New()
	v, err := e.Run("deep.js", src, 10*time.Second)
	t.Logf("moejs: %s", e.Text(v, err))
	if !strings.HasPrefix(e.Text(v, err), "RangeError") {
		t.Fatal("no RangeError")
	}
}

// goja maps stacks through an inline source map (internal/modjs/bundle.go
// appends one); moejs ignores it.
func TestSourceMaps(t *testing.T) {
	m := `{"version":3,"sources":["hooks/register.ts"],"names":[],"mappings":"AASA,MAAM,OAAO"}`
	src := "throw new Error('x')\n//# sourceMappingURL=data:application/json;base64," + base64.StdEncoding.EncodeToString([]byte(m))
	_, gerr := goja.New().RunScript("bundle.js", src)
	e := New()
	_, merr := e.Run("bundle.js", src, time.Second)
	var ex *moejs.Exception
	if !errors.As(merr, &ex) {
		t.Fatal(merr)
	}
	mtxt := e.ErrorText(ex.Value)
	t.Logf("goja: %v\nmoejs: %v", gerr, mtxt)
	if !strings.Contains(gerr.Error(), "register.ts:10") || !strings.Contains(mtxt, "bundle.js:1:") {
		t.Fatal("source maps behave differently from the study")
	}
}

// internal/jsrt/globals.js, unchanged.
func installGlobals(t testing.TB, e *Engine, src string) error {
	host, err := e.Run("host.js", stubHost, time.Second)
	must(t, err)
	f, err := e.Run("globals.js", src, time.Second)
	if err != nil {
		return err
	}
	opts, err := e.RT.FromGo(map[string]any{"console": true, "noCodeGen": true})
	must(t, err)
	_, err = e.RT.CallFunction(f, moejs.Undefined(), host, opts)
	return err
}

func TestGlobalsJS(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "globals.js"))
	must(t, err)
	e := New()
	must(t, installGlobals(t, e, string(src)))
	v, err := e.Run("use.js", `(() => {
  const out = [JSON.stringify(structuredClone({ x: [1, { y: 2 }] })), typeof URL, new AbortController().signal.aborted];
  try { eval("1") } catch (e) { out.push(e.name) }
  try { new Function("return 1") } catch (e) { out.push(e.name) }
  try { (() => {}).constructor("return 1") } catch (e) { out.push(e.name) }
  return out.join("|");
})()`, time.Second)
	if got := e.Text(v, err); got != `{"x":[1,{"y":2}]}|function|false|EvalError|EvalError|EvalError` {
		t.Fatal(got)
	}
	// With the default shared, frozen builtins.
	t.Logf("shared builtins: %v", firstLine(installGlobals(t, NewWith(moejs.Options{}), string(src))))
}

// Go access to accessors, prototypes, class names, keys and identity,
// which internal/mods/host/wasm.go and internal/tui/mods use.
func TestHostObjects(t *testing.T) {
	e := New()
	r := e.RT.Realm()
	o, proto := r.NewObject(), r.NewObject()
	n := 0
	get := e.RT.Function("get", 0, func(*moejs.Realm, moejs.Value, []moejs.Value) (moejs.Value, error) {
		n++
		return moejs.Int(int64(n)), nil
	})
	must(t, o.DefinePropertyOrThrow(r, r.KeyFromGoString("live"), engine.AccessorDescriptor(get.AsObject(), nil, 0)))
	must(t, proto.SetProp(r, r.KeyFromGoString("fromProto"), moejs.String("p")))
	if !o.SetPrototypeOf(r, proto) {
		t.Fatal("prototype")
	}
	o.SetInternal("go data")
	must(t, e.RT.SetGlobal("o", engine.ObjectValue(o)))
	v, err := e.Run("o.js", `[o.live, o.live, o.fromProto].join()`, time.Second)
	if e.Text(v, err) != "1,2,p" {
		t.Fatal(e.Text(v, err))
	}
	back, err := e.Run("id.js", `o`, time.Second)
	must(t, err)
	if back.AsObject() != o || map[*moejs.Object]int{o: 7}[back.AsObject()] != 7 || back.AsObject().Internal() != "go data" {
		t.Fatal("identity")
	}
	b := []byte{1, 2, 3}
	ab, err := r.NewArrayBuffer(b)
	must(t, err)
	must(t, e.RT.SetGlobal("ab", engine.ObjectValue(ab)))
	_, err = e.Run("ab.js", `new Uint8Array(ab)[0] = 9`, time.Second)
	must(t, err)
	if b[0] != 9 {
		t.Fatal("the buffer was copied")
	}
}

// The static passes (workflow/syntax.go, modjs/scan.go, repl/rewrite.go)
// need a public parser with byte positions.
func TestParserFrontEnd(t *testing.T) {
	src := "(async () => {\nconst { a, b: [c = 1, ...d] } = await agent('é'); Date.now();\n})"
	s, err := syntax.ParseScript("w.js", src, syntax.Options{})
	must(t, err)
	var names, members []string
	syntax.Inspect(s, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.Declarator:
			for _, id := range syntax.BoundNames(x.Target) {
				names = append(names, id.Name)
			}
		case *syntax.MemberExpr:
			members = append(members, src[x.Pos:x.End])
		}
		return true
	})
	if strings.Join(names, ",") != "a,c,d" || strings.Join(members, ",") != "Date.now" {
		t.Fatalf("%v %v", names, members)
	}
	_, err = syntax.ParseScript("w.js", "(async () => {\nlet x = ;\n})", syntax.Options{})
	var se *syntax.Error
	if !errors.As(err, &se) || se.Line != 2 || se.Col != 9 {
		t.Fatalf("%#v", err)
	}
	t.Logf("syntax error: %s at %d:%d", se.Msg, se.Line, se.Col)
}

// The probes of the ekuma study.
var featureProbes = []struct{ name, src, want string }{
	{"async generators / for await", `(async () => { async function* g() { yield 1; yield 2 } let s = 0; for await (const x of g()) s += x; return s })()`, "3"},
	{"optional chaining / nullish", `({a:{b:null}}).a?.b ?? 7`, "7"},
	{"class private fields and static blocks", `class A { #x = 1; static y; static { A.y = 2 } get x() { return this.#x } } new A().x + A.y`, "3"},
	{"regexp lookbehind and named groups", `"$42".match(/(?<=\$)(?<n>\d+)/).groups.n`, "42"},
	{"regexp v flag", `/[\p{L}--[a-z]]/v.test("A")`, "true"},
	{"regexp d flag (indices)", `/b/d.exec("abc").indices[0][0]`, "1"},
	{"regexp modifiers (?i:)", `/a(?i:b)c/.test("aBc")`, "true"},
	{"BigInt", `(2n ** 64n).toString()`, "18446744073709551616"},
	{"Proxy and Reflect", `new Proxy({}, { get: (t, k) => k }).hello + Reflect.ownKeys({a:1}).length`, "hello1"},
	{"Array findLast / at / toSorted", `[3,1,2].toSorted().at(-1) + [1,2,3].findLast(x => x < 3)`, "5"},
	{"Object.groupBy", `Object.keys(Object.groupBy([1,2,3], x => x % 2 ? "odd" : "even")).join()`, "odd,even"},
	{"Promise.withResolvers", `Promise.withResolvers().promise instanceof Promise`, "true"},
	{"Error cause", `new Error("a", { cause: 1 }).cause`, "1"},
	{"WeakRef", `new WeakRef({}) instanceof WeakRef`, "true"},
	{"FinalizationRegistry", `typeof new FinalizationRegistry(() => {}).register`, "function"},
	{"Array.fromAsync", `(async () => (await Array.fromAsync([Promise.resolve(1), 2])).join())()`, "1,2"},
	{"Set methods", `new Set([1,2]).union(new Set([3])).size`, "3"},
	{"Iterator helpers", `[1,2,3].values().map(x => x * 2).toArray().join()`, "2,4,6"},
	{"String.isWellFormed", `"a\uD800".isWellFormed()`, "false"},
	{"logical assignment", `let q = null; q ??= 5; q`, "5"},
	{"JSON.rawJSON", `JSON.stringify({ n: JSON.rawJSON("1e1000") })`, `{"n":1e1000}`},
	{"RegExp.escape", `RegExp.escape("a.b")`, `\x61\.b`},
	{"Error.captureStackTrace", `typeof Error.captureStackTrace`, "function"},
	{"Intl.NumberFormat", `new Intl.NumberFormat("en").format(1234.5)`, "1,234.5"},
	{"Intl.Collator", `typeof Intl.Collator`, "function"},
	{"toLocaleString", `(1234.5).toLocaleString()`, "1,234.5"},
	{"Temporal", `Temporal.PlainDate.from("2026-12-20").add({ days: 1 }).toString()`, "2026-12-21"},
	{"using", `(() => { let n = 0; { using r = { [Symbol.dispose]() { n++ } } } return n })()`, "1"},
	{"decorators", `function d(v, c) { c.addInitializer(function () { this.t = 1 }) } class C { @d m() {} } new C().t`, "1"},
	{"Math.sumPrecise", `Math.sumPrecise([0.1, 0.2])`, "0.30000000000000004"},
	{"Uint8Array.fromBase64", `Uint8Array.fromBase64("aGk=").length`, "2"},
	{"Atomics / SharedArrayBuffer", `Atomics.add(new Int32Array(new SharedArrayBuffer(4)), 0, 1)`, "0"},
}

func probeMoejs(src string) string {
	e := New()
	v, err := e.Run("probe.js", src, time.Second)
	if err == nil {
		if st, r, ok := moejs.PromiseResult(v); ok {
			if st != engine.PromiseFulfilled {
				return "throws " + e.Text(r, nil)
			}
			v = r
		}
	}
	return e.Text(v, err)
}

func probeGoja(src string) string {
	vm := goja.New()
	v, err := vm.RunString(src)
	if err != nil {
		return "throws " + firstLine(err)
	}
	if p, ok := v.Export().(*goja.Promise); ok {
		if p.State() != goja.PromiseStateFulfilled {
			return fmt.Sprintf("throws %v", p.Result())
		}
		v = p.Result()
	}
	return v.String()
}

func TestFeatureProbes(t *testing.T) {
	mark := func(got, want string) string {
		if got == want {
			return "yes"
		}
		return "no (" + got + ")"
	}
	for _, p := range featureProbes {
		_, perr := syntax.ParseScript("p.js", p.src, syntax.Options{})
		t.Logf("| %s | %s | %s | parser %v |", p.name, mark(probeMoejs(p.src), p.want), mark(probeGoja(p.src), p.want), perr == nil)
	}
}

func TestErrorMessages(t *testing.T) {
	for _, src := range []string{`let a; a.x`, `undefinedName`, `let f = 1; f()`, `null.x = 1`, `JSON.parse("{")`, `new Array(-1)`,
		`"use strict"; Object.freeze({a:1}).a = 2`, `({}).foo()`, `const c = 1; c = 2`} {
		t.Logf("| `%s` | %s | %s |", src, probeMoejs(src), probeGoja(src))
	}
}

func TestStopLatency(t *testing.T) {
	const d = 20 * time.Millisecond
	var mo, gj []time.Duration
	for range 10 {
		e := New()
		start := time.Now()
		_, _ = e.Run("spin.js", `let i = 0; for (;;) { i++ }`, d)
		mo = append(mo, (time.Since(start) - d).Round(10*time.Microsecond))
		vm := goja.New()
		start = time.Now()
		time.AfterFunc(d, func() { vm.Interrupt("time") })
		_, _ = vm.RunString(`let i = 0; for (;;) { i++ }`)
		gj = append(gj, (time.Since(start) - d).Round(10*time.Microsecond))
	}
	t.Logf("overshoot past %v: moejs %v, goja %v", d, mo, gj)
}

func TestRetainedHeapPerVM(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "globals.js"))
	must(t, err)
	src := string(raw)
	const n = 50
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	must(t, installGlobals(t, New(), src)) // process-wide tables
	base := heap()
	es := make([]*Engine, n)
	g, h := compileGlobals(t, src)
	for i := range es {
		es[i] = &Engine{RT: startMoejs(t, g, h)}
	}
	mo := (heap() - base) / n
	runtime.KeepAlive(es)
	es = nil
	prg, hp := goja.MustCompile("globals.js", src, false), goja.MustCompile("host.js", stubHost, false)
	base = heap()
	gs := make([]*goja.Runtime, n)
	for i := range gs {
		gs[i] = startGoja(t, prg, hp)
	}
	gj := (heap() - base) / n
	runtime.KeepAlive(gs)
	t.Logf("retained heap per runtime with globals.js: moejs %d KiB, goja %d KiB", mo>>10, gj>>10)
}

// The race detector over runtimes on several goroutines sharing compiled code.
func TestParallelRuntimes(t *testing.T) {
	s, err := moejs.CompileScript("m.js", mixedSrc)
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	errs := make(chan error, 8)
	for i := range 8 {
		go func() {
			rt := moejs.NewRuntime(moejs.Options{MutableIntrinsics: i%2 == 0})
			errs <- rt.RunContext(ctx, func(rt *moejs.Runtime) error { _, err := rt.RunScript(s); return err })
		}()
	}
	for range 8 {
		must(t, <-errs)
	}
}
