package host

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/modjs"
)

// The runtime of `sxh plugin test` (Claude Code's `claude plugin test`):
// a test file runs in an environment like the hooks', as a mod of tier
// core beneath the plugin, whose `on` registers stubs that answer in
// the engine's place; its `$` raises events as Claude Code does.

//go:embed testing.js
var testingJS string

// DefaultTestTimeout is a test's time unless it names timeoutMs.
const DefaultTestTimeout = 5 * time.Second

// TestResult is one test's outcome.
type TestResult struct {
	Name     string
	Pass     bool
	Failure  string // the error text, lines joined by "\n"
	Duration time.Duration
}

// ErrNoTests is a test file that declares no test().
var ErrNoTests = errors.New("declares no test(): nothing ran")

// TestNouns is $ for a plugin under test: state and plugin as in a
// session; every other call (the registered nouns' methods and every op
// event) is answered by the test's stubs, else "no implementation for".
func TestNouns() []Noun {
	var out []Noun
	have := map[string]bool{}
	byNoun := map[string][]Method{}
	order := []string{}
	add := func(noun string, m Method) {
		if _, ok := byNoun[noun]; !ok {
			order = append(order, noun)
		}
		byNoun[noun] = append(byNoun[noun], m)
		have[noun+"."+m.Name] = true
	}
	for _, n := range Nouns() {
		if n.Name() == "state" || n.Name() == "plugin" {
			out = append(out, n)
			for _, m := range n.Methods() {
				have[n.Name()+"."+m.Name] = true
			}
			continue
		}
		for _, m := range n.Methods() {
			if (m.Kind == Sync && m.Wrap != "" || m.InTests) && m.Event == "" {
				// A pure read in the mod's environment ($.ui.resolve):
				// the same under test.
				add(n.Name(), m)
				continue
			}
			if m.Kind == Property || m.Kind == StreamMethod || m.Kind == Sync || m.Event == "" {
				continue
			}
			m.Call, m.OwnTime = nil, false
			add(n.Name(), m)
		}
	}
	names := append(append([]string(nil), opEvents...), engineEvents...)
	for _, ev := range names {
		i := strings.IndexByte(ev, '.')
		if i < 0 || have[ev] || ev == "engine.create" || strings.HasPrefix(ev, "state.") || strings.HasPrefix(ev, "plugin.") {
			continue
		}
		add(ev[:i], Method{Name: ev[i+1:], Event: EventSame})
	}
	sort.Strings(order)
	for _, n := range order {
		out = append(out, NounFunc{N: n, M: byNoun[n]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

type testInfo struct {
	Name      string
	TimeoutMs float64
	Options   Value
	// Plugins are the test's inline plugins (TestOptions.plugins).
	Plugins []inlinePlugin
	// BadPlugins: `plugins` is not a list of { name, tier?, register }.
	BadPlugins bool
}

// inlinePlugin is a plugin written inline in a test: its name, tier
// and the source of its register function.
type inlinePlugin struct {
	Name, Tier, Source string
}

// inlineCode is the script an inline plugin loads from: its register,
// alone in an environment of its own. A method written
// `register(on) { ... }` prints without `function`, so it is read back
// as an object's method.
func inlineCode(src string) string {
	t := strings.TrimSpace(src)
	if strings.HasPrefix(t, "function") || strings.HasPrefix(t, "async function") || !inlineMethod.MatchString(t) {
		return "Promise.resolve({ register: (" + src + ") })"
	}
	return "Promise.resolve({ " + src + " })"
}

// inlineMethod matches a method shorthand: `register(…) {`, `async
// register(…) {`.
var inlineMethod = regexp.MustCompile(`^(async\s+)?register\s*\(`)

// harness is the test file's runtime inside a host.
type harness struct {
	m   *Mod
	kit goja.Value
}

func (h *Host) addHarness(root string, b *modjs.Bundle) (*harness, error) {
	m := &Mod{host: h, spec: ModSpec{Name: "engine", Root: root, Tier: TierCore, Source: SourceBuiltin},
		info: ModInfo{Name: "engine", Root: root, Tier: TierCore, Provenance: "engine@test"}}
	h.mu.Lock()
	h.seq++
	m.seq = h.seq
	m.info.ID = fmt.Sprintf("engine#%d", h.seq)
	h.mu.Unlock()
	m.bundle = b
	if err := m.start(); err != nil {
		m.stop()
		return nil, err
	}
	m.registering = true
	hs := &harness{m: m}
	var setupErr error
	if !m.do(func() {
		m.buildDollar(h.currentTable())
		v, err := jsrt.RunCached(m.vm, "testing.js", testingJS)
		if err != nil {
			setupErr = err
			return
		}
		fn, _ := goja.AssertFunction(v)
		kit, err := fn(goja.Undefined(), m.kitObject())
		if err != nil {
			setupErr = err
			return
		}
		hs.kit = kit
	}) {
		return nil, errors.New("the test worker ended")
	}
	if setupErr != nil {
		m.stop()
		return nil, setupErr
	}
	h.mu.Lock()
	h.mods = append(h.mods, m)
	h.mu.Unlock()
	h.hooksChanged()
	return hs, nil
}

// kitObject is the Go side of testing.js.
func (m *Mod) kitObject() *goja.Object {
	vm := m.vm
	o := vm.NewObject()
	_ = o.Set("on", m.on)
	_ = o.Set("fire", func(name string, ev goja.Value) goja.Value {
		e, err := m.export(ev)
		if err != nil {
			return m.rejected(fmt.Sprintf("$.%s: %v", name, err))
		}
		if sp, ok := Spec(name); ok && sp.Kind == OpEvent {
			return m.rejected(fmt.Sprintf("$.%s: a test raises events as Claude Code does; %s is a call a mod makes, answered by a stub", name, name))
		}
		p, resolve, reject := vm.NewPromise()
		go func() {
			v, err := m.host.Dispatch(m.ctx, Event{Name: name, Input: e, Origin: EngineOrigin, Core: noImplCore(name)})
			m.post(func() {
				var ni *noImplError
				if errors.As(err, &ni) {
					m.loop.Settle(reject, jsrt.NewError(vm, "HooksError", ni.text()))
					return
				}
				if err != nil {
					m.loop.Settle(reject, m.newError(fmt.Sprintf("$.%s: %v", name, err)))
					return
				}
				m.loop.Settle(resolve, m.value(v))
			})
		}()
		return vm.ToValue(p)
	})
	_ = o.Set("stream", func(name string, ev goja.Value) goja.Value {
		e, err := m.export(ev)
		var st Stream
		var mu sync.Mutex
		open := func() (Stream, error) {
			mu.Lock()
			defer mu.Unlock()
			if st == nil && err == nil {
				st, err = m.host.DispatchStream(m.ctx, Event{Name: name, Input: e, Origin: EngineOrigin})
			}
			return st, err
		}
		return vm.ToValue(func() goja.Value {
			p, resolve, reject := vm.NewPromise()
			go func() {
				s, err := open()
				var v Value
				var done bool
				if err == nil {
					v, done, err = s.Next(m.ctx)
				}
				m.post(func() {
					if err != nil {
						m.loop.Settle(reject, m.newError(fmt.Sprintf("$.%s: %v", name, err)))
						return
					}
					r := vm.NewObject()
					_ = r.Set("value", m.value(v))
					_ = r.Set("done", done)
					m.loop.Settle(resolve, r)
				})
			}()
			return vm.ToValue(p)
		})
	})
	_ = o.Set("helper", func(name string, ev goja.Value) goja.Value {
		fn := testHelper(name)
		if fn == nil {
			return m.rejected(fmt.Sprintf("$.%s: not in sxh's test kit", name))
		}
		e, err := m.export(ev)
		if err != nil {
			return m.rejected(fmt.Sprintf("$.%s: %v", name, err))
		}
		p, resolve, reject := vm.NewPromise()
		go func() {
			v, err := fn(m.ctx, m.host, e)
			m.post(func() {
				if err != nil {
					m.loop.Settle(reject, m.newError(err.Error()))
					return
				}
				m.loop.Settle(resolve, m.value(v))
			})
		}()
		return vm.ToValue(p)
	})
	_ = o.Set("tick", func() goja.Value {
		p, resolve, _ := vm.NewPromise()
		go m.post(func() { m.loop.Settle(resolve, goja.Undefined()) })
		return vm.ToValue(p)
	})
	return o
}

// noImplError is an event a test raised that nothing beneath the
// plugins answered: no stub of the test.
type noImplError struct{ name string }

func (e *noImplError) Error() string { return "no implementation for " + e.name }

// text is Claude Code 2.1.351's error (live, captures/cc-2.1.351/
// r3-dmn/plugin-test.txt).
func (e *noImplError) text() string {
	return "no implementation for " + e.name + "\n\nnothing beneath the plugins answers " + e.name + ": a test answers it with on('" + e.name +
		"', ...): { value: ... } for a call on $, the event's own result otherwise, naming { plugin: '*' } where the event carries another plugin's name"
}

// noImplCore is the engine beneath the stubs of a test: there is none.
func noImplCore(name string) func(context.Context, Value) (Value, error) {
	return func(context.Context, Value) (Value, error) { return nil, &noImplError{name: name} }
}

// evaluate runs the test file (its top level declares the tests).
func (hs *harness) evaluate() error {
	m := hs.m
	ch := make(chan error, 1)
	if !m.post(func() {
		v, err := m.vm.RunScript(m.bundle.Entry, m.bundle.Code)
		if err != nil {
			ch <- m.loadErr(err)
			return
		}
		m.observe(v, func(goja.Value) { ch <- nil }, func(r goja.Value) { ch <- errors.New(jsrt.ErrorText(r)) })
	}) {
		return errors.New("the test worker ended")
	}
	select {
	case err := <-ch:
		return err
	case <-time.After(30 * time.Second):
		return errors.New("the test file ran past 30s loading")
	}
}

func (hs *harness) tests() ([]testInfo, string) {
	var out []testInfo
	tier := "user"
	hs.m.do(func() {
		k := hs.kit.ToObject(hs.m.vm)
		f, _ := goja.AssertFunction(k.Get("tests"))
		v, err := f(k)
		if err != nil {
			return
		}
		x, _ := hs.m.export(v)
		list, _ := x.([]any)
		for _, it := range list {
			ti := testInfo{Name: jsrt.StringField(it, "name")}
			if ms, ok := jsrt.Field(it, "timeoutMs"); ok {
				ti.TimeoutMs, _ = ms.(float64)
			}
			if o, ok := jsrt.Field(it, "options"); ok {
				if _, u := o.(jsrt.Undefined); !u {
					ti.Options = o
				}
			}
			if l, _ := jsrt.Field(it, "plugins"); l != nil {
				if l == "bad" {
					ti.BadPlugins = true
				}
				if ps, ok := l.([]any); ok {
					for _, p := range ps {
						ti.Plugins = append(ti.Plugins, inlinePlugin{
							Name: jsrt.StringField(p, "name"), Tier: jsrt.StringField(p, "tier"), Source: jsrt.StringField(p, "source"),
						})
					}
				}
			}
			out = append(out, ti)
		}
		tf, _ := goja.AssertFunction(k.Get("tier"))
		if t, err := tf(k); err == nil {
			tier = t.String()
		}
	})
	return out, tier
}

// run runs test i and returns its error text ("" passed).
func (hs *harness) run(i int, timeout time.Duration) string {
	m := hs.m
	ch := make(chan string, 1)
	m.post(func() {
		k := hs.kit.ToObject(m.vm)
		f, _ := goja.AssertFunction(k.Get("run"))
		v, err := f(k, m.vm.ToValue(i))
		if err != nil {
			ch <- testErrText(m, err)
			return
		}
		m.observe(v, func(goja.Value) { ch <- "" }, func(r goja.Value) { ch <- jsrt.ErrorText(r) })
	})
	var text string
	select {
	case text = <-ch:
	case <-time.After(timeout):
		text = fmt.Sprintf("Error: timed out after %d ms", timeout.Milliseconds())
	}
	if text == "" {
		m.do(func() {
			k := hs.kit.ToObject(m.vm)
			f, _ := goja.AssertFunction(k.Get("failures"))
			v, err := f(k)
			if err != nil {
				return
			}
			if x, _ := jsrt.Export(m.vm, v); x != nil {
				if list, _ := x.([]any); len(list) > 0 {
					text, _ = list[0].(string)
				}
			}
		})
	}
	return text
}

func testErrText(m *Mod, err error) string {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return jsrt.ErrorText(ex.Value())
	}
	return err.Error()
}

// testSink keeps what the engine reported during a test.
type testSink struct {
	mu    sync.Mutex
	lines []string
}

func (s *testSink) Notice(p, t string) {
	s.mu.Lock()
	s.lines = append(s.lines, testNotice(p, t))
	s.mu.Unlock()
}

// skippedNotice is the engine's row of a skipped hook (hookFailed).
var skippedNotice = regexp.MustCompile(`^(\S+) hook skipped: (.*)$`)

// thrownReason is a skip reason of a hook that threw.
var thrownReason = regexp.MustCompile(`^threw [A-Za-z]*Error: (.*)$`)

// testNotice is a row of "the engine reported:" as Claude Code's test
// harness writes it (2.1.337 code: "<plugin>'s <event> hook was skipped:
// <reason>"; live 2.1.346, capture cc-2.1.346/plugin-test-inline:
// "closer's tool.call hook was skipped: closer: outer is not defined").
func testNotice(p, t string) string {
	m := skippedNotice.FindStringSubmatch(t)
	if m == nil {
		return p + ": " + t
	}
	reason := m[2]
	if e := thrownReason.FindStringSubmatch(reason); e != nil {
		reason = p + ": " + e[1]
	}
	return p + "'s " + m[1] + " hook was skipped: " + reason
}
func (s *testSink) Debug(string)    {}
func (s *testSink) Stderr(t string) { s.mu.Lock(); s.lines = append(s.lines, t); s.mu.Unlock() }

// RunTestFile runs the tests of one file against the plugin spec loads.
// The file is evaluated once, as Claude Code 2.1.351 (Bun's runner)
// does: its top level is shared by its tests. Each test gets a freshly
// loaded plugin (and inline plugins), fresh $.state and none of the
// earlier tests' stubs (live, captures/cc-2.1.351/r3-dmn/plugin-test.txt).
func RunTestFile(ctx context.Context, spec ModSpec, file string, report func(TestResult)) ([]TestResult, error) {
	b, err := modjs.Build(modjs.Options{Root: spec.Root, Entry: file, Testing: true})
	if err != nil {
		return nil, err
	}
	sink := &testSink{}
	r := &testRun{spec: spec, b: b, sink: sink}
	if err := r.open(); err != nil {
		return nil, err
	}
	defer r.close()
	tests, tier := r.hs.tests()
	if len(tests) == 0 {
		return nil, ErrNoTests
	}
	if t, ok := ParseTier(tier); ok {
		r.spec.Tier = t
	}
	// The plugin under test is built once for the file; each test loads
	// a fresh copy of it.
	if r.spec.InlineCode == "" {
		if pb, err := modjs.Build(modjs.Options{Root: spec.Root, Entry: spec.Module}); err == nil {
			if rep := modjs.ScanFiles(spec.Root, pb.Entry, pb.Files); len(rep.Issues) == 0 {
				r.spec.prebuilt, r.spec.prescan = pb, rep
			}
		}
	}
	var results []TestResult
	for i, ti := range tests {
		start := time.Now()
		res := TestResult{Name: ti.Name}
		res.Failure = r.runOne(ctx, i, ti)
		res.Pass = res.Failure == ""
		res.Duration = time.Since(start)
		results = append(results, res)
		if report != nil {
			report(res)
		}
		if r.hs.m.crashed.Load() || r.hs.m.ctx.Err() != nil {
			// The file's runtime is gone (a runaway test): the next
			// tests run in a new one.
			r.close()
			if err := r.open(); err != nil {
				return results, err
			}
		}
	}
	return results, nil
}

// testRun is one test file's runtime: a host whose harness mod is the
// file, evaluated once.
type testRun struct {
	spec  ModSpec
	b     *modjs.Bundle
	sink  *testSink
	h     *Host
	hs    *harness
	dir   string
	plugs []*Mod // the current test's plugins
}

func (r *testRun) open() error {
	dir, err := os.MkdirTemp("", "sxh-plugin-test-")
	if err != nil {
		return err
	}
	r.dir = dir
	r.h = New(Config{Session: SessionInfo{ID: "test", Cwd: r.spec.Root, Surface: "terminal", ConfigDir: dir}, Sink: r.sink, Nouns: TestNouns()})
	hs, err := r.h.addHarness(r.spec.Root, r.b)
	if err != nil {
		r.close()
		return err
	}
	r.hs = hs
	if err := hs.evaluate(); err != nil {
		r.close()
		return err
	}
	return nil
}

func (r *testRun) close() {
	if r.h != nil {
		r.h.Close()
		r.h = nil
	}
	if r.dir != "" {
		_ = os.RemoveAll(r.dir)
		r.dir = ""
	}
}

// reset ends the previous test: its plugins leave, the stubs it
// registered go, $.state is empty and the engine's rows are cleared.
func (r *testRun) reset() {
	h, hm := r.h, r.hs.m
	for _, m := range r.plugs {
		h.removeMod(m)
		m.stop()
		h.forget(m.info.Name)
		h.idle.Delete(m.info.Name)
	}
	r.plugs = nil
	for _, m := range h.Mods() {
		if m != hm {
			h.removeMod(m)
			m.stop()
		}
	}
	h.idle.Range(func(k, _ any) bool { h.idle.Delete(k); return true })
	hm.mu.Lock()
	hm.hooks = nil
	hm.mu.Unlock()
	h.hooksChanged()
	h.ResetState()
	r.sink.mu.Lock()
	r.sink.lines = nil
	r.sink.mu.Unlock()
}

func (r *testRun) runOne(ctx context.Context, i int, ti testInfo) string {
	if ti.BadPlugins {
		return "TypeError: test(name, { plugins }): each is { name, tier?, register(on) { ... } }"
	}
	r.reset()
	spec := r.spec
	if o, ok := ti.Options.(*jsrt.Object); ok {
		// The test's values over the manifest defaults.
		merged := jsrt.NewObject()
		if base, ok := spec.Options.(map[string]any); ok {
			for k, v := range base {
				merged.Set(k, v)
			}
		}
		for _, k := range o.Keys {
			v, _ := o.Get(k)
			merged.Set(k, v)
		}
		spec.Options = merged
	}
	spec.HotReload = true // its rows go to "the engine reported:"
	// The inline plugins load beside the one under test, each in the
	// tier it names ("user" when it names none), as a plugin folder is.
	// They load after it: in one tier their hooks sit beneath the hooks
	// of the plugin under test (Claude Code 2.1.346, live).
	specs := []ModSpec{spec}
	seen := map[string]bool{spec.Name: true}
	for _, p := range ti.Plugins {
		if seen[p.Name] {
			return "HooksError: test(name, { plugins }): " + p.Name + " is loaded twice"
		}
		seen[p.Name] = true
		tier, ok := ParseTier(p.Tier)
		if !ok {
			tier = TierUser
		}
		specs = append(specs, ModSpec{Name: p.Name, Root: spec.Root, Tier: tier, Source: spec.Source,
			HotReload: true, InlineCode: inlineCode(p.Source)})
	}
	fails := r.h.Load(ctx, specs)
	for _, m := range r.h.Mods() {
		if m != r.hs.m {
			r.plugs = append(r.plugs, m)
		}
	}
	if len(fails) > 0 {
		return "Error: " + fails[0].Error()
	}
	timeout := DefaultTestTimeout
	if ti.TimeoutMs > 0 {
		timeout = time.Duration(ti.TimeoutMs * float64(time.Millisecond))
	}
	text := r.hs.run(i, timeout)
	if text != "" {
		r.sink.mu.Lock()
		if len(r.sink.lines) > 0 {
			// Each row two spaces in (Claude Code's `  ${row}`).
			text += "\n\nthe engine reported:\n  " + strings.Join(r.sink.lines, "\n  ")
		}
		r.sink.mu.Unlock()
	}
	return text
}
