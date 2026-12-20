//go:build ekuma

package ekumaspike

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
	"github.com/hajimehoshi/ekuma"
)

func arg(args []ekuma.Value, i int) ekuma.Value {
	if i < len(args) {
		return args[i]
	}
	return ekuma.Undefined()
}

// The workflow runtime's shape (internal/workflow/runtime.go): the
// body wrapped in an async arrow, agent() a host function whose promise
// a goroutine settles through the loop, parallel() in JavaScript.
func TestWorkflowScript(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "workflow", "testdata", "count-readme-lines.js"))
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(src), "export const meta", "const meta", 1)
	e := New(context.Background())
	var phases, labels []string
	agents := 0
	g := e.VM.Global()
	ctx := context.Background()
	must(t, g.Set(ctx, "phase", e.Fn("phase", func(ctx context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
		phases = append(phases, arg(args, 0).String())
		return ekuma.Undefined(), nil
	})))
	must(t, g.Set(ctx, "agent", e.Fn("agent", func(ctx context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
		opts := arg(args, 1)
		lbl, _ := opts.Get(ctx, "label")
		labels = append(labels, lbl.String())
		agents++
		p, res := e.VM.NewPromise()
		n := 40 + agents
		go func() { // the agent runs off the VM goroutine
			time.Sleep(time.Millisecond)
			e.Post(func(ctx context.Context) error {
				return res.Resolve(ctx, map[string]any{"lines": n})
			})
		}()
		return p, nil
	})))
	if _, err := e.Run("parallel.js", `globalThis.parallel = (fns) => Promise.all(fns.map((f) => f()))`, time.Second); err != nil {
		t.Fatal(err)
	}
	p, err := e.Run("workflow.js", "(async () => {'use strict';\n"+body+"\n})()", time.Second)
	if err != nil {
		t.Fatal(e.Describe(ctx, err))
	}
	st, v, err := e.Await(p, time.Second)
	if err != nil || st != ekuma.PromiseFulfilled {
		t.Fatalf("state %v err %v value %s", st, err, e.ErrorText(ctx, v))
	}
	var s string
	must(t, e.Guard(time.Second, func(ctx context.Context) (err error) { s, err = e.Stringify(ctx, v); return }))
	if s != `{"sum":83}` || len(labels) != 2 || strings.Join(phases, ",") != "Count" {
		t.Fatalf("result %s labels %v phases %v", s, labels, phases)
	}
}

