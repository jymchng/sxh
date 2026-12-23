package application_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/mods/render"
	_ "github.com/sxh-io/sxh/internal/mods/wire"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// modPlugin writes a plugin whose hooks module is register.ts and
// returns its folder.
func modPlugin(t *testing.T, name, register string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	for p, body := range map[string]string{
		".claude-plugin/plugin.json": `{"name":"` + name + `","version":"0.1.0"}`,
		"hooks/hooks.json":           `{"modules":["./register.ts"]}`,
		"hooks/register.ts":          register,
	} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func modSession(t *testing.T, app *application.Services, dirs ...string) *session.Session {
	t.Helper()
	sess, err := app.SessionCreateWith(context.Background(), application.CreateOptions{
		Name: "mods", WorkspacePath: filepath.Join(t.TempDir(), "ws"),
		Config: map[string]string{"plugin_dirs": strings.Join(dirs, "\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func modsWaitTurn(t *testing.T, app *application.Services, sid, tid string) *turn.Turn {
	t.Helper()
	var got *turn.Turn
	waitForApp(t, 10*time.Second, "turn finished", func() bool {
		tr, err := app.TurnGet(context.Background(), sid, tid)
		got = tr
		return err == nil && tr.Status.Terminal()
	})
	return got
}

func lastUserText(req providers.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role != providers.RoleUser {
			continue
		}
		var b strings.Builder
		for _, blk := range m.Blocks {
			if tb, ok := blk.(providers.TextBlock); ok {
				b.WriteString(tb.Text)
				b.WriteString("\n")
			}
		}
		return b.String()
	}
	return ""
}

func itemTexts(t *testing.T, app *application.Services, sid string, typ conversation.ItemType) []string {
	t.Helper()
	items, err := app.ConversationList(context.Background(), sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		if it.Type == typ {
			var c struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(it.Content, &c)
			out = append(out, c.Text)
		}
	}
	return out
}

// MOD-40, MOD-42: a prompt.submit rewrite reaches the transcript and the
// request; session.start ran before it (its $.state is read).
func TestModsPromptSubmitRewriteAndContext(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}}, fake.TextStep{Chunks: []string{"ok"}})
	dir := modPlugin(t, "suffix", `
export const register = on => {
  on('session.start', async ($, e, next) => { await $.state.set({ plugin: 'suffix', key: 'started' }, 'yes'); return next(e) })
  on('prompt.submit', async ($, e, next) => {
    const { value: started } = await $.state.get({ plugin: 'suffix', key: 'started' })
    if (e.text.startsWith('DROP')) return { drop: 'not today' }
    return next({ ...e, text: e.text + ' [suffixed ' + started + ']', context: ['extra context from mod'] })
  })
}`)
	sess := modSession(t, app, dir)
	ctx := context.Background()
	tr, err := app.TurnSubmit(ctx, sess.ID, "SUFFIX hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	if got := userMessages(t, app, sess.ID); len(got) != 1 || got[0] != "SUFFIX hi [suffixed yes]" {
		t.Fatalf("transcript = %q; rows %q", got, itemTexts(t, app, sess.ID, conversation.System))
	}
	reqs := f.Requests()
	if len(reqs) == 0 {
		t.Fatal("no request")
	}
	wire := lastUserText(reqs[len(reqs)-1])
	if !strings.Contains(wire, "SUFFIX hi [suffixed yes]") || !strings.Contains(wire, "extra context from mod") {
		t.Fatalf("request user message = %q", wire)
	}
	if _, err := app.TurnSubmit(ctx, sess.ID, "DROP me", ""); err == nil || !strings.Contains(err.Error(), "Prompt dropped by a hook: not today") {
		t.Fatalf("drop: %v", err)
	}
	if got := userMessages(t, app, sess.ID); len(got) != 1 {
		t.Fatalf("a dropped prompt entered the transcript: %q", got)
	}
}

// MOD-44, MOD-45: turn.step chunks rewritten by a hook are what the loop
// records; turn.complete hears the answer and its text other than the
// answer is shown beneath it.
func TestModsTurnStepAndComplete(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"hello ", "world"}})
	dir := modPlugin(t, "upper", `
export const register = on => {
  on('turn.step', async function* ($, e, next) {
    for await (const c of next(e)) {
      yield c.kind === 'text' ? { ...c, text: c.text.toUpperCase() } : c
    }
  })
  on('turn.complete', async ($, e, next) => {
    const r = await next(e)
    return { ...r, text: 'heard ' + e.answer + ' (' + e.reason + ')' }
  })
}`)
	sess := modSession(t, app, dir)
	tr, err := app.TurnSubmit(context.Background(), sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	got := itemTexts(t, app, sess.ID, conversation.AssistantMessage)
	if len(got) != 1 || got[0] != "HELLO WORLD" {
		t.Fatalf("assistant = %q; rows %q", got, itemTexts(t, app, sess.ID, conversation.System))
	}
	waitForApp(t, 5*time.Second, "turn.complete note", func() bool {
		for _, s := range itemTexts(t, app, sess.ID, conversation.System) {
			if s == "heard HELLO WORLD (answer)" {
				return true
			}
		}
		return false
	})
}

