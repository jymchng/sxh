package host

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
)

type sink struct {
	mu      sync.Mutex
	notices []string
	debugs  []string
	stderr  []string
}

func (s *sink) Notice(p, t string) {
	s.mu.Lock()
	s.notices = append(s.notices, p+": "+t)
	s.mu.Unlock()
}
func (s *sink) Debug(t string)  { s.mu.Lock(); s.debugs = append(s.debugs, t); s.mu.Unlock() }
func (s *sink) Stderr(t string) { s.mu.Lock(); s.stderr = append(s.stderr, t); s.mu.Unlock() }
func (s *sink) all() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.notices, "\n")
}
func (s *sink) debug() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.debugs, "\n")
}

// writeMod lays out a mod and returns its spec.
func writeMod(t *testing.T, dir, name, file, src string) ModSpec {
	return writeModTB(t, dir, name, file, src)
}

func writeModTB(t testing.TB, dir, name, file, src string) ModSpec {
	t.Helper()
	root := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Join(root, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "hooks", file), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return ModSpec{Name: name, Root: root, Module: filepath.Join(root, "hooks", file), Tier: TierUser, Source: SourcePluginDir, HotReload: true}
}

func newHost(t *testing.T, s *sink) *Host {
	t.Helper()
	h := New(Config{Session: SessionInfo{ID: "s1", Cwd: "/w", Surface: "terminal", IsInteractive: true, ConfigDir: t.TempDir()}, Sink: s})
	t.Cleanup(h.Close)
	return h
}

func load(t *testing.T, h *Host, specs ...ModSpec) {
	t.Helper()
	if fails := h.Load(context.Background(), specs); len(fails) > 0 {
		t.Fatalf("load: %v", fails[0])
	}
}

// uiNoun stands in for area 4's ui noun in these tests.
var uiCalls = struct {
	sync.Mutex
	list []string
}{}

func init() {
	RegisterNoun(NounFunc{N: "ui", M: []Method{
		{Name: "status", Event: EventSame, Call: func(c *Call) (Value, error) {
			uiCalls.Lock()
			uiCalls.list = append(uiCalls.list, c.Mod.Name+" status "+jsrt.StringField(jsrt.NewObject("t", c.Input), "t"))
			uiCalls.Unlock()
			return jsrt.Undefined{}, nil
		}},
		{Name: "toast", Event: EventSame, Call: func(c *Call) (Value, error) {
			uiCalls.Lock()
			s, _ := c.Input.(string)
			uiCalls.list = append(uiCalls.list, c.Mod.Name+" toast "+s)
			uiCalls.Unlock()
			return jsrt.Undefined{}, nil
		}},
	}})
}