// A mod's hooks module as a native ES module: imports from a synthetic
// "claude-code" module, registers an async hook; the host tells
// concurrent hook runs apart through continuation data (goja's
// AsyncContextTracker in internal/mods/host/mod.go).
func TestModHook(t *testing.T) {
	ctx := context.Background()
	e := New(ctx)
	host, err := e.Run("host.js", "({})", time.Second)
	must(t, err)
	must(t, host.Set(ctx, "who", e.Fn("who", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		d, _ := e.VM.ContinuationData().(string)
		return d, nil
	})))
	must(t, host.Set(ctx, "call", e.Fn("call", func(ctx context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
		tool, err := arg(args, 1).Get(ctx, "tool")
		if err != nil {
			return nil, err
		}
		deny := tool.String() == "Bash"
		p, res := e.VM.NewPromise()
		go func() {
			time.Sleep(time.Millisecond)
			e.Post(func(ctx context.Context) error { return res.Resolve(ctx, map[string]any{"deny": deny}) })
		}()
		return p, nil
	})))
	cc := e.VM.NewSyntheticModule("claude-code", map[string]ekuma.Value{"host": host})
	e.VM.SetModuleLoader(func(ctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
		if req.Specifier == "claude-code" {
			return cc, nil
		}
		return nil, fmt.Errorf("no module %q", req.Specifier)
	})
	const hooks = `import { host } from "claude-code";
export default function register(on) {
  on("tool.call", async (e) => {
    const before = host.who();
    const r = await host.call("check", { tool: e.tool });
    if (r.deny) throw new TypeError("denied " + e.tool);
    return { ok: true, before, after: host.who() };
  });
}
`
	var handler ekuma.Value
	on := e.Fn("on", func(ctx context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
		handler = arg(args, 1)
		return ekuma.Undefined(), nil
	})
	must(t, e.Guard(time.Second, func(ctx context.Context) error {
		m, err := e.VM.ParseModule(ctx, "hooks/register.js", hooks)
		if err != nil {
			return err
		}
		if _, err := m.Evaluate(ctx); err != nil {
			return err
		}
		ns, err := m.Namespace(ctx)
		if err != nil {
			return err
		}
		reg, err := ns.Get(ctx, "default")
		if err != nil {
			return err
		}
		_, err = reg.Invoke(ctx, on)
		return err
	}))
	fire := func(frame, tool string) ekuma.Value {
		var p ekuma.Value
		must(t, e.Guard(time.Second, func(ctx context.Context) error {
			var err error
			e.VM.WithContinuationData(frame, func() {
				p, err = handler.Invoke(ctx, map[string]any{"tool": tool})
			})
			return err
		}))
		return p
	}
	pa, pb, pc := fire("frame-A", "Read"), fire("frame-B", "Edit"), fire("frame-C", "Bash")
	for i, c := range []struct {
		p    ekuma.Value
		want string
	}{{pa, `{"ok":true,"before":"frame-A","after":"frame-A"}`}, {pb, `{"ok":true,"before":"frame-B","after":"frame-B"}`}} {
		st, v, err := e.Await(c.p, time.Second)
		must(t, err)
		var s string
		must(t, e.Guard(time.Second, func(ctx context.Context) (err error) { s, err = e.Stringify(ctx, v); return }))
		if st != ekuma.PromiseFulfilled || s != c.want {
			t.Fatalf("hook %d: %v %s", i, st, s)
		}
	}
	st, v, err := e.Await(pc, time.Second)
	must(t, err)
	txt := e.ErrorText(ctx, v)
	t.Logf("rejected hook:\n%s", txt)
	if st != ekuma.PromiseRejected || !strings.HasPrefix(txt, "TypeError: denied Bash") || !strings.Contains(txt, "hooks/register.js:") {
		t.Fatalf("hook C: %v %q", st, txt)
	}
}

var errSentinel = errors.New("sentinel from Go")

func TestExceptions(t *testing.T) {
	ctx := context.Background()
	e := New(ctx)
	must(t, e.VM.Global().Set(ctx, "fail", e.Fn("fail", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		return nil, fmt.Errorf("wrapped: %w", errSentinel)
	})))
	must(t, e.VM.Global().Set(ctx, "typeFail", e.Fn("typeFail", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		return nil, e.Throw(ctx, "TypeError", "bad input")
	})))
	_, err := e.Run("exc.js", `function inner(x) {
  if (x > 2) throw new RangeError("too big: " + x);
  return inner(x + 1);
}
function outer() { return inner(0); }
outer();`, time.Second)
	var se *ekuma.ScriptError
	if !errors.As(err, &se) {
		t.Fatalf("not a ScriptError: %v", err)
	}
	txt := e.ErrorText(ctx, se.Value)
	t.Logf("ErrorText:\n%s\nScriptError.Error():\n%s", txt, err.Error())
	if !strings.HasPrefix(txt, "RangeError: too big: 3\n") || !strings.Contains(txt, "at inner (exc.js:2:") || !strings.Contains(txt, "at outer (exc.js:5:") {
		t.Fatalf("stack: %q", txt)
	}
	// A Go error crosses into JavaScript as an Error and back out with
	// its chain intact.
	v, err := e.Run("caught.js", `(() => { try { fail() } catch (e) { return [e instanceof Error, e.message].join("|") } })()`, time.Second)
	must(t, err)
	if v.String() != "true|wrapped: sentinel from Go" {
		t.Fatalf("caught: %s", v.String())
	}
	_, err = e.Run("uncaught.js", `fail()`, time.Second)
	if !errors.Is(err, errSentinel) {
		t.Fatalf("errors.Is lost the Go error: %v", err)
	}
	v, err = e.Run("typed.js", `(() => { try { typeFail() } catch (e) { return e.name + ": " + e.message } })()`, time.Second)
	must(t, err)
	if v.String() != "TypeError: bad input" {
		t.Fatalf("typed: %s", v.String())
	}
	// A thrown primitive.
	_, err = e.Run("prim.js", `throw "plain"`, time.Second)
	if !errors.As(err, &se) || se.Value.String() != "plain" {
		t.Fatalf("primitive: %v", err)
	}
	// Syntax errors carry a position.
	_, err = e.Run("bad.js", "let a = 1;\nlet b = ;", time.Second)
	var syn *ekuma.SyntaxError
	if !errors.As(err, &syn) || syn.Line != 2 {
		t.Fatalf("syntax: %#v", err)
	}
	t.Logf("SyntaxError: %v", err)
}