// MOD-46: prompt.compose adds a section and prompt.section rewrites one;
// the request's system prompt carries both.
func TestModsPromptComposeAndSection(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	dir := modPlugin(t, "compose", `
export const register = on => {
  on('prompt.compose', async ($, e, next) => {
    const r = await next(e)
    return { sections: [...r.sections, { id: 'mine', text: '\n# Mine\nALWAYS SAY MOO\n', scope: 'session' }] }
  })
  on('prompt.section', async ($, e, next) => e.name === 'mine' ? next({ ...e, text: e.text.replace('MOO', 'MOO TWICE') }) : next(e))
}`)
	sess := modSession(t, app, dir)
	tr, err := app.TurnSubmit(context.Background(), sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	reqs := f.Requests()
	if len(reqs) == 0 || !strings.Contains(reqs[0].System, "ALWAYS SAY MOO TWICE") {
		t.Fatalf("system prompt lacks the mod's section")
	}
}

func modsEvents(t *testing.T, app *application.Services, sid, typ string) []map[string]any {
	t.Helper()
	return eventsOf(t, app, sid, typ)
}

func writeDevMod(t *testing.T, dir, name, register string) {
	t.Helper()
	modPluginAt(t, filepath.Join(dir, name), name, register)
}

func modPluginAt(t *testing.T, dir, name, register string) {
	t.Helper()
	for p, body := range map[string]string{
		".claude-plugin/plugin.json": `{"name":"` + name + `","version":"0.1.0"}`,
		"hooks/hooks.json":           `{"modules":["./register.ts"]}`,
		"hooks/register.ts":          register,
	} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func hasNotice(evs []map[string]any, plugin, text string) bool {
	for _, e := range evs {
		if e["plugin"] == plugin && e["text"] == text {
			return true
		}
	}
	return false
}

const devModSource = `
export const register = on => {
  on('prompt.submit', ($, e, next) => next({ ...e, text: e.text + ' [dev]' }))
}`

// MOD-48: in auto mode the first write under the dev-mods folder turns
// mods on without asking: the row and a turn that tells the model; the
// mod then hears the next prompt. Since 2.1.347 the routine "This mod is
// now loaded." row stays out of the transcript (D347-70).
func TestModsDevModsAutoMode(t *testing.T) {
	user := t.TempDir()
	app := newServicesWith(t, func(c *config.Config) { c.Extensions.UserDir = user })
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"a"}}, fake.TextStep{Chunks: []string{"b"}}, fake.TextStep{Chunks: []string{"c"}})
	ctx := context.Background()
	sess, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: "dev", WorkspacePath: filepath.Join(t.TempDir(), "ws"),
		Config: map[string]string{"permission_mode": "auto"}})
	if err != nil {
		t.Fatal(err)
	}
	dir := app.ModsArmDevMods(ctx, sess.ID)
	if dir != filepath.Join(user, "dev-mods", sess.ID) {
		t.Fatalf("dev-mods dir = %q", dir)
	}
	writeDevMod(t, dir, "hello", devModSource)
	waitForApp(t, 10*time.Second, "the notice turn", func() bool {
		for _, r := range f.Requests() {
			if strings.Contains(lastUserText(r), "The permission mode turned on mod hot-reloading for this session") {
				return true
			}
		}
		return false
	})
	evs := modsEvents(t, app, sess.ID, "mods.notice")
	if !hasNotice(evs, "Mods", "In this permission mode the mods Claude writes turn on without asking.") || hasNotice(evs, "hello", "This mod is now loaded.") {
		t.Fatalf("notices = %v", evs)
	}
	waitForApp(t, 10*time.Second, "session idle", func() bool {
		s, err := app.SessionGet(ctx, sess.ID)
		return err == nil && s.Status == session.Idle
	})
	tr, err := app.TurnSubmit(ctx, sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	if got := userMessages(t, app, sess.ID); got[len(got)-1] != "hi [dev]" {
		t.Fatalf("transcript = %q", got)
	}
}

