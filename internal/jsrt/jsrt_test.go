package jsrt

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
)

func newVM(t *testing.T) *goja.Runtime {
	t.Helper()
	vm := goja.New()
	if err := Install(vm, GlobalOptions{NoCodeGen: true}); err != nil {
		t.Fatal(err)
	}
	return vm
}

func run(t *testing.T, vm *goja.Runtime, src string) goja.Value {
	t.Helper()
	v, err := vm.RunString(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return v
}

func TestGlobals(t *testing.T) {
	vm := newVM(t)
	cases := map[string]string{
		`new TextDecoder().decode(new TextEncoder().encode("héllo"))`:                                      "héllo",
		`new URL("/a/b?x=1#h", "https://Example.com:443/z").href`:                                          "https://example.com/a/b?x=1#h",
		`new URL("https://e.com/p?a=1&b=2").searchParams.get("b")`:                                         "2",
		`(() => { const u = new URL("https://e.com/"); u.searchParams.set("q", "a b"); return u.href })()`: "https://e.com/?q=a+b",
		`btoa("hi")`:   "aGk=",
		`atob("aGk=")`: "hi",
		`(() => { const c = new AbortController(); let n = 0; c.signal.addEventListener("abort", () => n++); c.abort(); c.abort(); return String(c.signal.aborted) + n + c.signal.reason.name })()`: "true1AbortError",
		`crypto.randomUUID().length`:                                                               "36",
		`JSON.stringify(structuredClone({a:[1,{b:2}]}))`:                                           `{"a":[1,{"b":2}]}`,
		`Uint8Array.fromBase64("aGk=").length`:                                                     "2",
		`(() => { try { eval("1") } catch (e) { return e.name } })()`:                              "EvalError",
		`(() => { try { new Function("return 1") } catch (e) { return e.name } })()`:               "EvalError",
		`(() => { try { (function(){}).constructor("return 1") } catch (e) { return e.name } })()`: "EvalError",
		`(function(){}) instanceof Function`:                                                       "true",
		`typeof setTimeout`:                                                                        "undefined",
		`typeof console`:                                                                           "undefined",
	}
	for src, want := range cases {
		if got := run(t, vm, src).String(); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
}

func TestDigest(t *testing.T) {
	vm := newVM(t)
	loop := NewLoop(context.Background(), vm, 0)
	v := run(t, vm, `crypto.subtle.digest("SHA-256", new TextEncoder().encode("abc")).then(b => Array.from(new Uint8Array(b), x => x.toString(16).padStart(2, "0")).join(""))`)
	p := v.Export().(*goja.Promise)
	if err := loop.Await(p, time.Second); err != nil {
		t.Fatal(err)
	}
	if got := p.Result().String(); !strings.HasPrefix(got, "ba7816bf") {
		t.Fatalf("digest = %s", got)
	}
}

func TestLoopGuardInterrupts(t *testing.T) {
	vm := goja.New()
	loop := NewLoop(context.Background(), vm, 0)
	err := loop.Guard(50*time.Millisecond, func() error {
		_, err := vm.RunString(`for(;;){}`)
		return err
	})
	if !IsInterrupt(err) {
		t.Fatalf("err = %v", err)
	}
	// The VM stays usable.
	if v := run(t, vm, `1+1`); v.ToInteger() != 2 {
		t.Fatal("vm unusable after interrupt")
	}
}

func TestLoopAwaitPostedJobs(t *testing.T) {
	vm := goja.New()
	loop := NewLoop(context.Background(), vm, 0)
	p, resolve, _ := vm.NewPromise()
	go loop.Post(func() { _ = resolve("done") })
	if err := loop.Await(p, time.Second); err != nil {
		t.Fatal(err)
	}
	if p.Result().String() != "done" {
		t.Fatal(p.Result())
	}
}

func TestErrorText(t *testing.T) {
	vm := goja.New()
	_, err := vm.RunString(`function f(){ throw new TypeError("boom") } f()`)
	got := ErrorText(ErrValue(vm, err))
	if !strings.HasPrefix(got, "TypeError: boom\n") || !strings.Contains(got, "at f") {
		t.Fatalf("ErrorText = %q", got)
	}
	if ErrorLine(ErrValue(vm, err)) != "TypeError: boom" {
		t.Fatal(ErrorLine(ErrValue(vm, err)))
	}
}

func TestExportImport(t *testing.T) {
	vm := goja.New()
	v := run(t, vm, `({b: 1, a: [true, null, undefined, "x"], d: new Date(0), r: /a+/i, n: 1.5})`)
	x, err := Export(vm, v)
	if err != nil {
		t.Fatal(err)
	}
	o := x.(*Object)
	if strings.Join(o.Keys, ",") != "b,a,d,r,n" {
		t.Fatal(o.Keys)
	}
	if o.Values["d"] != "1970-01-01T00:00:00.000Z" {
		t.Fatal(o.Values["d"])
	}
	if re, ok := o.Values["r"].(*RegExp); !ok || re.Source != "a+" || re.Flags != "i" {
		t.Fatal(o.Values["r"])
	}
	b, _ := ToJSON(o)
	if string(b) != `{"b":1,"a":[true,null,null,"x"],"d":"1970-01-01T00:00:00.000Z","r":{},"n":1.5}` {
		t.Fatal(string(b))
	}
	back := Import(vm, o, true)
	vm.Set("back", back)
	if s := run(t, vm, `Object.isFrozen(back) && Object.isFrozen(back.a) && back.r.test("AA") && back.b === 1`); !s.ToBoolean() {
		t.Fatal("import lost something")
	}
	if _, err := Export(vm, run(t, vm, `(() => { const o = {}; o.o = o; return o })()`)); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle: %v", err)
	}
	if _, err := Export(vm, run(t, vm, `({f(){}})`)); err == nil {
		t.Fatal("function exported")
	}
	y, err := FromJSON([]byte(`{"z":1,"a":{"y":[1,2]}}`))
	if err != nil || strings.Join(y.(*Object).Keys, ",") != "z,a" {
		t.Fatal(y, err)
	}
}

func TestBudgetPauses(t *testing.T) {
	fired := make(chan struct{})
	b := NewBudget(80*time.Millisecond, func() { close(fired) })
	b.Pause()
	time.Sleep(120 * time.Millisecond)
	select {
	case <-fired:
		t.Fatal("fired while paused")
	default:
	}
	b.Resume()
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("never fired")
	}
	if !b.Expired() || b.Remaining() != 0 {
		t.Fatal("not expired")
	}
}