// A script that never yields is stopped by the guard's deadline; the
// VM is then unusable (goja: Interrupt, then ClearInterrupt, and the
// VM goes on).
func TestInterruptTimeout(t *testing.T) {
	e := New(context.Background())
	start := time.Now()
	_, err := e.Run("spin.js", `for (;;) {}`, 50*time.Millisecond)
	took := time.Since(start)
	if !errors.Is(err, ErrSyncTimeout) {
		t.Fatalf("err %v", err)
	}
	t.Logf("stopped after %v", took)
	if took > 500*time.Millisecond {
		t.Fatalf("stop took %v", took)
	}
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(fmt.Sprint(r), "unusable") {
			t.Fatalf("VM still usable after a stop: %v", r)
		}
		t.Logf("after a stop: panic %q", r)
	}()
	_, _ = e.VM.ParseScript(context.Background(), "after.js", "1")
}

// Unloading a mod from another goroutine (internal/mods/host mod.stop):
// cancel the loop's context with a cause.
func TestInterruptFromAnotherGoroutine(t *testing.T) {
	errUnloaded := errors.New("unloaded")
	base, cancel := context.WithCancelCause(context.Background())
	e := New(base)
	time.AfterFunc(30*time.Millisecond, func() { cancel(errUnloaded) })
	_, err := e.Run("spin.js", `let i = 0; while (true) { i++ }`, 10*time.Second)
	if !errors.Is(err, errUnloaded) {
		t.Fatalf("err %v", err)
	}
}

func TestGojaInterruptKeepsVM(t *testing.T) {
	vm := goja.New()
	time.AfterFunc(30*time.Millisecond, func() { vm.Interrupt("time") })
	_, err := vm.RunString(`for (;;) {}`)
	var ie *goja.InterruptedError
	if !errors.As(err, &ie) {
		t.Fatal(err)
	}
	vm.ClearInterrupt()
	v, err := vm.RunString(`1 + 1`)
	if err != nil || v.ToInteger() != 2 {
		t.Fatalf("goja after interrupt: %v %v", v, err)
	}
}