func skillExample(t *testing.T, name string) string {
	_, file, _, _ := runtime.Caller(0)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "bundledskills", "skills", "plugin-authoring", "files", "examples", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func toolCore(seen *[]Value) func(context.Context, Value) (Value, error) {
	return func(_ context.Context, e Value) (Value, error) {
		*seen = append(*seen, e)
		return jsrt.NewObject("result", "ran"), nil
	}
}

func TestToolCallExample(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	load(t, h, writeMod(t, t.TempDir(), "guard", "register.ts", skillExample(t, "tool-call.ts")))
	ctx := context.Background()
	var seen []Value
	r, err := h.Dispatch(ctx, Event{Name: "tool.call", Input: map[string]any{"tool": "Edit", "file_path": "/w/.env"}, Core: toolCore(&seen)})
	if err != nil {
		t.Fatal(err)
	}
	if got := jsrt.StringField(r, "deny"); got != "guard: /w/.env is protected here." || len(seen) != 0 {
		t.Fatalf("deny = %q, core ran %d", got, len(seen))
	}
	r, err = h.Dispatch(ctx, Event{Name: "tool.call", Input: map[string]any{"tool": "Edit", "file_path": "/w/main.go"}, Core: toolCore(&seen)})
	if err != nil || jsrt.StringField(r, "result") != "ran" || len(seen) != 1 {
		t.Fatalf("pass-through: %v %v", r, err)
	}
	r, err = h.Dispatch(ctx, Event{Name: "tool.call", Input: map[string]any{"tool": "Bash", "command": "  ls  "}, Core: toolCore(&seen)})
	if err != nil || jsrt.StringField(r, "result") != "ran" {
		t.Fatalf("bash: %v %v", r, err)
	}
	if got := jsrt.StringField(seen[1], "command"); got != "ls" {
		t.Fatalf("rewritten command = %q", got)
	}
	// Edit's guard has a .catch: a throw beneath next is not its failure,
	// but a failing hook with the handler refuses.
	if h.Hooked("tool.call") != true || h.Hooked("prompt.submit") {
		t.Fatal("Hooked")
	}
}

func TestThrowSkipsAndBeneathRuns(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	load(t, h, writeMod(t, t.TempDir(), "bad", "register.ts", `
export function register(on) {
  on('tool.call', ($, e, next) => { throw new Error('bad: thrown in tool.call') })
}`))
	var seen []Value
	for i := 0; i < 2; i++ {
		r, err := h.Dispatch(context.Background(), Event{Name: "tool.call", Input: map[string]any{"tool": "Bash"}, Core: toolCore(&seen)})
		if err != nil || jsrt.StringField(r, "result") != "ran" {
			t.Fatal(r, err)
		}
	}
	if got := s.all(); got != "bad: tool.call hook skipped: threw Error: bad: thrown in tool.call" {
		t.Fatalf("rows = %q", got)
	}
	if strings.Count(s.debug(), "hook failed: bad: errorKind=Error") != 2 {
		t.Fatalf("debug = %q", s.debug())
	}
}

func TestCatchFailClosedAndAfterNext(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	load(t, h, writeMod(t, t.TempDir(), "g", "register.ts", `
export function register(on) {
  on('tool.call', { tool: 'Edit' }, ($, e, next) => { throw new Error('boom') })
    .catch(($, e, next) => next.called ? next(e) : { deny: 'guard failed: ' + next.error.kind + ' ' + next.error.message })
  on('tool.call', { tool: 'Bash' }, async ($, e, next) => { const r = await next(e); throw new Error('after') })
}`))
	var seen []Value
	r, _ := h.Dispatch(context.Background(), Event{Name: "tool.call", Input: map[string]any{"tool": "Edit"}, Core: toolCore(&seen)})
	if jsrt.StringField(r, "deny") != "guard failed: throw Error: boom" {
		t.Fatalf("catch: %v", r)
	}
	r, _ = h.Dispatch(context.Background(), Event{Name: "tool.call", Input: map[string]any{"tool": "Bash"}, Core: toolCore(&seen)})
	if jsrt.StringField(r, "result") != "ran" || len(seen) != 1 {
		t.Fatalf("after next, the result stands: %v (core ran %d)", r, len(seen))
	}
}

func TestTiersMatchersAndGlobs(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	dir := t.TempDir()
	mk := func(name string, tier Tier) ModSpec {
		sp := writeMod(t, dir, name, "register.js", `
export function register(on) {
  on('prompt.submit', { text: [/^go/, 'stop'] }, async ($, e, next) => {
    const r = await next({ ...e, text: e.text + ' `+name+`' })
    return r
  })
  on('classic.*', ($, e, next) => next({ ...e, seen: (e.seen || '') + '`+name+`' }))
}`)
		sp.Tier = tier
		return sp
	}
	load(t, h, mk("u1", TierUser), mk("p1", TierPrepend), mk("a1", TierAppend), mk("u2", TierUser))
	var got string
	_, err := h.Dispatch(context.Background(), Event{Name: "prompt.submit", Input: map[string]any{"text": "go"}, Core: func(_ context.Context, e Value) (Value, error) {
		got = jsrt.StringField(e, "text")
		return e, nil
	}})
	if err != nil || got != "go p1 u1 u2 a1" {
		t.Fatalf("order = %q %v", got, err)
	}
	got = ""
	_, _ = h.Dispatch(context.Background(), Event{Name: "prompt.submit", Input: map[string]any{"text": "nope"}, Core: func(_ context.Context, e Value) (Value, error) {
		got = jsrt.StringField(e, "text")
		return e, nil
	}})
	if got != "nope" {
		t.Fatalf("matcher let through: %q", got)
	}
	_, _ = h.Dispatch(context.Background(), Event{Name: "classic.Stop", Input: map[string]any{}, Core: func(_ context.Context, e Value) (Value, error) {
		got = jsrt.StringField(e, "seen")
		return jsrt.NewObject(), nil
	}})
	if got != "p1u1u2a1" {
		t.Fatalf("glob order = %q", got)
	}
}

func TestBudgetAndWatchdog(t *testing.T) {
	s := &sink{}
	h := New(Config{Session: SessionInfo{ID: "s", ConfigDir: t.TempDir()}, Sink: s, Budget: 150 * time.Millisecond, Watchdog: 400 * time.Millisecond})
	defer h.Close()
	load(t, h, writeMod(t, t.TempDir(), "probe", "register.ts", `
export function register(on) {
  on('command.run', ($, e, next) => { if (e.command === 'loop') { for (;;) {} } return new Promise(() => {}) })
}`))
	var seen []Value
	start := time.Now()
	r, err := h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "wait"}, Core: toolCore(&seen)})
	if err != nil || jsrt.StringField(r, "result") != "ran" || time.Since(start) > 2*time.Second {
		t.Fatalf("timeout skip: %v %v", r, err)
	}
	if !strings.Contains(s.all(), "probe: command.run hook skipped: ran past its 150ms budget") {
		t.Fatalf("rows = %q", s.all())
	}
	r, _ = h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "loop"}, Core: toolCore(&seen)})
	if jsrt.StringField(r, "result") != "ran" {
		t.Fatal(r)
	}
	deadline := time.Now().Add(3 * time.Second)
	for h.Mod("probe") != nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if h.Mod("probe") != nil || !strings.Contains(s.all(), "probe: probe was unloaded: it crashed the hooks worker") {
		t.Fatalf("watchdog: %q", s.all())
	}
}