// MOD-49: in default mode the first write asks; "on" loads the mods and
// starts the notice turn.
func TestModsDevModsAskInDefaultMode(t *testing.T) {
	user := t.TempDir()
	app := newServicesWith(t, func(c *config.Config) { c.Extensions.UserDir = user })
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"a"}}, fake.TextStep{Chunks: []string{"b"}})
	ctx := context.Background()
	sess, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: "dev", WorkspacePath: filepath.Join(t.TempDir(), "ws"),
		Config: map[string]string{"permission_mode": "default"}})
	if err != nil {
		t.Fatal(err)
	}
	dir := app.ModsArmDevMods(ctx, sess.ID)
	writeDevMod(t, dir, "hello", devModSource)
	var qid string
	waitForApp(t, 10*time.Second, "the question", func() bool {
		evs := modsEvents(t, app, sess.ID, "mods.hot_reload_question")
		if len(evs) == 1 {
			qid, _ = evs[0]["question_id"].(string)
		}
		return qid != ""
	})
	if !render.Get(sess.ID).AnswerHotReload(qid, render.HotReloadOn) {
		t.Fatal("the question is not open")
	}
	waitForApp(t, 10*time.Second, "the notice turn", func() bool {
		for _, r := range f.Requests() {
			if strings.Contains(lastUserText(r), "The person enabled mod hot-reloading for this session") {
				return true
			}
		}
		return false
	})
	if evs := modsEvents(t, app, sess.ID, "mods.notice"); !hasNotice(evs, "Mods", "Turn on the mods Claude writes in this session? → Turn them on") || hasNotice(evs, "hello", "This mod is now loaded.") {
		t.Fatalf("notices = %v", evs)
	}
}

// MOD-50..MOD-53: the session, model, prompt and turn nouns answer from
// the engine.
func TestModsSessionModelPromptNouns(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"first answer"}}, fake.TextStep{Chunks: []string{"positive"}},
		fake.TextStep{Chunks: []string{"second answer"}})
	dir := modPlugin(t, "probe", `
export const register = on => {
  on('turn.complete', async ($, e, next) => {
    const r = await next(e)
    if (e.answer !== 'first answer') return r
    const id = await $.session.id()
    const msgs = await $.session.messages()
    const turns = await $.session.turns()
    const surfaces = await $.session.surfaces()
    const red = await $.session.redact('key sk-ant-abcdefghijklmnop here')
    const label = await $.model.classify('I love it', ['positive', 'negative'])
    await $.prompt.submit({ text: 'from the mod' })
    return { ...r, text: [id.length > 0, msgs.length, msgs[0].text, turns, surfaces.length, red, label].join('|') }
  })
}`)
	sess := modSession(t, app, dir)
	ctx := context.Background()
	tr, err := app.TurnSubmit(ctx, sess.ID, "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	want := "true|2|hello|1|1|key [REDACTED] here|positive"
	defer func() {
		if t.Failed() {
			t.Logf("rows %q notices %v", itemTexts(t, app, sess.ID, conversation.System), modsEvents(t, app, sess.ID, "mods.notice"))
		}
	}()
	waitForApp(t, 10*time.Second, "the probe's note", func() bool {
		for _, s := range itemTexts(t, app, sess.ID, conversation.System) {
			if s == want {
				return true
			}
		}
		return false
	})
	waitForApp(t, 10*time.Second, "the mod's prompt", func() bool {
		got := userMessages(t, app, sess.ID)
		return len(got) == 2 && got[1] == "from the mod"
	})
}