func TestDeepRecursion(t *testing.T) {
	e := New(context.Background())
	v, err := e.Run("deep.js", `let d = 0; function f() { d++; f() } (() => { try { f() } catch (e) { return e.name + " " + e.message + " at depth " + d } })()`, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("deep recursion: %s", v.String())
	if !strings.HasPrefix(v.String(), "RangeError") {
		t.Fatalf("got %s", v.String())
	}
	if v2, err := e.Run("after.js", "1 + 1", time.Second); err != nil || v2.Int() != 2 {
		t.Fatalf("after overflow: %v", err)
	}
}

// internal/jsrt/globals.js, unchanged, on an ekuma host object.
func TestGlobalsJS(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "globals.js"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e := New(ctx)
	var logs []string
	host, err := e.Run("host.js", "({})", time.Second)
	must(t, err)
	set := func(name string, f ekuma.Func) { must(t, host.Set(ctx, name, e.Fn(name, f))) }
	set("encode", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		return e.VM.NewArrayBuffer([]byte(arg(a, 0).String())), nil
	})
	set("decode", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		b, err := e.Bytes(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		if arg(a, 1).Truthy() && !utf8.Valid(b) {
			return nil, e.Throw(ctx, "TypeError", "The encoded data was not valid for encoding utf-8")
		}
		return strings.ToValidUTF8(string(b), "�"), nil
	})
	set("b64enc", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		b, err := e.Bytes(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		return base64.StdEncoding.EncodeToString(b), nil
	})
	set("b64dec", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		b, err := base64.StdEncoding.DecodeString(arg(a, 0).String())
		if err != nil {
			return nil, e.Throw(ctx, "SyntaxError", "The string to be decoded is not correctly encoded.")
		}
		return e.VM.NewArrayBuffer(b), nil
	})
	set("random", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		return e.VM.NewArrayBuffer(make([]byte, arg(a, 0).Int())), nil
	})
	set("digest", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		b, err := e.Bytes(ctx, arg(a, 1))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		return e.VM.NewArrayBuffer(sum[:]), nil
	})
	set("encodeQuery", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		return url.QueryEscape(arg(a, 0).String()), nil
	})
	set("decodeQuery", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		s, _ := url.QueryUnescape(arg(a, 0).String())
		return s, nil
	})
	set("parseURL", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		u, err := url.Parse(arg(a, 0).String())
		if err != nil || u.Scheme == "" {
			return nil, e.Throw(ctx, "TypeError", "Invalid URL")
		}
		q := ""
		if u.RawQuery != "" {
			q = "?" + u.RawQuery
		}
		return map[string]any{"protocol": u.Scheme + ":", "username": "", "password": "", "hostname": u.Hostname(),
			"port": u.Port(), "pathname": u.EscapedPath(), "search": q, "hash": "", "special": true, "opaque": ""}, nil
	})
	set("log", func(ctx context.Context, _ ekuma.Value, a []ekuma.Value) (any, error) {
		logs = append(logs, arg(a, 0).String()+": "+arg(a, 1).String())
		return ekuma.Undefined(), nil
	})
	install, err := e.Run("globals.js", string(src), time.Second)
	if err != nil {
		t.Fatal(e.Describe(ctx, err))
	}
	must(t, e.Guard(time.Second, func(ctx context.Context) error {
		_, err := install.Invoke(ctx, host, map[string]any{"console": true, "noCodeGen": true})
		return err
	}))
	v, err := e.Run("use.js", `(() => {
  console.log("hi", { a: 1 });
  const out = [
    new TextDecoder().decode(new TextEncoder().encode("héllo")),
    btoa("hi"), atob("aGk="),
    new URL("https://a.b/c?d=1").searchParams.get("d"),
    JSON.stringify(structuredClone({ x: [1, { y: 2 }] })),
  ];
  try { eval("1") } catch (e) { out.push(e.name) }
  try { new Function("return 1") } catch (e) { out.push(e.name) }
  return out.join("|");
})()`, time.Second)
	if err != nil {
		t.Fatal(e.Describe(ctx, err))
	}
	want := `héllo|aGk=|hi|1|{"x":[1,{"y":2}]}|EvalError|EvalError`
	if v.String() != want || len(logs) != 1 || logs[0] != `log: hi {"a":1}` {
		t.Fatalf("got %q logs %q", v.String(), logs)
	}
	// crypto.subtle.digest goes through the job queue.
	p, err := e.Run("digest.js", `crypto.subtle.digest("SHA-256", new TextEncoder().encode("abc")).then((b) => new Uint8Array(b)[0])`, time.Second)
	must(t, err)
	st, r, err := e.Await(p, time.Second)
	if err != nil || st != ekuma.PromiseFulfilled || r.Int() != 0xba {
		t.Fatalf("digest: %v %v %v", st, r, err)
	}
}