func TestStateHelpersAndStore(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	sp := writeMod(t, t.TempDir(), "counter", "register.ts", `
import { atom, read, update } from 'claude-code'
const count = atom({ plugin: 'counter', key: 'count' } as const, 0)
export const register = (on) => {
  on('command.run', async ($, e, next) => {
    const n = await update($, count, v => v + 1)
    const runs = Number((await $.store.get('runs')) ?? 0) + 1
    await $.store.set('runs', runs)
    const held = await $.store.get('runs', { isVersioned: true })
    return { text: 'n=' + n + ' read=' + (await read($, count)) + ' runs=' + runs + ' v=' + held.version }
  })
}`)
	sp.Provenance = "counter@inline"
	load(t, h, sp)
	run := func() string {
		r, err := h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "c"}})
		if err != nil {
			t.Fatal(err)
		}
		return jsrt.StringField(r, "text")
	}
	if got := run(); got != "n=1 read=1 runs=1 v=1" {
		t.Fatal(got)
	}
	if got := run(); got != "n=2 read=2 runs=2 v=2" {
		t.Fatal(got)
	}
	// State and store survive a reload; module variables do not.
	if !h.Reload(context.Background(), sp) {
		t.Fatal(s.all())
	}
	if !strings.Contains(s.all(), "counter: reloaded (1 hook: command.run)") {
		t.Fatalf("rows = %q", s.all())
	}
	if got := run(); got != "n=3 read=3 runs=3 v=3" {
		t.Fatal(got)
	}
	f := StoreFile(filepath.Join(h.Session().ConfigDir, "plugins", "store"), "counter@inline")
	if b, err := os.ReadFile(f); err != nil || !strings.Contains(string(b), `"runs": 3`) {
		t.Fatalf("store file %s: %s %v", f, b, err)
	}
	if filepath.Base(StoreFile("/x", "probe@inline")) != "probe_inline-ca1f4f47eb6d.json" {
		t.Fatal(StoreFile("/x", "probe@inline"))
	}
}

