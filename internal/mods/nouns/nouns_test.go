package nouns

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

type sink struct {
	mu    sync.Mutex
	lines []string
}

func (s *sink) Notice(p, t string) { s.mu.Lock(); s.lines = append(s.lines, p+": "+t); s.mu.Unlock() }
func (s *sink) Debug(string)       {}
func (s *sink) Stderr(string)      {}

// modSession is a host whose one mod is src, in a workspace folder.
type modSession struct {
	h   *host.Host
	cwd string
	cfg string
}

func newSession(t *testing.T, mods map[string]string) *modSession {
	t.Helper()
	base := t.TempDir()
	s := &modSession{cwd: filepath.Join(base, "ws"), cfg: filepath.Join(base, "cfg")}
	_ = os.MkdirAll(s.cwd, 0o755)
	_ = os.MkdirAll(s.cfg, 0o755)
	s.h = host.New(host.Config{Session: host.SessionInfo{ID: "s1", Cwd: s.cwd, Surface: "terminal", IsInteractive: true, ConfigDir: s.cfg}, Sink: &sink{}})
	t.Cleanup(s.h.Close)
	var specs []host.ModSpec
	for name, src := range mods {
		root := filepath.Join(base, "mods", name)
		_ = os.MkdirAll(filepath.Join(root, "hooks"), 0o755)
		if err := os.WriteFile(filepath.Join(root, "hooks", "register.ts"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		specs = append(specs, host.ModSpec{Name: name, Root: root, Module: filepath.Join(root, "hooks", "register.ts"), Tier: host.TierUser, Provenance: name + "@inline", Source: host.SourcePluginDir})
	}
	if fails := s.h.Load(context.Background(), specs); len(fails) > 0 {
		t.Fatalf("load: %v", fails[0])
	}
	if err := s.h.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

// run raises command.run {command} and returns the answer's text.
func (s *modSession) run(t *testing.T, command, args string) string {
	t.Helper()
	e := CommandRunInput(command, args, jsrt.NewObject("kind", "composer"), false, 80)
	r, err := s.h.Dispatch(context.Background(), host.Event{Name: "command.run", Input: e, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		return RunCommandCore(ctx, s.h, "s1", e)
	}})
	if err != nil {
		t.Fatal(err)
	}
	return jsrt.StringField(r, "text")
}

const probe = `
export const register = (on) => {
  on('command.run', { command: 'p' }, async ($, e) => {
    const out = await (async () => {
      switch (e.args) {
        case 'fs': {
          await $.fs.write('sub/a.txt', 'hello\n')
          const t = await $.fs.read('sub/a.txt')
          const part = await $.fs.read('sub/a.txt', { offset: 1, length: 3 })
          const b = await $.fs.read('sub/a.txt', { as: 'bytes' })
          const st = await $.fs.stat('sub/a.txt')
          const ls = await $.fs.list('sub')
          const ex = [await $.fs.exists('sub/a.txt'), await $.fs.exists('nope')]
          const claim = await $.fs.write('sub/b.txt', 'x', { ifVersion: 0 })
          const again = await $.fs.write('sub/b.txt', 'y', { ifVersion: 0 })
          await $.fs.copy('sub/a.txt', 'sub/c.txt')
          await $.fs.rename('sub/c.txt', 'sub/d.txt')
          await $.fs.remove('sub/d.txt')
          const gone = await $.fs.stat('sub/d.txt').catch((x) => x.message)
          return { t, part, b, kind: st.kind, size: st.size, v: st.version > 0, ls: ls.map((x) => x.name + ':' + x.kind), ex, claim: claim.isSet, again: again.isSet, gone }
        }
        case 'proc': {
          const r = await $.process.run(['sh', '-c', 'echo out; echo err >&2; exit 3'])
          const pieces = []
          for await (const p of $.process.spawn({ argv: ['printf', 'abc'] })) pieces.push(p.text)
          const env = await $.process.hookEnv()
          const { token } = await $.process.open({ argv: ['cat'] })
          await $.process.send({ token, text: 'ping' })
          await $.process.end({ token })
          const piece = await $.process.read({ token })
          const exit = await $.process.read({ token })
          const bad = await $.process.run(['/no/such/thing']).catch((x) => x.message)
          return { code: r.exitCode, out: r.stdout, err: r.stderr, pieces: pieces.join(''), env: [env.CLAUDECODE, env.CLAUDE_CODE_SESSION_ID, typeof env.CLAUDE_PLUGIN_DATA], piece: piece.text, exit, bad }
        }
        case 'env': {
          await $.env.set('SXH_MODS_TEST_VAR', 'v1')
          const v = await $.env.get('SXH_MODS_TEST_VAR')
          const launch = await $.env.set('HOME', 'x')
          return { v, launch }
        }
        case 'settings': {
          const all = await $.settings.read()
          const user = await $.settings.read({ source: 'user' })
          const one = await $.settings.read({ key: 'model' })
          return { all, user, one }
        }
        case 'reg': {
          const t = await $.tool.register({ name: 'echo', description: 'Echoes.', inputSchema: { type: 'object', properties: { text: { type: 'string' } } } })
          const c = await $.command.register({ name: 'hello', description: 'Says hi.' })
          return { tool: t.tool, command: c.command, dispose: typeof t.dispose }
        }
        case 'vcs': {
          const copy = await $.vcs.detect({ path: '.' })
          const st = await $.vcs.status({ path: '.' })
          const d = await $.vcs.diff({ path: '.', vcs: 'git', base: 'head' })
          return { vcs: copy && copy.vcs, changes: st.changes.map((c) => c.path + ':' + c.state), files: d.files.map((f) => f.path) }
        }
        default:
          if (e.args.startsWith('http ')) {
            const r = await $.http.fetch(e.args.slice(5), { method: 'POST', body: 'b', headers: { 'x-a': '1' } })
            const refused = await $.http.fetch('http://127.0.0.1:9/nothing').catch((x) => x.message)
            const pieces = []
            const st = $.http.stream(e.args.slice(5))
            for await (const p of st) pieces.push(p.text)
            const fin = await st.result
            return { status: r.status, ok: r.ok, text: r.text, h: r.headers['x-b'], refused, pieces: pieces.join(''), fin: fin.status }
          }
          return 'unknown'
      }
    })()
    return { text: JSON.stringify(out) }
  })
}
`

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return m
}

func TestFsNoun(t *testing.T) {
	s := newSession(t, map[string]string{"probe": probe})
	got := decode(t, s.run(t, "p", "fs"))
	want := map[string]any{"t": "hello\n", "part": "ell", "b": map[string]any{"base64": "aGVsbG8K"}, "kind": "file", "size": 6.0, "v": true,
		"ex": []any{true, false}, "claim": true, "again": false, "gone": "$.fs.stat(sub/d.txt) failed: ENOENT"}
	for k, v := range want {
		gb, _ := json.Marshal(got[k])
		wb, _ := json.Marshal(v)
		if string(gb) != string(wb) {
			t.Errorf("%s = %s, want %s", k, gb, wb)
		}
	}
	if ls, _ := json.Marshal(got["ls"]); string(ls) != `["a.txt:file"]` {
		t.Errorf("ls = %s", ls)
	}
	if fi, err := os.Stat(filepath.Join(s.cwd, "sub", "b.txt")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("a new file is its owner's alone: %v %v", fi.Mode(), err)
	}
}

func TestFsHooksGuardCalls(t *testing.T) {
	guard := `export const register = (on) => {
  on('fs.write', ($, e, next) => e.path.endsWith('.env') ? { deny: 'no .env' } : next(e))
  on('fs.read', ($, e, next) => e.path === 'answered.txt' ? { value: 'from the hook' } : next(e))
}`
	s := newSession(t, map[string]string{"guard": guard, "probe": `export const register = (on) => {
  on('command.run', { command: 'p' }, async ($, e) => {
    const denied = await $.fs.write('.env', 'x').catch((x) => x.message)
    const answered = await $.fs.read('answered.txt')
    await $.fs.write('a.env.txt', 'x')
    const removed = await $.fs.remove('.env').catch((x) => x.message)
    return { text: JSON.stringify({ denied, answered, removed }) }
  })
}`})
	got := decode(t, s.run(t, "p", ""))
	if got["denied"] != "probe: $.fs.write: no .env" {
		t.Errorf("denied = %v", got["denied"])
	}
	if got["answered"] != "from the hook" {
		t.Errorf("answered = %v", got["answered"])
	}
	if got["removed"] != "probe: $.fs.remove: no .env" {
		t.Errorf("removed = %v (remove raises fs.write beneath it)", got["removed"])
	}
}

func TestProcessNoun(t *testing.T) {
	s := newSession(t, map[string]string{"probe": probe})
	got := decode(t, s.run(t, "p", "proc"))
	if got["code"] != 3.0 || got["out"] != "out\n" || got["err"] != "err\n" || got["pieces"] != "abc" || got["piece"] != "ping" {
		t.Errorf("got %v", got)
	}
	if b, _ := json.Marshal(got["env"]); string(b) != `["1","s1","string"]` {
		t.Errorf("hookEnv = %s", b)
	}
	if b, _ := json.Marshal(got["exit"]); string(b) != `{"exit":{"code":0,"signal":null}}` {
		t.Errorf("exit = %s", b)
	}
	if got["bad"] != "$.process.run(/no/such/thing) failed: ENOENT" {
		t.Errorf("bad = %v", got["bad"])
	}
}

func TestEnvNoun(t *testing.T) {
	t.Setenv("SXH_MODS_TEST_VAR", "")
	s := newSession(t, map[string]string{"probe": probe})
	got := decode(t, s.run(t, "p", "env"))
	if got["v"] != "v1" || os.Getenv("SXH_MODS_TEST_VAR") != "v1" {
		t.Errorf("got %v", got)
	}
	if l, _ := got["launch"].(map[string]any); l["deny"] == nil {
		t.Errorf("HOME is launch-only: %v", got["launch"])
	}
}

func TestSettingsNoun(t *testing.T) {
	s := newSession(t, map[string]string{"probe": probe})
	_ = os.WriteFile(filepath.Join(s.cfg, "settings.json"), []byte(`{"model":"opus","permissions":{"allow":["Read"]}}`), 0o644)
	_ = os.MkdirAll(filepath.Join(s.cwd, ".claude"), 0o755)
	_ = os.WriteFile(filepath.Join(s.cwd, ".claude", "settings.json"), []byte(`{"model":"sonnet","permissions":{"allow":["Bash"]}}`), 0o644)
	got := decode(t, s.run(t, "p", "settings"))
	b, _ := json.Marshal(got)
	if string(b) != `{"all":{"model":"sonnet","permissions":{"allow":["Read","Bash"]}},"one":"sonnet","user":{"model":"opus","permissions":{"allow":["Read"]}}}` {
		t.Errorf("got %s", b)
	}
}

func TestRegisterToolAndCommand(t *testing.T) {
	s := newSession(t, map[string]string{"probe": probe})
	got := decode(t, s.run(t, "p", "reg"))
	if got["tool"] != "mcp__probe__echo" || got["command"] != "hello" || got["dispose"] != "function" {
		t.Errorf("got %v", got)
	}
	if tl := ModTools(s.h); len(tl) != 1 || tl[0].Name != "mcp__probe__echo" {
		t.Errorf("ModTools = %v", tl)
	}
	rc, ok := ModCommand(s.h, "hello")
	if !ok {
		t.Fatal("hello not registered")
	}
	// A run no hook answers says how to answer it.
	if out := s.run(t, "hello", ""); out != NoCommandAnswerText(s.h, rc) || !strings.Contains(out, "probe registered /hello but no answer came back") {
		t.Errorf("out = %q", out)
	}
	r, _ := RunModTool(context.Background(), s.h, jsrt.NewObject("tool", "mcp__probe__echo"), host.Origin{})
	if jsrt.StringField(r, "text") != NoAnswerText("probe", "mcp__probe__echo") {
		t.Errorf("RunModTool = %v", r)
	}
}

func TestModToolResultShape(t *testing.T) {
	if p := ModToolResultProblem("mcp__probe__echo", jsrt.NewObject("result", "echo: ping")); p != "" {
		t.Error(p)
	}
	if p := ModToolResultProblem("t", jsrt.NewObject("result", []any{jsrt.NewObject("type", "text", "text", "x")})); p != "" {
		t.Error(p)
	}
	p := ModToolResultProblem("mcp__probe__echo", jsrt.NewObject("result", jsrt.NewObject("echoed", "x")))
	if !strings.HasPrefix(p, "tool.run step resolved mcp__probe__echo with a result that does not match its output shape: [") ||
		!strings.Contains(p, `"code": "invalid_union"`) || !strings.Contains(p, "expected string") || !strings.Contains(p, "expected undefined") {
		t.Errorf("problem = %s", p)
	}
}

func TestHTTPNoun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-B", "2")
		_, _ = w.Write([]byte("got " + r.Method + " " + r.Header.Get("X-A")))
	}))
	defer srv.Close()
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("NO_PROXY", "127.0.0.1")
	s := newSession(t, map[string]string{"probe": probe})
	got := decode(t, s.run(t, "p", "http "+srv.URL))
	if got["status"] != 200.0 || got["ok"] != true || got["text"] != "got POST 1" || got["h"] != "2" || got["pieces"] != "got GET " || got["fin"] != 200.0 {
		t.Errorf("got %v", got)
	}
	if got["refused"] != "$.http.fetch(http://127.0.0.1:9/nothing) failed: ECONNREFUSED: ECONNREFUSED: Unable to connect. Is the computer able to access the url?" {
		t.Errorf("refused = %v", got["refused"])
	}
}

func TestVcsNoun(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	s := newSession(t, map[string]string{"probe": probe})
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = s.cwd
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	_ = os.WriteFile(filepath.Join(s.cwd, "new.txt"), []byte("a\nb\n"), 0o644)
	got := decode(t, s.run(t, "p", "vcs"))
	b, _ := json.Marshal(got)
	if string(b) != `{"changes":["new.txt:untracked"],"files":["new.txt"],"vcs":"git"}` {
		t.Errorf("got %s", b)
	}
}