// Language features sxh's mods and scripts hit; goja's results are
// logged for the study's table, ekuma must pass all.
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
	{"WeakRef / FinalizationRegistry", `new WeakRef({}) instanceof WeakRef && typeof new FinalizationRegistry(() => {}).register`, "function"},
	{"Array.fromAsync", `(async () => (await Array.fromAsync([Promise.resolve(1), 2])).join())()`, "1,2"},
	{"Set methods", `new Set([1,2]).union(new Set([3])).size`, "3"},
	{"Iterator helpers", `[1,2,3].values().map(x => x * 2).toArray().join()`, "2,4,6"},
	{"String.isWellFormed", `"a\uD800".isWellFormed()`, "false"},
	{"logical assignment", `let q = null; q ??= 5; q`, "5"},
	{"JSON.rawJSON", `JSON.stringify({ n: JSON.rawJSON("1e1000") })`, `{"n":1e1000}`},
	{"Error.captureStackTrace (V8 only)", `typeof Error.captureStackTrace`, "function"},
	{"Intl.NumberFormat (without the intl import)", `new Intl.NumberFormat("en").format(1234.5)`, "1,234.5"},
	{"Temporal", `Temporal.PlainDate.from("2026-12-20").add({ days: 1 }).toString()`, "2026-12-21"},
	{"using (explicit resource management)", `(() => { let n = 0; { using r = { [Symbol.dispose]() { n++ } } } return n })()`, "1"},
	{"decorators", `function d(v, c) { c.addInitializer(function () { this.t = 1 }) } class C { @d m() {} } new C().t`, "1"},
	{"Math.sumPrecise", `Math.sumPrecise([0.1, 0.2])`, "0.30000000000000004"},
	{"Uint8Array.fromBase64", `Uint8Array.fromBase64("aGk=").length`, "2"},
	{"Atomics / SharedArrayBuffer", `Atomics.add(new Int32Array(new SharedArrayBuffer(4)), 0, 1)`, "0"},
}

// probeResult runs one probe on ekuma.
func probeEkuma(src string) string {
	e := New(context.Background())
	v, err := e.Run("probe.js", src, time.Second)
	if err != nil {
		return "throws " + strings.SplitN(e.Describe(context.Background(), err), "\n", 2)[0]
	}
	if v.IsPromise() {
		st, r, err := e.Await(v, time.Second)
		if err != nil || st != ekuma.PromiseFulfilled {
			return fmt.Sprintf("promise %v %v", st, err)
		}
		v = r
	}
	var s string
	_ = e.Guard(time.Second, func(ctx context.Context) (err error) { s, err = e.ToString(ctx, v); return })
	return s
}

func probeGoja(src string) string {
	vm := goja.New()
	v, err := vm.RunString(src)
	if err != nil {
		return "throws " + strings.SplitN(err.Error(), "\n", 2)[0]
	}
	if pr, ok := v.Export().(*goja.Promise); ok {
		if pr.State() != goja.PromiseStateFulfilled {
			return fmt.Sprintf("promise %v", pr.Result())
		}
		v = pr.Result()
	}
	return v.String()
}