// MOD-54, MOD-55: session.state follows the turn, session.receive may
// consume a delivery, prompt.context adds a block the model reads.
func TestModsSessionEvents(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"two"}})
	dir := modPlugin(t, "watch", `
const seen = []
export const register = on => {
  on('session.state', ($, e, next) => { seen.push(e.status); return next(e) })
  on('session.receive', ($, e, next) => e.text.startsWith('SWALLOW') ? { consumed: 'swallowed' } : next(e))
  on('prompt.context', async ($, e, next) => {
    const r = await next(e)
    return { blocks: [...r.blocks, { name: 'mine', text: 'CONTEXT FROM MOD' }] }
  })
  on('turn.complete', async ($, e, next) => {
    const r = await next(e)
    return { ...r, text: 'states ' + seen.join(',') }
  })
}`)
	sess := modSession(t, app, dir)
	ctx := context.Background()
	tr, err := app.TurnSubmit(ctx, sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	reqs := f.Requests()
	found := false
	for _, m := range reqs[0].Messages {
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && strings.Contains(tb.Text, "CONTEXT FROM MOD") {
				found = true
			}
		}
	}
	if !found && !strings.Contains(reqs[0].System, "CONTEXT FROM MOD") {
		t.Fatal("prompt.context's block is not in the request")
	}
	waitForApp(t, 10*time.Second, "state notes", func() bool {
		for _, s := range itemTexts(t, app, sess.ID, conversation.System) {
			if strings.HasPrefix(s, "states busy") {
				return true
			}
		}
		return false
	})
	if _, err := app.EnqueueInput(ctx, sess.ID, "SWALLOW this", application.SourceMessage, nil); !errors.Is(err, application.ErrModsConsumed) {
		t.Fatalf("consumed delivery: %v", err)
	}
	if got := userMessages(t, app, sess.ID); len(got) != 1 {
		t.Fatalf("a consumed delivery entered: %q", got)
	}
}

// MOD-130: /clear (session.create {cleared_from}) keeps the mods loaded:
// session.end with reason "clear", $.state reset, no second
// session.start, and the mods serve the new session.
func TestModsClearMovesHost(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"two"}})
	dir := modPlugin(t, "clearer", `
let starts = 0
const ends = []
export const register = on => {
  on('session.start', ($, e, next) => { starts++; return next(e) })
  on('session.end', ($, e, next) => { ends.push(e.reason + ':' + (e.sessionId ? 'id' : '')); return next(e) })
  on('turn.complete', async ($, e, next) => {
    const r = await next(e)
    const { value } = await $.state.get({ plugin: 'clearer', key: 'seen' })
    await $.state.set({ plugin: 'clearer', key: 'seen' }, 'yes')
    return { ...r, text: 'starts ' + starts + ' ends ' + ends.join(',') + ' state ' + (value === undefined ? 'none' : value) + ' session ' + (await $.session.id()).slice(0, 4) }
  })
}`)
	a := modSession(t, app, dir)
	ctx := context.Background()
	tr, err := app.TurnSubmit(ctx, a.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, a.ID, tr.ID)
	cfg := app.ClearedConfig(ctx, a.ID, nil)
	if cfg["plugin_dirs"] != dir {
		t.Fatalf("cleared config: %v", cfg)
	}
	b, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: "b", WorkspacePath: a.WorkspacePath, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	app.SessionCleared(ctx, a.ID, b.ID)
	tr, err = app.TurnSubmit(ctx, b.ID, "again", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, b.ID, tr.ID)
	var notes []string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		notes = itemTexts(t, app, b.ID, conversation.System)
		done := false
		for _, s := range notes {
			if strings.HasPrefix(s, "starts ") {
				done = true
			}
		}
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	want := "starts 1 ends clear:id state none"
	ok := false
	for _, s := range notes {
		if strings.HasPrefix(s, want) {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("notes = %q, want %q", notes, want)
	}
}

