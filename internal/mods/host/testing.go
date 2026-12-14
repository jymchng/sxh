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
			v, err := m.host.Dispatch(m.ctx, Event{Name: name, Input: e, Origin: EngineOrigin})
			m.post(func() {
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
// Each test gets a freshly loaded module and fresh $.state.
func RunTestFile(ctx context.Context, spec ModSpec, file string, report func(TestResult)) ([]TestResult, error) {
	b, err := modjs.Build(modjs.Options{Root: spec.Root, Entry: file, Testing: true})
	if err != nil {
		return nil, err
	}
	newHost := func(sink Sink) (*Host, func(), error) {
		dir, err := os.MkdirTemp("", "sxh-plugin-test-")
		if err != nil {
			return nil, nil, err
		}
		h := New(Config{Session: SessionInfo{ID: "test", Cwd: spec.Root, Surface: "terminal", ConfigDir: dir}, Sink: sink, Nouns: TestNouns()})
		return h, func() { h.Close(); _ = os.RemoveAll(dir) }, nil
	}
	// Collect the tests.
	h0, done0, err := newHost(&testSink{})
	if err != nil {
		return nil, err
	}
	hs, err := h0.addHarness(spec.Root, b)
	if err != nil {
		done0()
		return nil, err
	}
	if err := hs.evaluate(); err != nil {
		done0()
		return nil, err
	}
	tests, tier := hs.tests()
	done0()
	if len(tests) == 0 {
		return nil, ErrNoTests
	}
	if t, ok := ParseTier(tier); ok {
		spec.Tier = t
	}
	var results []TestResult
	for i, ti := range tests {
		start := time.Now()
		res := TestResult{Name: ti.Name}
		res.Failure = runOne(ctx, spec, b, i, ti, newHost)
		res.Pass = res.Failure == ""
		res.Duration = time.Since(start)
		results = append(results, res)
		if report != nil {
			report(res)
		}
	}
	return results, nil
}

func runOne(ctx context.Context, spec ModSpec, b *modjs.Bundle, i int, ti testInfo, newHost func(Sink) (*Host, func(), error)) string {
	if ti.BadPlugins {
		return "TypeError: test(name, { plugins }): each is { name, tier?, register(on) { ... } }"
	}
	sink := &testSink{}
	h, done, err := newHost(sink)
	if err != nil {
		return "Error: " + err.Error()
	}
	defer done()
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
	if fails := h.Load(ctx, specs); len(fails) > 0 {
		return "Error: " + fails[0].Error()
	}
	hs, err := h.addHarness(spec.Root, b)
	if err != nil {
		return "Error: " + err.Error()
	}
	if err := hs.evaluate(); err != nil {
		return "Error: " + err.Error()
	}
	timeout := DefaultTestTimeout
	if ti.TimeoutMs > 0 {
		timeout = time.Duration(ti.TimeoutMs * float64(time.Millisecond))
	}
	text := hs.run(i, timeout)
	if text != "" {
		sink.mu.Lock()
		if len(sink.lines) > 0 {
			// Each row two spaces in (Claude Code's `  ${row}`).
			text += "\n\nthe engine reported:\n  " + strings.Join(sink.lines, "\n  ")
		}
		sink.mu.Unlock()
	}
	return text
}
