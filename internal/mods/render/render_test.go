package render_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	_ "github.com/sxh-io/sxh/internal/mods/nouns"
	"github.com/sxh-io/sxh/internal/mods/render"
)

type ev struct {
	typ     string
	durable bool
	payload map[string]any
}

type emitter struct {
	mu  sync.Mutex
	evs []ev
}

func (e *emitter) Durable(_ context.Context, _, typ string, p map[string]any) error {
	e.mu.Lock()
	e.evs = append(e.evs, ev{typ, true, p})
	e.mu.Unlock()
	return nil
}

func (e *emitter) Ephemeral(_ context.Context, _, typ string, p map[string]any) {
	e.mu.Lock()
	e.evs = append(e.evs, ev{typ, false, p})
	e.mu.Unlock()
}

func (e *emitter) of(typ string) []ev {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []ev
	for _, x := range e.evs {
		if x.typ == typ {
			out = append(out, x)
		}
	}
	return out
}

func (e *emitter) waitFor(t *testing.T, typ string, n int) []ev {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := e.of(typ); len(got) >= n {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %d %s events; got %v", n, typ, e.evs)
	return nil
}

func writeMod(t *testing.T, name, src string) host.ModSpec {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(root, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "hooks", "register.tsx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return host.ModSpec{Name: name, Root: root, Module: filepath.Join(root, "hooks", "register.tsx"), Tier: host.TierUser,
		Source: host.SourcePluginDir, HotReload: true}
}

// open makes a host wired to a UI session, as area 3's seam does.
func open(t *testing.T, specs ...host.ModSpec) (*render.Session, *host.Host, *emitter) {
	t.Helper()
	em := &emitter{}
	s := render.NewSession("ses_t", em, nil, nil)
	h := host.New(host.Config{Session: host.SessionInfo{ID: "ses_t", Cwd: "/w", Surface: "terminal", IsInteractive: true, ConfigDir: t.TempDir()},
		Sink: s.Sink(), OnStateSet: s.OnStateSet, OnChange: s.OnChange})
	s.Bind(h)
	t.Cleanup(func() { s.Close(); h.Close() })
	if fails := h.Load(context.Background(), specs); len(fails) > 0 {
		t.Fatalf("load: %v", fails[0])
	}
	if err := h.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, h, em
}

func treeJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const band = `
import { atom, read, update } from 'claude-code'
const hidden = atom({ plugin: 'band', key: 'hidden' }, false)
export const register = (on) => {
  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    if (await read($, hidden)) return next(e)
    const { Box, Text, Button } = $.ui.resolve(e)
    return <Box><Text dimColor>Last turn</Text><Button label="Hide" onPress={() => update($, hidden, () => true)} /></Box>
  })
}
`

// MOD-62, MOD-63, MOD-64: a band drawn, cached, pressed; the press's
// $.state write drops the drawing and the next one passes.
func TestBandDrawPressInvalidate(t *testing.T) {
	s, _, em := open(t, writeMod(t, "band", band))
	ctx := context.Background()
	r, err := s.Render(ctx, render.RenderParams{Component: "AbovePrompt", Plugin: "band", RequestID: "band"})
	if err != nil {
		t.Fatal(err)
	}
	got := treeJSON(t, r.Tree)
	want := `{"children":[{"children":["Last turn"],"props":{"dimColor":true},"type":"Text"},{"plugin":"band","props":{"label":"Hide"},"type":"Button"}],"props":{},"type":"Box"}`
	if r.Engine || got != want {
		t.Fatalf("tree = %s (engine %v), want %s", got, r.Engine, want)
	}
	r2, _ := s.Render(ctx, render.RenderParams{Component: "AbovePrompt", Plugin: "band", RequestID: "band"})
	if !r2.Cached {
		t.Fatal("the second ask was not answered from the cache")
	}
	res, err := s.UIEvent(ctx, render.UIEventParams{Kind: "press", Component: "AbovePrompt", Plugin: "band", RequestID: "band", Element: "Hide"})
	if err != nil {
		t.Fatal(err)
	}
	if j := treeJSON(t, res.Result); j != `{"element":"Hide"}` {
		t.Fatalf("press result %s", j)
	}
	em.waitFor(t, "mods.invalidate", 1)
	r3, _ := s.Render(ctx, render.RenderParams{Component: "AbovePrompt", Plugin: "band", RequestID: "band"})
	if !r3.Engine || r3.Cached {
		t.Fatalf("after the press the band still draws: %+v", r3)
	}
	if _, err := s.UIEvent(ctx, render.UIEventParams{Kind: "press", Component: "AbovePrompt", Plugin: "band", RequestID: "band", Element: "Nope"}); err == nil {
		t.Fatal("a press on an element not drawn was taken")
	}
}

// MOD-65 (M7): a Box holding a bare string is drawn; a prop the table
// lacks skips the hook with Claude Code's row.
func TestValidation(t *testing.T) {
	src := `export const register = (on) => {
  on('ui.render', { component: 'StatusLine' }, ($, e) => { const { Box } = $.ui.resolve(e); return <Box>bare text in a Box</Box> })
  on('ui.render', { component: 'Pane' }, ($, e) => { const { Text } = $.ui.resolve(e); return <Text bogusProp>x</Text> })
  on('ui.render', { component: 'CommandRow' }, ($, e) => { const { Button } = $.ui.resolve(e); return <Button label="x" onPress={() => {}} /> })
}`
	s, _, em := open(t, writeMod(t, "decor", src))
	ctx := context.Background()
	r, err := s.Render(ctx, render.RenderParams{Component: "StatusLine"})
	if err != nil || r.Engine {
		t.Fatalf("status line: %+v %v", r, err)
	}
	if j := treeJSON(t, r.Tree); j != `{"children":["bare text in a Box"],"props":{},"type":"Box"}` {
		t.Fatalf("tree %s", j)
	}
	r, _ = s.Render(ctx, render.RenderParams{Component: "Pane", Plugin: "decor", RequestID: "p"})
	if !r.Engine {
		t.Fatalf("a refused tree drew: %+v", r)
	}
	n := em.waitFor(t, "mods.notice", 1)
	if txt := n[0].payload["text"]; txt != `ui.render hook skipped: returned the wrong shape (a tree Pane refuses: Text prop "bogusProp" is not allowed)` {
		t.Fatalf("notice %q", txt)
	}
	r, _ = s.Render(ctx, render.RenderParams{Component: "CommandRow", RequestID: "c"})
	if !r.Engine {
		t.Fatalf("a Button drew in a CommandRow: %+v", r)
	}
	for _, c := range []struct{ site, tree, want string }{
		{"CommandRow", `{"type":"Button","props":{"label":"x"}}`, "Button in a CommandRow, which draws only Box and Text, with no hover: take it out"},
		{"Pane", `{"type":"Input","props":{"onSubmit":1}}`, `Input prop "onSubmit" is not a function`},
		{"Pane", `{"type":"Nope","props":{}}`, `unknown element type "Nope"`},
		{"Pane", `"text"`, "the root must be an element"},
		{"Pane", `{"type":"Box","children":[{"type":"Select","props":{"key":"a","options":[]}}]}`, "options are { value: string, label?: string }"},
		{"Pane", `{"type":"Text","props":{"wrap":"sideways"}}`, `Text wrap "sideways"`},
	} {
		v, _ := jsrt.FromJSON([]byte(c.tree))
		_, err := render.Validate("terminal", c.site, "p", v)
		if err == nil || !strings.Contains(err.Error(), "a tree "+c.site+" refuses: "+c.want) {
			t.Errorf("%s %s: %v", c.site, c.tree, err)
		}
	}
}

// MOD-66: next(e) at an engine site answers an engine node; changed
// props ride in refs; passing it unchanged is "draw your own".
func TestEngineNode(t *testing.T) {
	src := `export const register = (on) => {
  on('ui.render', { component: 'Spinner' }, ($, e, next) => next({ ...e, props: { ...e.props, suffix: ' (mod)' } }))
  on('ui.render', { component: 'ToolUse' }, ($, e, next) => next(e))
  on('ui.render', { component: 'PromptHint' }, async ($, e, next) => { const { Box, Text } = $.ui.resolve(e); return <Box>{await next(e)}<Text>hint</Text></Box> })
}`
	s, _, _ := open(t, writeMod(t, "suffix", src))
	ctx := context.Background()
	props := jsrt.NewObject("verb", "Baking")
	r, err := s.Render(ctx, render.RenderParams{Component: "Spinner", Props: props})
	if err != nil {
		t.Fatal(err)
	}
	if j := treeJSON(t, r.Tree); j != `{"ref":1,"type":"engine"}` || treeJSON(t, r.Refs) != `{"1":{"suffix":" (mod)","verb":"Baking"}}` {
		t.Fatalf("spinner %s refs %s", j, treeJSON(t, r.Refs))
	}
	r, _ = s.Render(ctx, render.RenderParams{Component: "ToolUse", RequestID: "toolu_1", Props: props})
	if !r.Engine {
		t.Fatalf("an unchanged next(e) did not draw the engine's own: %+v", r)
	}
	r, _ = s.Render(ctx, render.RenderParams{Component: "PromptHint"})
	if j := treeJSON(t, r.Tree); j != `{"children":[{"ref":1,"type":"engine"},{"children":["hint"],"props":{},"type":"Text"}],"props":{},"type":"Box"}` {
		t.Fatalf("hint %s", j)
	}
}

// MOD-67, MOD-68, MOD-69: toast, status, log, notice rows and the
// theme's answer on the terminal.
func TestSurfaceCalls(t *testing.T) {
	src := `export const register = (on) => {
  on('session.start', async ($, e, next) => {
    $.ui.toast('a toast')
    $.ui.toast('3 checks failed', { place: 'bar', key: 'checks' })
    $.ui.status('probe status line')
    $.ui.log('a log line')
    const r = await $.theme.set({ colors: { label: 'x' } })
    $.ui.status(r.isDrawn + ': ' + r.reason)
    let bad = ''
    try { await $.theme.set({ nope: 1 }) } catch (err) { bad = String(err.message) }
    $.ui.log(bad)
    return next(e)
  })
}`
	s, _, em := open(t, writeMod(t, "probe", src))
	toasts := em.waitFor(t, "mods.toast", 2)
	if toasts[0].payload["text"] != "a toast" || toasts[0].payload["timeout_ms"] != 4000 {
		t.Fatalf("toast %v", toasts[0].payload)
	}
	if toasts[1].payload["place"] != "bar" || toasts[1].payload["key"] != "checks" {
		t.Fatalf("bar %v", toasts[1].payload)
	}
	st := em.waitFor(t, "mods.status", 2)
	if st[1].payload["text"] != "false: "+render.ThemeNotDrawn {
		t.Fatalf("theme status %v", st[1].payload)
	}
	logs := em.waitFor(t, "mods.log", 2)
	if !logs[0].durable || logs[0].payload["text"] != "a log line" {
		t.Fatalf("log %v", logs[0])
	}
	if txt, _ := logs[1].payload["text"].(string); !strings.Contains(txt, `theme.set does not know the attribute "nope"`) {
		t.Fatalf("theme refusal %q", txt)
	}
	l := s.List()
	if len(l.Statuses) != 1 || l.Statuses[0].Text != "false: "+render.ThemeNotDrawn || len(l.Bar) != 1 || l.Theme == nil {
		t.Fatalf("list %+v", l)
	}
}

// MOD-70, MOD-71: panes open, list, refuse another plugin's id, close
// by the person; placed rows.
func TestPanesAndPlaced(t *testing.T) {
	src := `export const register = (on) => {
  on('command.run', { command: 'open' }, async ($, e, next) => {
    const r = await $.ui.open({ id: 'notes', title: 'Notes' })
    const p = await $.ui.place({ id: 'build' })
    const again = await $.ui.place({ id: 'build' })
    let refused = ''
    try { await $.ui.open({ id: 'x', focus: false }) } catch (err) { refused = err.message }
    return { text: JSON.stringify([r, await $.ui.panes(), p.requestId === again.requestId, refused]) }
  })
}`
	s, h, em := open(t, writeMod(t, "notes", src))
	ctx := context.Background()
	v, err := h.Dispatch(ctx, host.Event{Name: "command.run", Input: jsrt.NewObject("command", "open", "args", "")})
	if err != nil {
		t.Fatal(err)
	}
	text := jsrt.StringField(v, "text")
	want := `[{"isPlaced":true},[{"id":"notes","title":"Notes","isShown":true,"isFocused":false,"isPlaced":true}],true,"ui.open: focus is true or left out"]`
	if text != want {
		t.Fatalf("got  %s\nwant %s", text, want)
	}
	if p := em.waitFor(t, "mods.pane", 1)[0]; p.payload["op"] != "open" {
		t.Fatalf("pane event %v", p.payload)
	}
	if pl := em.waitFor(t, "mods.placed", 1); len(pl) != 1 || !pl[0].durable {
		t.Fatalf("placed %v", pl)
	}
	if err := s.PersonClose(ctx, "notes"); err != nil {
		t.Fatal(err)
	}
	if l := s.List(); len(l.Panes) != 0 {
		t.Fatalf("pane still open: %+v", l.Panes)
	}
}

// MOD-72: a ui.key hook that answers takes the key; one that passes
// lets it go on; mods.list publishes the hooked keys, sites and prompt
// events.
func TestKeysAndList(t *testing.T) {
	src := `export const register = (on) => {
  on('ui.key', { key: 'ctrl+x c' }, ($, e, next) => ({}))
  on('ui.key', { key: 'f2' }, ($, e, next) => next({ ...e, action: 'chat:newline' }))
  on('ui.render', { component: ['Spinner', 'ToolUse'] }, ($, e, next) => next(e))
  on('prompt.change', ($, e, next) => next(e))
}`
	s, _, _ := open(t, writeMod(t, "keys", src))
	s.KeyBound = 30 * time.Second // what the hooks answer, not how fast
	ctx := context.Background()
	r, err := s.UIEvent(ctx, render.UIEventParams{Kind: "key", Component: "Prompt", RequestID: "site:prompt", Key: "ctrl+x c"})
	if err != nil || !r.Taken {
		t.Fatalf("ctrl+x c: %+v %v", r, err)
	}
	r, _ = s.UIEvent(ctx, render.UIEventParams{Kind: "key", Component: "Prompt", RequestID: "site:prompt", Key: "f2", Action: "chat:submit"})
	if r.Taken || r.Action != "chat:newline" {
		t.Fatalf("f2: %+v", r)
	}
	l := s.List()
	if len(l.Keys) != 2 || l.Keys[0].Keys[0] != "ctrl+x c" {
		t.Fatalf("keys %+v", l.Keys)
	}
	if len(l.Sites) != 2 || l.Sites[0].Component != "Spinner" || l.Sites[1].Component != "ToolUse" || l.Sites[0].Plugin != "keys" {
		t.Fatalf("sites %+v", l.Sites)
	}
	if len(l.PromptEvents) != 1 || l.PromptEvents[0] != "prompt.change" {
		t.Fatalf("prompt events %+v", l.PromptEvents)
	}
	cands, _ := jsrt.FromJSON([]byte(`{"candidates":[{"id":"t1","text":"tip one"},{"id":"t2","text":"tip two"}]}`))
	tip, err := s.UIEvent(ctx, render.UIEventParams{Kind: "tip", Component: "Spinner", Event: cands})
	if err != nil || jsrt.StringField(tip.Result, "id") != "t1" {
		t.Fatalf("tip %+v %v", tip, err)
	}
	v, err := s.PromptEvent(ctx, "change", jsrt.NewObject("text", "hi", "cursor", float64(2), "origin", jsrt.NewObject("kind", "person")))
	if err != nil || jsrt.StringField(v, "text") != "hi" {
		t.Fatalf("prompt.change: %v %v", v, err)
	}
}

// MOD-73: a client call waits for mods.reply; none attached answers the
// documented "no surface" value.
func TestClientCall(t *testing.T) {
	src := `export const register = (on) => {
  on('command.run', async ($, e, next) => ({ text: JSON.stringify(await $.ui.copy({ text: 'x' })) }))
}`
	s, h, em := open(t, writeMod(t, "copy", src))
	ctx := context.Background()
	done := make(chan string, 1)
	go func() {
		v, _ := h.Dispatch(ctx, host.Event{Name: "command.run", Input: jsrt.NewObject("command", "copy", "args", "")})
		done <- jsrt.StringField(v, "text")
	}()
	call := em.waitFor(t, "mods.client_call", 1)[0]
	if call.payload["kind"] != "ui.copy" {
		t.Fatalf("call %v", call.payload)
	}
	if !s.Reply(call.payload["call_id"].(string), jsrt.NewObject("isCopied", true), "") {
		t.Fatal("reply not taken")
	}
	if got := <-done; got != `{"isCopied":true}` {
		t.Fatalf("copy answered %s", got)
	}
	render.Attached = func(context.Context, string) bool { return false }
	defer func() { render.Attached = nil }()
	v, _ := h.Dispatch(ctx, host.Event{Name: "command.run", Input: jsrt.NewObject("command", "copy", "args", "")})
	if got := jsrt.StringField(v, "text"); got != `{"isCopied":false,"reason":"no-surface"}` {
		t.Fatalf("no surface answered %s", got)
	}
}

// MOD-74: the hot-reload question and its answer row.
func TestHotReloadQuestion(t *testing.T) {
	s, _, em := open(t)
	got := make(chan string, 1)
	go func() {
		a, _ := s.AskHotReload(context.Background(), "/cfg/dev-mods/s", false)
		got <- a
	}()
	q := em.waitFor(t, "mods.hot_reload_question", 1)[0]
	if !q.durable {
		t.Fatal("the question is not durable")
	}
	id := q.payload["question_id"].(string)
	if !s.AnswerHotReload(id, render.HotReloadOn) || s.AnswerHotReload(id, render.HotReloadNotNow) {
		t.Fatal("first answer must win, later refused")
	}
	if a := <-got; a != render.HotReloadOn {
		t.Fatalf("answer %s", a)
	}
	n := em.waitFor(t, "mods.notice", 1)
	if n[0].payload["plugin"] != "Mods" || n[0].payload["text"] != "Turn on the mods Claude writes in this session? → Turn them on" {
		t.Fatalf("row %v", n[0].payload)
	}
}

// MOD-75: $.ui.mount in claude-code/testing: draw, find, press, read
// again, keepsBeneath, unmount.
func TestMountInPluginTest(t *testing.T) {
	spec := writeMod(t, "band", band)
	testSrc := `import { expect, test } from 'claude-code/testing'
const BAND = { plugin: 'band', component: 'AbovePrompt', requestId: 'band', props: {} }
test('the band hides on a press', async ($, on) => {
  const ui = await $.ui.mount({ ...BAND, surface: 'terminal' })
  expect((await ui.find({ type: 'Text', text: /Last/ }))?.text).toBe('Last turn')
  expect(await ui.keepsBeneath()).toBe(false)
  await ui.press({ key: 'Hide' })
  expect(await ui.find({ type: 'Button' })).toBeUndefined()
  expect(await ui.keepsBeneath()).toBe(true)
  await ui.unmount()
})
test('a mount needs a surface', async ($) => {
  await expect($.ui.mount(BAND)).rejects.toThrow('name the surface')
})
`
	file := filepath.Join(spec.Root, "band.test.tsx")
	if err := os.WriteFile(file, []byte(testSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := host.RunTestFile(context.Background(), spec, file, func(host.TestResult) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if !r.Pass {
			t.Fatalf("%s: %s", r.Name, r.Failure)
		}
	}
	if len(res) != 2 {
		t.Fatalf("ran %d tests", len(res))
	}
}

// MOD-76: an outer mod wrapping an inner mod's Button keeps the inner
// closure (the press runs in the inner mod); a Client module is shipped.
func TestWrappedHandlerAndClientModule(t *testing.T) {
	inner := writeMod(t, "inner", `export const register = (on) => {
  on('ui.render', { component: 'PromptHint' }, ($, e) => { const { Button } = $.ui.resolve(e); return <Button label="Go" onPress={() => $.ui.status('inner pressed')} /> })
}`)
	outer := writeMod(t, "outer", `export const register = (on) => {
  on('ui.render', { component: 'PromptHint' }, async ($, e, next) => { const { Box, Client } = $.ui.resolve(e); return <Box>{await next(e)}<Client key="spin" module="client/spin.js" /></Box> })
}`)
	_ = os.MkdirAll(filepath.Join(outer.Root, "client"), 0o755)
	_ = os.WriteFile(filepath.Join(outer.Root, "client", "spin.js"), []byte("export default (props, surface) => null\n"), 0o644)
	s, _, em := open(t, outer, inner)
	ctx := context.Background()
	r, err := s.Render(ctx, render.RenderParams{Component: "PromptHint"})
	if err != nil || r.Engine {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := s.UIEvent(ctx, render.UIEventParams{Kind: "press", Component: "PromptHint", Plugin: "inner", Element: "Go"}); err != nil {
		t.Fatal(err)
	}
	st := em.waitFor(t, "mods.status", 1)
	if st[0].payload["plugin"] != "inner" || st[0].payload["text"] != "inner pressed" {
		t.Fatalf("status %v", st[0].payload)
	}
	cm := em.waitFor(t, "mods.client_module", 1)
	if cm[0].payload["plugin"] != "outer" || cm[0].payload["module"] != "client/spin.js" || cm[0].payload["code"] == "" {
		t.Fatalf("client module %v", cm[0].payload)
	}
}

// MOD-78, MOD-76, MOD-69: $.ui.ask is a tool.call of AskUserQuestion a
// test's stub answers; an Input and a Select run their closures; $.audio
// on a terminal with no player.
func TestAskInputSelectAudio(t *testing.T) {
	spec := writeMod(t, "notes", `import { atom, read, update } from 'claude-code'
const list = atom({ plugin: 'notes', key: 'list' }, [])
export const register = (on) => {
  on('command.run', { command: 'pick' }, async ($, e) => ({ text: 'picked ' + await $.ui.ask('Which one?', ['Alpha', 'Beta']) }))
  on('command.run', { command: 'say' }, async ($, e) => {
    await $.audio.play({ asset: 'done.wav' })
    try { await $.audio.speak('hi'); return { text: 'spoke' } } catch (err) { return { text: err.message } }
  })
  on('ui.render', { component: 'Pane' }, async ($, e) => {
    const { Box, Text, Input, Select } = $.ui.resolve(e)
    const notes = await read($, list)
    return <Box>
      <Text key="count">{notes.length} notes</Text>
      <Input key="new" onSubmit={(v) => update($, list, (l) => [...l, v])} />
      <Select key="sort" options={[{ value: 'date', label: 'Date' }, { value: 'name', label: 'Name' }]} onSelect={(v) => update($, list, () => [v])} />
    </Box>
  })
}`)
	testSrc := `import { expect, test } from 'claude-code/testing'
test('ask', async ($, on) => {
  on('tool.call', (_, e) => ({ result: { answers: { [e.input.questions[0].question]: 'Beta' } } }))
  expect((await $.command.run({ command: 'pick', args: '' })).text).toBe('picked Beta')
})
test('input and select', async ($) => {
  const ui = await $.ui.mount({ plugin: 'notes', surface: 'terminal', component: 'Pane', requestId: 'notes', props: {} })
  await ui.input({ key: 'new', text: 'milk' })
  expect((await ui.find({ key: 'count' }))?.text).toBe('1 notes')
  await ui.select({ key: 'sort', value: 'name' })
  expect((await ui.find({ key: 'count' }))?.text).toBe('1 notes')
  await $.ui.input({ plugin: 'notes', key: 'new', text: 'eggs' })
  expect((await ui.find({ key: 'count' }))?.text).toBe('2 notes')
})
`
	file := filepath.Join(spec.Root, "notes.test.tsx")
	_ = os.WriteFile(file, []byte(testSrc), 0o644)
	res, err := host.RunTestFile(context.Background(), spec, file, func(host.TestResult) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if !r.Pass {
			t.Fatalf("%s: %s", r.Name, r.Failure)
		}
	}
	// In a session: no Ask wired (as in -p) is Claude Code's refusal.
	_, h, _ := open(t, spec)
	v, _ := h.Dispatch(context.Background(), host.Event{Name: "command.run", Input: jsrt.NewObject("command", "say", "args", "")})
	if got := jsrt.StringField(v, "text"); runtime.GOOS != "darwin" && got != "notes: $.audio.speak: no speech synthesizer on "+runtime.GOOS {
		t.Fatalf("speak: %q", got)
	}
}

// MOD-80: a ui.resolve hook restyles an element for every other plugin
// and withholds one (drawn as a fragment); a press on a restyled Button
// still runs the drawing plugin's closure; the hook's own plugin draws
// with the engine's table.
func TestResolveHooks(t *testing.T) {
	style := `export const register = (on) => {
  on('ui.resolve', async ($, e, next) => {
    const table = await next(e)
    return {
      ...table,
      Text: (p) => table.Text({ ...p, color: 'magenta' }),
      Button: (p) => table.Button({ ...p, label: '[' + p.label + ']' }),
      Link: undefined,
    }
  })
  on('ui.render', { component: 'StatusLine' }, ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>own</Text>
  })
}`
	band := `import { atom, read, update } from 'claude-code'
const n = atom({ plugin: 'band', key: 'n' }, 0)
export const register = (on) => {
  on('ui.render', { component: 'AbovePrompt' }, async ($, e) => {
    const { Box, Text, Button, Link } = $.ui.resolve(e)
    const count = await read($, n)
    return <Box><Text>count {String(count)}</Text><Link href="https://example.com">site</Link><Button key="inc" label="Inc" onPress={() => update($, n, (x) => x + 1)} /></Box>
  })
}`
	s, _, em := open(t, writeMod(t, "style", style), writeMod(t, "band", band))
	ctx := context.Background()
	r, err := s.Render(ctx, render.RenderParams{Component: "AbovePrompt", Plugin: "band", RequestID: "band"})
	if err != nil || r.Engine {
		t.Fatalf("band: %+v %v %v", r, err, em.of("mods.notice"))
	}
	j := treeJSON(t, r.Tree)
	if !strings.Contains(j, `"color":"magenta"`) || !strings.Contains(j, `"label":"[Inc]"`) || strings.Contains(j, `"Link"`) || !strings.Contains(j, `"site"`) {
		t.Fatalf("tree %s", j)
	}
	if _, err := s.UIEvent(ctx, render.UIEventParams{Kind: "press", Component: "AbovePrompt", Plugin: "band", RequestID: "band", Element: "inc"}); err != nil {
		t.Fatal(err)
	}
	em.waitFor(t, "mods.invalidate", 1)
	r2, _ := s.Render(ctx, render.RenderParams{Component: "AbovePrompt", Plugin: "band", RequestID: "band"})
	if j := treeJSON(t, r2.Tree); !strings.Contains(j, `"count ","1"`) {
		t.Fatalf("after the press %s", j)
	}
	own, _ := s.Render(ctx, render.RenderParams{Component: "StatusLine"})
	if j := treeJSON(t, own.Tree); strings.Contains(j, "magenta") {
		t.Fatalf("the hook's own plugin drew with its restyle: %s", j)
	}
}

// A $.state write while a drawing that read it is in flight: the stale
// answer is not kept, and clients are told to ask again (the band that
// never came back after a turn, live-captures §6).
func TestStateSetDuringDraw(t *testing.T) {
	src := `import { atom, read } from 'claude-code'
const a = atom({ plugin: 'slow', key: 'a' }, 0)
export const register = (on) => {
  on('ui.render', { component: 'AbovePrompt' }, async ($, e) => {
    const v = await read($, a)
    await $.clock.sleep(200)
    const { Text } = $.ui.resolve(e)
    return <Text>v{String(v)}</Text>
  })
}`
	s, _, em := open(t, writeMod(t, "slow", src))
	ctx := context.Background()
	go func() {
		time.Sleep(80 * time.Millisecond)
		s.OnStateSet(host.StateRef{Plugin: "slow", Key: "a"})
	}()
	before := len(em.of("mods.invalidate"))
	r, err := s.Render(ctx, render.RenderParams{Component: "AbovePrompt", Plugin: "slow", RequestID: "slow"})
	if err != nil || r.Engine {
		t.Fatalf("draw: %+v %v", r, err)
	}
	r2, _ := s.Render(ctx, render.RenderParams{Component: "AbovePrompt", Plugin: "slow", RequestID: "slow"})
	if r2.Cached {
		t.Fatal("the drawing made before the write was kept")
	}
	if len(em.of("mods.invalidate")) <= before {
		t.Fatal("no mods.invalidate for the stale drawing")
	}
}

// A host that loads its mods before it is bound (host.Sessions.Open,
// then Bind, as the daemon does): Bind tells clients the loaded set,
// with the sites its hooks draw.
func TestBindAfterLoad(t *testing.T) {
	em := &emitter{}
	s := render.NewSession("ses_b", em, nil, nil)
	h := host.New(host.Config{Session: host.SessionInfo{ID: "ses_b", Cwd: "/w", Surface: "terminal", IsInteractive: true, ConfigDir: t.TempDir()},
		Sink: s.Sink(), OnStateSet: s.OnStateSet, OnChange: s.OnChange})
	t.Cleanup(func() { s.Close(); h.Close() })
	if fails := h.Load(context.Background(), []host.ModSpec{writeMod(t, "band", band)}); len(fails) > 0 {
		t.Fatalf("load: %v", fails[0])
	}
	if n := len(em.of("mods.changed")); n != 0 {
		t.Fatalf("%d mods.changed before Bind", n)
	}
	s.Bind(h)
	got := em.waitFor(t, "mods.changed", 1)
	if j := treeJSON(t, got[0].payload); !strings.Contains(j, `"component":"AbovePrompt"`) {
		t.Fatalf("mods.changed %s", j)
	}
}

// D348-65: ui.offer fires before a prompt suggestion (place "prompt") as
// before an offer toast; a hook answering {isShown: false} declines it,
// and a matcher on place "toast" hears toasts only.
func TestUIOffer(t *testing.T) {
	src := `let quiet = false
export const register = (on) => {
  on('ui.offer', { place: 'toast' }, () => ({ isShown: false }))
  on('ui.offer', { id: 'prompt-suggestion' }, ($, e, next) => quiet ? { isShown: false } : next(e))
  on('command.run', () => { quiet = true; return { text: 'ok' } })
}`
	s, h, _ := open(t, writeMod(t, "offers", src))
	ctx := context.Background()
	offer := func(kind, place, id string) any {
		t.Helper()
		r, err := s.UIEvent(ctx, render.UIEventParams{Kind: "offer", Component: "prompt", Event: jsrt.NewObject("kind", kind, "place", place, "id", id)})
		if err != nil {
			t.Fatal(err)
		}
		v, _ := jsrt.Field(r.Result, "isShown")
		return v
	}
	if v := offer("upsell", "toast", "stash-hint"); v != false {
		t.Fatalf("toast offer: %v", v)
	}
	if v := offer("suggestion", "prompt", "prompt-suggestion"); v != true {
		t.Fatalf("suggestion before: %v", v)
	}
	if _, err := h.Dispatch(ctx, host.Event{Name: "command.run", Input: jsrt.NewObject("command", "quiet", "args", "")}); err != nil {
		t.Fatal(err)
	}
	if v := offer("suggestion", "prompt", "prompt-suggestion"); v != false {
		t.Fatalf("suggestion declined: %v", v)
	}
}