// MOD-132: loading the plugin-authoring skill offers the secret scan
// (an MCP-named tool, so deferred behind ToolSearch), announced under
// the plugin-authoring server.
func TestModsScanSecretsOffered(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"two"}}, fake.TextStep{Chunks: []string{"three"}})
	sess := modSession(t, app)
	ctx := context.Background()
	offered := func(i int) bool {
		for _, d := range f.Requests()[i].Tools {
			if d.Name == application.ScanSecretsTool {
				return true
			}
		}
		return false
	}
	tr, err := app.TurnSubmit(ctx, sess.ID, "one", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	if offered(0) {
		t.Fatal("offered before the skill loaded")
	}
	app.ModsArmDevMods(ctx, sess.ID)
	tr, err = app.TurnSubmit(ctx, sess.ID, "two", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	// The user ran the skill: its prompt goes out first, the scan is
	// offered from the request after it (2.1.354).
	if offered(1) {
		t.Fatal("offered with the skill's own prompt")
	}
	tr, err = app.TurnSubmit(ctx, sess.ID, "three", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	if !offered(2) {
		var names []string
		for _, d := range f.Requests()[2].Tools {
			names = append(names, d.Name)
		}
		t.Fatalf("not offered after the skill loaded: %v", names)
	}
	if sv := app.ModsToolServers(ctx, sess.ID); len(sv) != 1 || sv[0].Name != "plugin-authoring" ||
		sv[0].Instructions != "Tools registered by the cc-plugin-plugin-authoring plugin through $.tool.register." {
		t.Fatalf("servers: %+v", sv)
	}
}

// TestModsOpenAndExit: the mods load when a client attaches, before any
// prompt (session.start runs), and end with the client's exit reason
// when the last client leaves; the next attach loads them again
// (MOD-133).
func TestModsOpenAndExit(t *testing.T) {
	user := t.TempDir()
	t.Setenv("SXH_EXTENSIONS_USER_DIR", user)
	app := newServicesWith(t, nil)
	dir := modPlugin(t, "lifer", `
export const register = on => {
  on('session.start', async ($, e, next) => {
    await $.store.set('log', ((await $.store.get('log')) ?? '') + 'start;')
    return next(e)
  })
  on('session.end', async ($, e, next) => {
    await $.store.set('log', ((await $.store.get('log')) ?? '') + e.reason + ';')
    return next(e)
  })
}`)
	a := modSession(t, app, dir)
	ctx := context.Background()
	waitLog := func(want string) {
		t.Helper()
		var got string
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			files, _ := filepath.Glob(filepath.Join(user, "plugins", "store", "lifer*.json"))
			got = ""
			for _, f := range files {
				b, _ := os.ReadFile(f)
				var v struct{ Log string }
				_ = json.Unmarshal(b, &v)
				got = v.Log
			}
			if got == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("log %q, want %q", got, want)
	}
	if _, err := app.SessionAttach(ctx, a.ID, "c1", "controller", attachment.Admin); err != nil {
		t.Fatal(err)
	}
	app.ModsLoad(ctx, a.ID) // session.attach {load_mods}
	waitLog("start;")
	if _, err := app.SessionDetach(ctx, a.ID, "c1"); err != nil {
		t.Fatal(err)
	}
	app.ModsClientExit(ctx, a.ID, "prompt_input_exit")
	waitLog("start;prompt_input_exit;")
	if _, err := app.SessionAttach(ctx, a.ID, "c2", "controller", attachment.Admin); err != nil {
		t.Fatal(err)
	}
	app.ModsLoad(ctx, a.ID)
	waitLog("start;prompt_input_exit;start;")
}

// TestModsMentionAndOffer: prompt.mention rewrites what an "@" mention
// attaches (a deny drops it, context is added) and agent.offer keeps a
// type out of the listing (MOD-135).
func TestModsMentionAndOffer(t *testing.T) {
	app := newServicesWith(t, nil, application.NewAgentsModule())
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	dir := modPlugin(t, "seams", `
export const register = on => {
  on('prompt.mention', async ($, e, next) => {
    if (e.path.endsWith('secret.txt')) return { deny: 'private' }
    const r = await next(e)
    return { ...r, context: [...(r.context ?? []), 'MENTIONED ' + r.type + ' ' + e.mention] }
  })
  on('agent.offer', ($, e, next) => e.agent === 'Explore' ? { isOffered: false } : next(e))
}`)
	a := modSession(t, app, dir)
	if err := os.MkdirAll(a.WorkspacePath, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(a.WorkspacePath, "open.txt"), []byte("OPEN-TEXT\n"), 0o644)
	_ = os.WriteFile(filepath.Join(a.WorkspacePath, "secret.txt"), []byte("SECRET-TEXT\n"), 0o644)
	ctx := context.Background()
	tr, err := app.TurnSubmit(ctx, a.ID, "look at @open.txt and @secret.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, a.ID, tr.ID)
	raw, _ := json.Marshal(f.Requests()[0])
	body := string(raw)
	for _, want := range []string{"OPEN-TEXT", "MENTIONED file open.txt"} {
		if !strings.Contains(body, want) {
			t.Errorf("request lacks %q", want)
		}
	}
	if strings.Contains(body, "SECRET-TEXT") {
		t.Error("a denied mention was attached")
	}
	if strings.Contains(body, "- Explore:") || !strings.Contains(body, "- general-purpose:") {
		t.Errorf("agent.offer: the listing still offers Explore (or lists nothing): %s", body[:min(len(body), 3000)])
	}
}

// TestModsAttachment: prompt.attachment rewrites a notice the engine
// injects, or leaves it out (MOD-136).
func TestModsAttachment(t *testing.T) {
	app := newServicesWith(t, nil, application.NewAgentsModule())
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	dir := modPlugin(t, "attach", `
export const register = on => {
  on('prompt.attachment', async ($, e, next) => {
    if (e.type === 'agent_listing_delta' && e.origin.kind === 'engine') return { text: null }
    return next(e)
  })
}`)
	a := modSession(t, app, dir)
	ctx := context.Background()
	tr, err := app.TurnSubmit(ctx, a.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, a.ID, tr.ID)
	raw, _ := json.Marshal(f.Requests()[0])
	if strings.Contains(string(raw), "Available agent types for the Agent tool") {
		t.Error("the agent listing was not left out")
	}
	if !strings.Contains(string(raw), "Today's date is") {
		t.Error("a notice no hook left out is missing")
	}
}

// TestModsAppendCallRegister: $.session.append's user row reaches the
// model as Claude Code's note, its named row reads back by name;
// $.agent.register's type is listed as "(Tools: All tools)"; $.agent.call
// runs a tool as the main loop's call (MOD-138).
func TestModsAppendCallRegister(t *testing.T) {
	prev := render.Attached // no client is attached: the box calls answer at once
	render.Attached = func(context.Context, string) bool { return false }
	t.Cleanup(func() { render.Attached = prev })
	user := t.TempDir()
	t.Setenv("SXH_EXTENSIONS_USER_DIR", user)
	app := newServicesWith(t, nil, application.NewAgentsModule())
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	dir := modPlugin(t, "nb", `
export const register = on => {
  on('session.start', async ($, e, next) => {
    const a = await $.session.append({ message: { type: 'user', content: [{ type: 'text', text: 'NOTE-ONE' }] } })
    const b = await $.session.append({ message: { type: 'system', name: 'nb.recap', content: [{ type: 'text', text: 'RECAP' }], data: { n: 1 } } })
    const c = await $.session.append({ message: { type: 'system', content: [] } }).catch(err => String(err))
    const r = await $.agent.register({ name: 'runner', description: 'Runs things', prompt: 'You run.' }).catch(err => ({ agent: String(err) }))
    const read = await $.agent.call({ tool: 'Read', input: { file_path: e.cwd + '/hello.txt' } }).catch(err => ({ text: String(err) }))
    const rows = await $.session.messages({ name: 'nb.recap' }).catch(err => String(err))
    const box = await $.prompt.read()
    const filled = await $.prompt.fill({ text: 'x' })
    const painted = await $.prompt.paint({ text: 'x', decorations: [] })
    const bad = await $.prompt.fill({ text: 'x', mode: 'over' }).catch(err => 'refused')
    const load = await $.session.load({ messages: [] }).catch(err => String(err))
    await $.store.set('box', JSON.stringify({ box, filled, painted, bad, load }))
    await $.store.set('out', JSON.stringify({ a: !!a.uuid, b: b.message.name, c, r: r.agent, d: typeof r.dispose, read: read.text, rows: rows.length }))
    return next(e)
  })
}`)
	a := modSession(t, app, dir)
	if err := os.MkdirAll(a.WorkspacePath, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(a.WorkspacePath, "hello.txt"), []byte("HELLO-FILE\n"), 0o644)
	ctx := context.Background()
	tr, err := app.TurnSubmit(ctx, a.ID, "go", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, a.ID, tr.ID)
	raw, _ := json.Marshal(f.Requests()[0])
	body := string(raw)
	if !strings.Contains(body, `Note from the nb plugin, not from the user:\nNOTE-ONE`) {
		t.Errorf("the note is not in the request")
	}
	if !strings.Contains(body, "- nb:runner: Runs things (Tools: All tools)") {
		t.Errorf("the registered agent is not listed")
	}
	files, _ := filepath.Glob(filepath.Join(user, "plugins", "store", "nb*.json"))
	if len(files) != 1 {
		t.Fatalf("store: %v; rows %q", files, itemTexts(t, app, a.ID, conversation.System))
	}
	b, _ := os.ReadFile(files[0])
	var st struct{ Out, Box string }
	_ = json.Unmarshal(b, &st)
	if want := `{"box":{"text":"","cursor":0},"filled":{"isFilled":false,"refusal":"no_composer","text":"","cursor":0},"painted":{"isPainted":false,"text":"","cursor":0},"bad":"refused","load":"Error: nb: $.session.load: refused: no terminal draws this session"}`; st.Box != want {
		t.Errorf("prompt box with no terminal:\n%s\nwant\n%s", st.Box, want)
	}
	for _, want := range []string{`"a":true`, `"b":"nb.recap"`, `a notice that is not one text block`, `"r":"nb:runner"`, `"d":"function"`, `HELLO-FILE`, `"rows":1`} {
		if !strings.Contains(st.Out, want) {
			t.Errorf("out %s lacks %s", st.Out, want)
		}
	}
}

// TestModsAppendMidTurn: a user row appended while a turn runs reaches the
// turn's next request as a system message after the tool results, as
// Claude Code 2.1.341 sends it (live) (MOD-138).
func TestModsAppendMidTurn(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: []byte(`{"file_path":"a.txt"}`)}, fake.TextStep{Chunks: []string{"done"}})
	dir := modPlugin(t, "mid", `
export const register = on => {
  let steps = 0
  on('turn.step', async function* ($, e, next) {
    // While the first request streams: the row waits for the second,
    // after the tool's result (tool.call is the engine's, which this
    // package's tests run without).
    if (++steps === 1) await $.session.append({ message: { type: 'user', content: [{ type: 'text', text: 'MID-NOTE' }] } })
    return yield* next(e)
  })
}`)
	ws := filepath.Join(t.TempDir(), "ws")
	a, err := app.SessionCreateWith(context.Background(), application.CreateOptions{Name: "mid", WorkspacePath: ws,
		Config: map[string]string{"plugin_dirs": dir, "permission_mode": "bypassPermissions"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tr, err := app.TurnSubmit(ctx, a.ID, "read it", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, a.ID, tr.ID)
	reqs := f.Requests()
	if len(reqs) < 2 {
		t.Fatalf("requests: %d", len(reqs))
	}
	first, _ := json.Marshal(reqs[0])
	second, _ := json.Marshal(reqs[1])
	if strings.Contains(string(first), "MID-NOTE") {
		t.Error("the note reached the request before the call")
	}
	if !strings.Contains(string(second), `Note from the mid plugin, not from the user:\nMID-NOTE`) || strings.Contains(string(second), `<system-reminder>\nNote from the mid`) {
		t.Errorf("the note is not a bare system text in the next request")
	}
}

// TestModsAgentRegisterBareName: a name in BareAgentNames goes without the
// prefix to the first plugin that registers it; another plugin's is
// prefixed; any other name, a shipped one included, is prefixed as
// Claude Code 2.1.341 does (live) (MOD-139).
func TestModsAgentRegisterBareName(t *testing.T) {
	application.BareAgentNames["left-to-plugins"] = true
	t.Cleanup(func() { delete(application.BareAgentNames, "left-to-plugins") })
	app := newServicesWith(t, nil)
	a := modSession(t, app)
	ctx := context.Background()
	spec := func(n string) map[string]any { return map[string]any{"name": n, "description": "d", "prompt": "p"} }
	for _, c := range []struct{ plugin, short, want string }{
		{"one", "left-to-plugins", "left-to-plugins"},
		{"one", "left-to-plugins", "left-to-plugins"}, // re-registered by its owner
		{"two", "left-to-plugins", "two:left-to-plugins"},
		{"one", "Explore", "one:Explore"},
	} {
		got, _, err := app.ModsAgentRegister(ctx, a.ID, c.plugin, spec(c.short))
		if err != nil || got != c.want {
			t.Errorf("%s registers %s: %q, %v; want %q", c.plugin, c.short, got, err, c.want)
		}
	}
}

// 22:57: a prompt.submit hook reads the submission's image with
// $.prompt.media, by the id e.attachments lists it under.
func TestModsPromptMedia(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	dir := modPlugin(t, "reader", `
export const register = on => {
  on('prompt.submit', async ($, e, next) => {
    const a = e.attachments[0]
    const m = await $.prompt.media({ id: a.id })
    const gone = await $.prompt.media({ id: 'nope' })
    return next({ ...e, text: e.text + ' [' + [a.type, m.mediaType, m.size, m.base64, m.next, gone.deny].join('|') + ']' })
  })
}`)
	sess := modSession(t, app, dir)
	tr, err := app.TurnSubmitWith(context.Background(), application.SubmitOptions{SessionID: sess.ID, Input: "see",
		Images: []turn.InputImage{{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString([]byte("PNGDATA"))}}})
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	want := "see [image|image/png|7|" + base64.StdEncoding.EncodeToString([]byte("PNGDATA")) + "||no prompt.submit in flight carries an attachment under that id]"
	if got := userMessages(t, app, sess.ID); len(got) != 1 || got[0] != want {
		t.Fatalf("transcript = %q, want %q; rows %q", got, want, itemTexts(t, app, sess.ID, conversation.System))
	}
}