func TestFeatureProbes(t *testing.T) {
	for _, p := range featureProbes {
		ek, gj := probeEkuma(p.src), probeGoja(p.src)
		mark := func(s string) string {
			if s == p.want {
				return "yes"
			}
			return "no (" + s + ")"
		}
		t.Logf("| %s | %s | %s |", p.name, mark(ek), mark(gj))
		if ek != p.want && !strings.HasPrefix(p.name, "Intl") && !strings.Contains(p.name, "V8 only") {
			t.Errorf("ekuma fails %s: %s", p.name, ek)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// How long past its deadline a spinning script runs, on each engine.
func TestStopLatency(t *testing.T) {
	const d = 20 * time.Millisecond
	var ek, gj []time.Duration
	for range 5 {
		e := New(context.Background())
		start := time.Now()
		_, _ = e.Run("spin.js", `let i = 0; for (;;) { i++ }`, d)
		ek = append(ek, time.Since(start)-d)
		vm := goja.New()
		start = time.Now()
		tm := time.AfterFunc(d, func() { vm.Interrupt("time") })
		_, _ = vm.RunString(`let i = 0; for (;;) { i++ }`)
		tm.Stop()
		gj = append(gj, time.Since(start)-d)
	}
	t.Logf("overshoot past a %v deadline: ekuma %v, goja %v", d, ek, gj)
}

// sxh's static passes (workflow/syntax.go, modjs/scan.go,
// codemode/repl/rewrite.go) parse with goja's parser, which ekuma does
// not replace (its parser and AST are internal). This logs which of the
// probes goja's parser accepts.
func TestGojaParserFrontEnd(t *testing.T) {
	for _, p := range featureProbes {
		_, err := parser.ParseFile(nil, "", p.src, parser.IgnoreRegExpErrors)
		res := "parses"
		if err != nil {
			res = "rejects: " + strings.SplitN(err.Error(), "\n", 2)[0]
		}
		t.Logf("| %s | %s |", p.name, res)
	}
}

// Engine error texts reach the model (workflow errors, REPL output,
// mod "hook skipped" rows); Claude Code runs on Bun (JavaScriptCore).
func TestErrorMessages(t *testing.T) {
	for _, src := range []string{
		`let a; a.x`,
		`undefinedName`,
		`let f = 1; f()`,
		`null.x = 1`,
		`JSON.parse("{")`,
		`new Array(-1)`,
		`Object.freeze({a:1}).a = 2; "no throw (sloppy)"`,
		`"use strict"; Object.freeze({a:1}).a = 2`,
	} {
		t.Logf("| `%s` | %s | %s |", src, probeEkuma(src), probeGoja(src))
	}
}

// Heap a live runtime with globals.js installed keeps (one per mod).
func TestRetainedHeapPerVM(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "globals.js"))
	must(t, err)
	const n = 50
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	ctx := context.Background()
	u, err := ekuma.ParseUnboundScript(ctx, "globals.js", string(src))
	must(t, err)
	hu, err := ekuma.ParseUnboundScript(ctx, "host.js", stubHost)
	must(t, err)
	base := heap()
	eks := make([]*ekuma.VM, n)
	for i := range eks {
		vm := new(ekuma.VM)
		fv, err := vm.BindScript(u).Evaluate(ctx)
		must(t, err)
		h, _ := vm.BindScript(hu).Evaluate(ctx)
		_, err = fv.Invoke(ctx, h, map[string]any{"console": true, "noCodeGen": true})
		must(t, err)
		eks[i] = vm
	}
	ek := (heap() - base) / n
	runtime.KeepAlive(eks)
	eks = nil
	prg := goja.MustCompile("globals.js", string(src), false)
	hp := goja.MustCompile("host.js", stubHost, false)
	base = heap()
	gjs := make([]*goja.Runtime, n)
	for i := range gjs {
		vm := goja.New()
		fv, err := vm.RunProgram(prg)
		must(t, err)
		h, _ := vm.RunProgram(hp)
		fn, _ := goja.AssertFunction(fv)
		_, err = fn(goja.Undefined(), h, vm.ToValue(map[string]any{"console": true, "noCodeGen": true}))
		must(t, err)
		gjs[i] = vm
	}
	gj := (heap() - base) / n
	runtime.KeepAlive(gjs)
	t.Logf("retained heap per VM with globals.js: ekuma %d KiB, goja %d KiB", ek>>10, gj>>10)
}