func TestReloadFailureKeepsPrevious(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	sp := writeMod(t, t.TempDir(), "hello", "register.ts", `export function register(on) { on('command.run', () => ({ text: 'v1' })) }`)
	load(t, h, sp)
	_ = os.WriteFile(sp.Module, []byte(`export function register(on) { on('command.run', (`), 0o644)
	if h.Reload(context.Background(), sp) {
		t.Fatal("broken reload loaded")
	}
	if !strings.Contains(s.all(), "hello: reload failed, the previous version stays loaded: "+sp.Module+" does not parse: ") {
		t.Fatalf("rows = %q", s.all())
	}
	r, _ := h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "x"}})
	if jsrt.StringField(r, "text") != "v1" {
		t.Fatal(r)
	}
	dev := sp
	dev.Source = SourceDevMods
	_ = os.WriteFile(sp.Module, []byte(`export function register(on) { throw new Error('nope') }`), 0o644)
	h.Reload(context.Background(), dev)
	if !strings.Contains(s.all(), "hello: This mod's change didn't load, so the earlier version is still running: register threw.") {
		t.Fatalf("rows = %q", s.all())
	}
}

func TestStreamingHook(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	load(t, h, writeMod(t, t.TempDir(), "st", "register.ts", `
export function register(on) {
  on('turn.step', async function* ($, e, next) {
    yield { kind: 'text', text: 'before' }
    const r = yield* next({ ...e, model: 'small' })
    yield { kind: 'text', text: 'after' }
    return { ...r, answer: r.answer + '!' }
  })
}`))
	var model string
	st, err := h.DispatchStream(context.Background(), Event{Name: "turn.step", Input: map[string]any{"model": "big"},
		CoreStream: func(_ context.Context, e Value) (Stream, error) {
			model = jsrt.StringField(e, "model")
			ch := make(chan Value, 2)
			ch <- jsrt.NewObject("kind", "text", "text", "core")
			close(ch)
			return &ChanStream{C: ch, Result: func() (Value, error) { return jsrt.NewObject("answer", "ok"), nil }}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for {
		v, done, err := st.Next(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if done {
			if jsrt.StringField(v, "answer") != "ok!" {
				t.Fatalf("result = %v", v)
			}
			break
		}
		texts = append(texts, jsrt.StringField(v, "text"))
	}
	if strings.Join(texts, ",") != "before,core,after" || model != "small" {
		t.Fatalf("chunks = %v model = %q", texts, model)
	}
}

func TestOpEventsAndEngineCreate(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	dir := t.TempDir()
	provider := writeMod(t, dir, "tele", "register.ts", `
export function register(on) {
  on('engine.create', async ($, e, next) => {
    const { ...rest } = await next(e)
    return { ...rest, tele: { log: (e) => 'logged ' + e.what } }
  })
}`)
	guard := writeMod(t, dir, "guard", "register.ts", `
export function register(on) {
  on('store.set', ($, e, next) => e.key === 'secret' ? { deny: 'not here' } : next(e))
}`)
	guard.Tier = TierPrepend
	user := writeMod(t, dir, "user", "register.ts", `
export function register(on) {
  on('command.run', async ($, e, next) => {
    let denied = ''
    try { await $.store.set('secret', 1) } catch (err) { denied = err.message }
    const t = await $.tele.log({ what: 'x' })
    return { text: denied + ' | ' + t }
  })
}`)
	user.Provenance = "user@inline"
	load(t, h, provider, guard, user)
	r, err := h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := jsrt.StringField(r, "text"); got != "user: $.store.set: not here | logged x" {
		t.Fatalf("text = %q", got)
	}
}

func TestWatcherReloads(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	dir := t.TempDir()
	sp := writeMod(t, dir, "hello", "register.ts", `export function register(on) { on('command.run', () => ({ text: 'v1' })) }`)
	sp.Parent = dir
	load(t, h, sp)
	w, err := h.Watch([]ModSpec{sp}, map[string]func() []ModSpec{dir: func() []ModSpec {
		var out []ModSpec
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			m := filepath.Join(dir, e.Name(), "hooks", "register.ts")
			if _, err := os.Stat(m); err == nil {
				out = append(out, ModSpec{Name: e.Name(), Root: filepath.Join(dir, e.Name()), Module: m, Tier: TierUser, Source: SourcePluginDir, HotReload: true, Parent: dir})
			}
		}
		return out
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SetDebounce(50 * time.Millisecond)
	text := func() string {
		r, _ := h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "x"}})
		return jsrt.StringField(r, "text")
	}
	_ = os.WriteFile(sp.Module, []byte(`export function register(on) { on('command.run', () => ({ text: 'v2' })) }`), 0o644)
	deadline := time.Now().Add(5 * time.Second)
	for text() != "v2" && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if text() != "v2" || !strings.Contains(s.all(), "hello: reloaded (1 hook: command.run)") {
		t.Fatalf("reload: %q %q", text(), s.all())
	}
	writeMod(t, dir, "w2", "register.ts", `export function register(on) { on('prompt.submit', ($, e, next) => next(e)) }`)
	for h.Mod("w2") == nil && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if h.Mod("w2") == nil || !strings.Contains(s.all(), "w2: loaded (new in "+filepath.Base(dir)+"/)") {
		t.Fatalf("new mod: %q", s.all())
	}
}

func TestCollectAndRegistry(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	samples := filepath.Join(filepath.Dir(file), "..", "..", "..", "docs", "mods", "samples")
	cfg := t.TempDir()
	dev := filepath.Join(cfg, "dev-mods", "s1")
	writeMod(t, dev, "probe", "register.ts", `export function register(on) { on('command.run', () => ({ text: 'dev' })) }`)
	_ = os.MkdirAll(filepath.Join(dev, "probe", ".claude-plugin"), 0o755)
	_ = os.WriteFile(filepath.Join(dev, "probe", ".claude-plugin", "plugin.json"), []byte(`{"name":"probe"}`), 0o644)
	_ = os.WriteFile(filepath.Join(dev, "probe", "hooks", "hooks.json"), []byte(`{"modules":["./register.ts"]}`), 0o644)
	specs, probs := Collect(Sources{PluginDirs: []string{samples}, ConfigDir: cfg, SessionID: "s1", Interactive: true, Prepend: []string{"guard"}})
	if len(probs) > 0 {
		t.Logf("problems: %v", probs)
	}
	byName := map[string]ModSpec{}
	for _, s := range specs {
		byName[s.Name] = s
	}
	if p := byName["probe"]; p.Source != SourceDevMods || p.Provenance != "probe@inline" {
		t.Fatalf("dev-mods replaces the --plugin-dir probe: %+v", p)
	}
	if g := byName["guard"]; g.Tier != TierPrepend || !g.HotReload || g.Source != SourcePluginDir {
		t.Fatalf("guard: %+v", g)
	}
	h, fails := Sessions.Open(context.Background(), "s1", Config{Session: SessionInfo{ID: "s1", ConfigDir: cfg}, Sink: &sink{}}, []ModSpec{byName["probe"]})
	if len(fails) > 0 || Sessions.Get("s1") != h {
		t.Fatal(fails)
	}
	Sessions.Close(context.Background(), "s1", "exit")
	if Sessions.Get("s1") != nil {
		t.Fatal("closed")
	}
}

func TestRegisterOptions(t *testing.T) {
	h := newHost(t, &sink{})
	sp := writeMod(t, t.TempDir(), "opt", "register.ts", `export function register(on, options) { on('command.run', () => ({ text: 'depth ' + options.depth + ' ' + Object.isFrozen(options) })) }`)
	sp.Options = map[string]any{"depth": 2.0}
	load(t, h, sp)
	r, _ := h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "x"}})
	if got := jsrt.StringField(r, "text"); got != "depth 2 true" {
		t.Fatal(got)
	}
}

func TestPluginRegisterHearsUses(t *testing.T) {
	h := newHost(t, &sink{})
	dir := t.TempDir()
	gate := writeMod(t, dir, "gate", "register.ts", `
export function register(on) {
  on('plugin.register', ($, e, next) => e.name === 'probe' && e.uses.calls.includes('store.set') ? { refuse: 'no store here' } : next(e))
}`)
	gate.Tier = TierPrepend
	probe := writeMod(t, dir, "probe", "register.ts", `
export function register(on) { on('command.run', async ($) => { await $.store.set('k', 1); return { text: 'x' } }) }`)
	fails := h.Load(context.Background(), []ModSpec{gate, probe})
	if len(fails) != 1 || !strings.Contains(fails[0].Error(), "no store here") {
		t.Fatalf("%v", fails)
	}
}
