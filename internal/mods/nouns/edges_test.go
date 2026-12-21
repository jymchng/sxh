package nouns

import (
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// edges runs each case of a mod and returns what it resolved to, or
// "ERR: <message>" for a rejection.
const edgesHead = `
const run = async (cases) => {
  const out = {}
  for (const [k, f] of Object.entries(cases)) {
    try { const v = await f(); out[k] = v === undefined ? 'undefined' : v } catch (x) { out[k] = 'ERR: ' + (x && x.message) }
  }
  return out
}
export const register = (on) => {
  on('command.run', { command: 'e' }, async ($, e) => ({ text: JSON.stringify(await run(CASES($, e))) }))
}
`

func runEdges(t *testing.T, s *modSession, args ...string) map[string]any {
	t.Helper()
	return decode(t, s.run(t, "e", strings.Join(args, " ")))
}

func edgesMod(cases string) string { return "const CASES = ($, e) => (" + cases + ")\n" + edgesHead }

// check compares the named results; a want starting with "~" is a
// substring.
func check(t *testing.T, got map[string]any, want map[string]string) {
	t.Helper()
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w := want[k]
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(got[k])
		g := strings.TrimSuffix(buf.String(), "\n")
		if s, ok := got[k].(string); ok {
			g = s
		}
		if sub, ok := strings.CutPrefix(w, "~"); ok {
			if !strings.Contains(g, sub) {
				t.Errorf("%s = %s, want it to hold %q", k, g, sub)
			}
		} else if g != w {
			t.Errorf("%s = %s, want %s", k, g, w)
		}
	}
}

func dumpEdges(t *testing.T, got map[string]any) {
	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b, _ := json.Marshal(got[k])
		t.Logf("%s => %s", k, b)
	}
}

const fsEdges = `{
  readMissing: () => $.fs.read('nope.txt'),
  readDir: () => $.fs.read('d'),
  readBadAs: () => $.fs.read('d/a.md', { as: 'xml' }),
  readBadOffset: () => $.fs.read('d/a.md', { offset: -1 }),
  readHugeLength: () => $.fs.read('d/a.md', { length: 1e12 }),
  readPastEnd: () => $.fs.read('d/a.md', { offset: 1000 }),
  readNoPath: () => $.fs.read(),
  writeNoData: () => $.fs.write('x.txt'),
  writeBadData: () => $.fs.write('x.txt', 5),
  writeBadB64: () => $.fs.write('x.txt', { base64: '!!!' }),
  writeBytes: () => $.fs.write('bytes.bin', { base64: 'AAEC' }).then(() => $.fs.read('bytes.bin', { as: 'bytes' })),
  writeStale: async () => { const st = await $.fs.stat('d/a.md'); return (await $.fs.write('d/a.md', 'new', { ifVersion: st.version + 1 })).isSet },
  writeFresh: async () => { const st = await $.fs.stat('d/a.md'); return (await $.fs.write('d/a.md', 'see @inc.md\n', { ifVersion: st.version })).isSet },
  writeIntoFile: () => $.fs.write('d/a.md/x.txt', 'x'),
  removeMissing: () => $.fs.remove('gone.txt'),
  removeDirFull: () => $.fs.remove('full'),
  removeDirRec: () => $.fs.remove('full2', { recursive: true }).then(() => 'removed'),
  renameMissing: () => $.fs.rename('missing.txt', 'b.txt'),
  renameOverDir: () => $.fs.rename('d/a.md', 'd'),
  renameNoTo: () => $.fs.rename('d/a.md'),
  copyMissing: () => $.fs.copy('missing.txt', 'c.txt'),
  copyDir: () => $.fs.copy('d', 'e'),
  copyOk: () => $.fs.copy('d/inc.md', 'copy.md').then(() => $.fs.read('copy.md')),
  listMissing: () => $.fs.list('nope'),
  listFile: () => $.fs.list('d/a.md'),
  listDir: () => $.fs.list('d').then((l) => l.map((x) => x.name + ':' + x.kind).sort()),
  statDir: () => $.fs.stat('d').then((s) => s.kind + ':' + s.size),
  statLink: () => $.fs.stat('link.md', { resolve: true }).then((s) => [s.kind, s.isLink, typeof s.realPath]),
  statMissing: () => $.fs.stat('missing'),
  existsDir: () => $.fs.exists('d'),
  ancNoNames: () => $.fs.ancestors({}),
  ancBadName: () => $.fs.ancestors({ names: ['../x.md'] }),
  ancNotMd: () => $.fs.ancestors({ names: ['x.txt'] }),
  ancOf: () => $.fs.ancestors({ names: ['a.md'], of: 'd/deep/f.txt', below: '.' }).then((l) => l.map((x) => x.name + '|' + x.content.replace(/\n/g, ' ') + '|' + x.parts.length)),
  ancOutside: () => $.fs.ancestors({ names: ['a.md'], of: 'd/deep/f.txt', below: 'elsewhere' }),
  ancCwd: () => $.fs.ancestors({ names: ['CLAUDE.md'] }).then((l) => l.map((x) => x.content.replace(/\n/g, ' '))),
}`

func TestFsEdges(t *testing.T) {
	s := newSession(t, map[string]string{"edge": edgesMod(fsEdges)})
	for p, text := range map[string]string{
		"d/a.md": "A\n", "d/inc.md": "included @nested.md\n", "d/nested.md": "nested\n", "d/deep/f.txt": "f",
		"d/deep/a.md": "deep A\n", "full/x": "x", "full2/y/z": "z",
		"CLAUDE.md": "top @d/inc.md\n```\n@d/a.md\n```\n@missing.md @CLAUDE.md\n",
	} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(s.cwd, p)), 0o755)
		_ = os.WriteFile(filepath.Join(s.cwd, p), []byte(text), 0o644)
	}
	_ = os.Symlink(filepath.Join(s.cwd, "d", "inc.md"), filepath.Join(s.cwd, "link.md"))
	check(t, runEdges(t, s), map[string]string{
		"ancBadName":     "ERR: edge: $.fs.ancestors: \"../x.md\" is no relative .md file name",
		"ancCwd":         "[\"top @d/inc.md ``` @d/a.md ``` @missing.md @CLAUDE.md   included @nested.md   nested \"]",
		"ancNoNames":     "ERR: edge: $.fs.ancestors: takes { names }, a list of .md file names",
		"ancNotMd":       "ERR: edge: $.fs.ancestors: \"x.txt\" is no relative .md file name",
		"ancOf":          "[\"a.md|see @inc.md   included @nested.md   nested |3\",\"a.md|deep A |1\"]",
		"ancOutside":     "[]",
		"copyDir":        "ERR: $.fs.copy(d) failed: EISDIR",
		"copyMissing":    "ERR: $.fs.copy(missing.txt) failed: ENOENT",
		"copyOk":         "included @nested.md\n",
		"existsDir":      "true",
		"listDir":        "[\"a.md:file\",\"deep:dir\",\"inc.md:file\",\"nested.md:file\"]",
		"listFile":       "ERR: $.fs.list(d/a.md) failed: ENOTDIR",
		"listMissing":    "ERR: $.fs.list(nope) failed: ENOENT",
		"readBadAs":      "ERR: edge: $.fs.read: as is \"text\" or \"bytes\", not \"xml\"",
		"readBadOffset":  "ERR: edge: $.fs.read: offset is a whole number of bytes, at least 0",
		"readDir":        "ERR: $.fs.read(d) failed: EISDIR",
		"readHugeLength": "ERR: edge: $.fs.read: length is at most 4194304 bytes",
		"readMissing":    "ERR: $.fs.read(nope.txt) failed: ENOENT",
		"readNoPath":     "ERR: edge: $.fs.read: takes a path",
		"readPastEnd":    "",
		"removeDirFull":  "ERR: $.fs.remove(full) failed: ENOTEMPTY",
		"removeDirRec":   "ERR: $.fs.remove(full2) failed: ENOTEMPTY",
		"removeMissing":  "ERR: $.fs.remove(gone.txt) failed: ENOENT",
		"renameMissing":  "ERR: $.fs.rename(missing.txt) failed: ENOENT",
		"renameNoTo":     "ERR: edge: $.fs.rename: takes (from, to)",
		"renameOverDir":  "ERR: $.fs.rename(d) failed: EISDIR",
		"statDir":        "dir:0",
		"statLink":       "[\"file\",true,\"string\"]",
		"statMissing":    "ERR: $.fs.stat(missing) failed: ENOENT",
		"writeBadB64":    "ERR: edge: $.fs.write: base64 does not decode",
		"writeBadData":   "ERR: edge: $.fs.write: data is a text, or bytes as { base64 }",
		"writeBytes":     "{\"base64\":\"AAEC\"}",
		"writeFresh":     "true",
		"writeIntoFile":  "ERR: $.fs.write(d/a.md/x.txt) failed: ENOTDIR",
		"writeNoData":    "ERR: edge: $.fs.write: data is a text, or bytes as { base64 }",
		"writeStale":     "false",
	})
}

const procEdges = `{
  runNoArgv: () => $.process.run([]),
  runBadArgv: () => $.process.run(['sh', 5]),
  runNotArray: () => $.process.run('ls'),
  runInit: () => $.process.run(['sh', '-c', 'pwd; echo $SXH_EDGE; cat'], { cwd: 'sub', env: { SXH_EDGE: 'env-ok' }, stdin: 'from stdin' }).then((r) => [r.exitCode, r.stdout.replace(/^.*\/sub\n/, 'SUB\n'), r.isStdoutTruncated]),
  runTimeout: () => $.process.run(['sleep', '5'], { timeoutMs: 50 }),
  runKilled: () => $.process.run(['sh', '-c', 'kill -TERM $$']).then((r) => r.exitCode),
  runGit: () => $.process.run(['git', '--version']).then((r) => r.exitCode),
  spawnNoObj: async () => { for await (const p of $.process.spawn(['ls'])) {} },
  spawnBad: async () => { for await (const p of $.process.spawn({ argv: ['/no/such/bin'] })) {} },
  spawnInput: async () => { const t = []; for await (const p of $.process.spawn({ argv: ['cat'], input: 'fed' })) t.push(p.stream + ':' + p.text); return t },
  spawnResult: async () => { const st = $.process.spawn({ argv: ['sh', '-c', 'echo a; echo b >&2; exit 2'] }); const t = []; for await (const p of st) t.push(p.stream); const r = await st.result; return [t.sort(), r] },
  openBad: () => $.process.open({ argv: [] }),
  openMissing: () => $.process.open({ argv: ['/no/such/bin'] }),
  sendUnknown: () => $.process.send({ token: 'nope', text: 'x' }),
  sendNoText: () => $.process.send({ token: 'nope' }),
  sendBadB64: () => $.process.send({ token: 'nope', base64: '!!' }),
  signalBad: () => $.process.signal({ token: 'nope', signal: 'SIGFOO' }),
  readUnknown: () => $.process.read({ token: 'nope' }),
  closeUnknown: () => $.process.close({ token: 'nope' }),
  held: async () => {
    const { token } = await $.process.open({ argv: ['cat'] })
    await $.process.send({ token, base64: 'aGk=' })
    const p = await $.process.read({ token, as: 'bytes' })
    await $.process.end({ token })
    const closedSend = await $.process.send({ token, text: 'late' }).catch((x) => x.message)
    const exit = await $.process.read({ token })
    const after = await $.process.signal({ token, signal: 'SIGTERM' }).catch((x) => x.message)
    return [p, closedSend, exit, after]
  },
  heldSignal: async () => {
    const { token } = await $.process.open({ argv: ['sleep', '30'] })
    await $.process.signal({ token, signal: 'SIGKILL', to: 'group' })
    const r = await $.process.read({ token })
    return r
  },
  heldBad: async () => {
    const { token } = await $.process.open({ argv: ['cat'] })
    const r = []
    for (const f of [() => $.process.send({ token }), () => $.process.send({ token, base64: '!!' }), () => $.process.signal({ token, signal: 'SIGFOO' })]) r.push(await f().catch((x) => x.message))
    await $.process.close({ token })
    return r
  },
  heldClose: async () => {
    const { token } = await $.process.open({ argv: ['sleep', '30'] })
    await $.process.close({ token })
    return $.process.read({ token }).catch((x) => x.message)
  },
}`

func TestProcessEdges(t *testing.T) {
	s := newSession(t, map[string]string{"edge": edgesMod(procEdges)})
	_ = os.MkdirAll(filepath.Join(s.cwd, "sub"), 0o755)
	check(t, runEdges(t, s), map[string]string{
		"closeUnknown": "ERR: edge: $.process.close: the token is no child this load holds open",
		"held":         "[{\"base64\":\"aGk=\",\"stream\":\"stdout\"},\"edge: $.process.send: the child's input is closed\",{\"exit\":{\"code\":0,\"signal\":null}},\"edge: $.process.signal: the token is no child this load holds open\"]",
		"heldBad":      "[\"edge: $.process.send: takes { token, text } or { token, base64 }\",\"edge: $.process.send: base64 does not decode\",\"edge: $.process.signal: \\\"SIGFOO\\\" is no signal this call sends\"]",
		"heldClose":    "edge: $.process.read: the token is no child this load holds open",
		"heldSignal":   "{\"exit\":{\"code\":null,\"signal\":\"SIGKILL\"}}",
		"openBad":      "ERR: edge: $.process.open: takes an argument vector: argv[0] the executable",
		"openMissing":  "ERR: $.process.open(/no/such/bin) failed: ENOENT",
		"readUnknown":  "ERR: edge: $.process.read: the token is no child this load holds open",
		"runBadArgv":   "ERR: edge: $.process.run: argv holds strings only",
		"runGit":       "0",
		"runInit":      "[0,\"SUB\\nenv-ok\\nfrom stdin\",false]",
		"runKilled":    "143",
		"runNoArgv":    "ERR: edge: $.process.run: takes an argument vector: argv[0] the executable",
		"runNotArray":  "ERR: edge: $.process.run: takes an argument vector: argv[0] the executable",
		"runTimeout":   "ERR: $.process.run(sleep) failed: ETIMEDOUT: still running after 50 ms",
		"sendBadB64":   "ERR: edge: $.process.send: the token is no child this load holds open",
		"sendNoText":   "ERR: edge: $.process.send: the token is no child this load holds open",
		"sendUnknown":  "ERR: edge: $.process.send: the token is no child this load holds open",
		"signalBad":    "ERR: edge: $.process.signal: the token is no child this load holds open",
		"spawnBad":     "ERR: $.process.spawn(/no/such/bin) failed: ENOENT",
		"spawnInput":   "[\"stdout:fed\"]",
		"spawnNoObj":   "ERR: edge: $.process.spawn: takes { argv, cwd, env, input }",
		"spawnResult":  "[[\"stderr\",\"stdout\"],{\"code\":2,\"signal\":null}]",
	})
}

const httpEdges = `{
  noURL: () => $.http.fetch(5),
  badScheme: () => $.http.fetch('ftp://x/y'),
  badBody: () => $.http.fetch(e.args + '/echo', { method: 'POST', body: { base64: '!!' } }),
  auth: () => $.http.fetch(e.args + '/echo', { auth: 'anthropic' }),
  streamAuth: async () => { for await (const p of $.http.stream(e.args + '/echo', { auth: 'anthropic' })) {} },
  streamBadURL: async () => { for await (const p of $.http.stream('nope')) {} },
  streamNoURL: async () => { for await (const p of $.http.stream()) {} },
  echo: () => $.http.fetch(e.args + '/echo', { method: 'put', headers: { 'X-A': '1' }, body: { base64: 'aGVsbG8=' }, timeoutMs: 5000 }).then((r) => [r.status, r.ok, r.text, r.headers['x-seen']]),
  gzip: () => $.http.fetch(e.args + '/echo', { method: 'POST', body: 'zipped', compress: true }).then((r) => r.text),
  deflate: () => $.http.fetch(e.args + '/echo', { method: 'POST', body: 'flat', compress: { encoding: 'deflate' } }).then((r) => r.text),
  redirect: () => $.http.fetch(e.args + '/redir', { headers: { 'X-A': '1' } }).then((r) => [r.status, r.text]),
  manual: () => $.http.fetch(e.args + '/redir', { redirect: 'manual' }).then((r) => [r.status, r.headers.location]),
  loop: () => $.http.fetch(e.args + '/loop'),
  big: () => $.http.fetch(e.args + '/big'),
  bigStream: async () => { for await (const p of $.http.stream(e.args + '/big')) {} },
  head: () => $.http.fetch(e.args + '/big', { method: 'HEAD' }).then((r) => r.status),
  slow: () => $.http.fetch(e.args + '/slow', { timeoutMs: 50 }),
  status: () => $.http.fetch(e.args + '/missing').then((r) => [r.status, r.ok]),
  streamBytes: async () => { const t = []; const st = $.http.stream(e.args + '/echo', { method: 'POST', body: 'b' }, { as: 'bytes' }); for await (const p of st) t.push(p.base64); return [t.join(''), (await st.result).status] },
  refusedStream: async () => { for await (const p of $.http.stream('http://127.0.0.1:9/x')) {} },
  socket: () => $.http.fetch('http://unix/echo', { socketPath: SOCK }).then((r) => r.text),
}`

func TestHTTPEdges(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		var body io.Reader = r.Body
		switch r.Header.Get("Content-Encoding") {
		case "gzip":
			body, _ = gzip.NewReader(r.Body)
		case "deflate":
			body = flateReader(r.Body)
		}
		b, _ := io.ReadAll(body)
		w.Header().Set("X-Seen", r.Header.Get("X-A"))
		_, _ = io.WriteString(w, r.Method+" "+string(b))
	})
	mux.HandleFunc("/redir", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/echo", http.StatusFound) })
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "99999999")
		w.WriteHeader(200)
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("NO_PROXY", "127.0.0.1")
	sock := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	us := &http.Server{Handler: mux}
	go func() { _ = us.Serve(ln) }()
	defer us.Close()
	s := newSession(t, map[string]string{"edge": strings.Replace(edgesMod(httpEdges), "const CASES", "const SOCK = "+strconv.Quote(sock)+"\nconst CASES", 1)})
	got := runEdges(t, s, srv.URL)
	for k, v := range got {
		if str, ok := v.(string); ok {
			got[k] = strings.ReplaceAll(str, srv.URL, "URL")
		}
	}
	check(t, got, map[string]string{
		"auth":          "ERR: edge: $.http.fetch: auth names a credential of an Anthropic account; this session has none",
		"badBody":       "ERR: edge: $.http.fetch: body is a text, or bytes as { base64 }",
		"badScheme":     "ERR: edge: $.http.fetch: \"ftp://x/y\" is no http or https URL",
		"big":           "ERR: $.http.fetch(URL/big) failed: the response is over the 4194304-byte limit",
		"bigStream":     "ERR: $.http.fetch(URL/big) failed: the response is over the 4194304-byte limit",
		"deflate":       "POST flat",
		"echo":          "[200,true,\"PUT hello\",\"1\"]",
		"gzip":          "POST zipped",
		"head":          "200",
		"loop":          "ERR: $.http.fetch(URL/loop) failed: ERR_TOO_MANY_REDIRECTS: more than 5 redirects",
		"manual":        "[302,\"/echo\"]",
		"noURL":         "ERR: edge: $.http.fetch: takes (url, init)",
		"redirect":      "[200,\"GET \"]",
		"refusedStream": "ERR: $.http.fetch(http://127.0.0.1:9/x) failed: ECONNREFUSED: ECONNREFUSED: Unable to connect. Is the computer able to access the url?",
		"slow":          "ERR: $.http.fetch(URL/slow) failed: ETIMEDOUT: The operation timed out.",
		"socket":        "GET ",
		"status":        "[404,false]",
		"streamAuth":    "ERR: edge: $.http.stream: auth names a credential of an Anthropic account; this session has none",
		"streamBadURL":  "ERR: edge: $.http.stream: \"nope\" is no http or https URL",
		"streamBytes":   "[\"UE9TVCBi\",200]",
		"streamNoURL":   "ERR: edge: $.http.stream: takes (url, init)",
	})
}

func flateReader(r io.Reader) io.Reader { return flate.NewReader(r) }

const vcsEdges = `{
  noPath: () => $.vcs.detect({}),
  notObj: () => $.vcs.status('x'),
  detect: () => $.vcs.detect({ path: '.' }).then((d) => [d.vcs, d.branch, d.mainRoot, d.defaultBranch]),
  detectOutside: () => $.vcs.detect({ path: OUT }),
  diffOther: () => $.vcs.diff({ path: '.', vcs: 'hg' }),
  diffOutside: () => $.vcs.diff({ path: OUT }),
  diffDefault: () => $.vcs.diff({ path: '.', base: 'default' }),
  diff: () => $.vcs.diff({ path: '.', paths: ['a.txt', 'b.txt', 'bin.dat'] }).then((d) => d.files.map((f) => [f.path, f.added, f.removed, f.isBinary, f.isUntracked, typeof f.patch])),
  diffStat: () => $.vcs.diff({ path: '.', isStatOnly: true }).then((d) => d.files.map((f) => f.path + ':' + ('patch' in f))),
  statusOther: () => $.vcs.status({ path: '.', vcs: 'hg' }),
  statusOutside: () => $.vcs.status({ path: OUT }),
  status: () => $.vcs.status({ path: '.' }).then((s) => [s.changes.map((c) => c.path + ':' + c.state).sort(), s.unpublished]),
  isoBadName: () => $.vcs.isolate({ name: '../x' }),
  isoAgent: () => $.vcs.isolate({ name: 'agent-1' }),
  isoOutside: () => $.vcs.isolate({ name: 'w1', from: OUT }),
  isolate: async () => {
    const w = await $.vcs.isolate({ name: 'w1' })
    const again = await $.vcs.isolate({ name: 'w1' })
    const list = await $.vcs.list({ path: '.' })
    await $.fs.write(w.path + '/dirty.txt', 'x')
    const kept = await $.vcs.release({ path: w.path })
    const st = await $.vcs.status({ path: w.path })
    const gone = await $.vcs.release({ path: w.path, isDiscard: true })
    const notMine = await $.vcs.release({ path: '.' })
    return [w.branch, again.branch === w.branch, list.length, list.some((l) => l.branch === 'worktree-w1'), kept, st.changes.length, gone, notMine]
  },
  isoTaken: async () => { await $.fs.write('.claude/worktrees/w2/x', 'x'); return $.vcs.isolate({ name: 'w2' }) },
}`

func TestVcsEdges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	out := t.TempDir()
	s := newSession(t, map[string]string{"edge": strings.Replace(edgesMod(vcsEdges), "const CASES", "const OUT = "+strconv.Quote(out)+"\nconst CASES", 1)})
	gitDo := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-c", "user.email=a@b", "-c", "user.name=a"}, args...)...)
		cmd.Dir = s.cwd
		if o, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, o)
		}
	}
	gitDo("init", "-q", "-b", "main")
	_ = os.WriteFile(filepath.Join(s.cwd, "a.txt"), []byte("1\n2\n"), 0o644)
	_ = os.WriteFile(filepath.Join(s.cwd, "gone.txt"), []byte("g\n"), 0o644)
	gitDo("add", ".")
	gitDo("commit", "-q", "-m", "x")
	_ = os.WriteFile(filepath.Join(s.cwd, "a.txt"), []byte("1\n3\n4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(s.cwd, "b.txt"), []byte("new"), 0o644)
	_ = os.WriteFile(filepath.Join(s.cwd, "bin.dat"), []byte{0, 1, 2}, 0o644)
	_ = os.Remove(filepath.Join(s.cwd, "gone.txt"))
	got := runEdges(t, s)
	check(t, got, map[string]string{
		"detect":        "[\"git\",\"main\",null,null]",
		"detectOutside": "null",
		"diff":          "[[\"a.txt\",2,1,false,false,\"string\"],[\"b.txt\",1,0,false,true,\"undefined\"],[\"bin.dat\",0,0,true,true,\"undefined\"]]",
		"diffDefault":   "{\"unknown\":\"the repository names no default branch\"}",
		"diffOther":     "{\"unknown\":null}",
		"diffOutside":   "{\"unknown\":\"not in a Git working copy\"}",
		"diffStat":      "[\"a.txt:false\",\"gone.txt:false\",\"b.txt:false\",\"bin.dat:false\"]",
		"isoAgent":      "{\"deny\":\"\\\"agent-1\\\" has the form of an agent's working copy\"}",
		"isoBadName":    "{\"deny\":\"\\\"../x\\\" is no name for a working copy\"}",
		"isoOutside":    "{\"deny\":\"the folder is in no Git working copy\"}",
		"isoTaken":      "{\"deny\":\"the name \\\"w2\\\" is taken\"}",
		"isolate":       "[\"worktree-w1\",true,2,true,{\"kept\":\"it holds changes not committed\"},1,{\"isReleased\":true},{\"kept\":\"the engine removes only a working copy it made on this mod's own isolate\"}]",
		"noPath":        "ERR: edge: $.vcs.detect: takes { path, ... }",
		"notObj":        "ERR: edge: $.vcs.status: takes { path, ... }",
		"status":        "[[\"a.txt:modified\",\"b.txt:untracked\",\"bin.dat:untracked\",\"gone.txt:deleted\"],1]",
		"statusOther":   "{\"unknown\":\"the engine answers for Git alone\"}",
		"statusOutside": "{\"unknown\":\"not in a Git working copy\"}",
	})
}

// fakeEngine stands in for the daemon's engine.
type fakeEngine struct {
	set map[string]any
}

func (f *fakeEngine) ToolList(context.Context, string) ([]host.Value, error) {
	return []host.Value{jsrt.NewObject("name", "Read"), jsrt.NewObject("name", "Bash")}, nil
}
func (f *fakeEngine) CallTool(_ context.Context, _ string, e host.Value) (host.Value, error) {
	return jsrt.NewObject("result", "ran "+jsrt.StringField(e, "tool")+" "+jsrt.StringField(e, "command")), nil
}
func (f *fakeEngine) CheckTool(_ context.Context, _ string, e host.Value) (host.Value, error) {
	return jsrt.NewObject("decision", "deny", "reason", "engine says no to "+jsrt.StringField(e, "tool")), nil
}
func (f *fakeEngine) Commands(context.Context, string) ([]host.Value, error) {
	return []host.Value{jsrt.NewObject("name", "review", "description", "Review", "source", "skill")}, nil
}
func (f *fakeEngine) IsBuiltinCommand(name string) bool { return name == "compact" }
func (f *fakeEngine) RunCommand(_ context.Context, _ string, e host.Value) (host.Value, error) {
	return jsrt.NewObject("text", "engine ran /"+jsrt.StringField(e, "command")+" "+jsrt.StringField(e, "args")), nil
}
func (f *fakeEngine) ConfigRows(context.Context, string) ([]host.Value, error) {
	return []host.Value{
		jsrt.NewObject("key", "theme", "label", "Theme", "kind", "choice", "options", []any{"dark", "light"}, "value", "dark"),
		jsrt.NewObject("key", "verbose", "label", "Verbose", "kind", "boolean", "value", false),
		jsrt.NewObject("key", "width", "label", "Width", "kind", "number", "value", 80.0),
		jsrt.NewObject("key", "name", "label", "Name", "kind", "text", "value", ""),
		jsrt.NewObject("key", "locked", "label", "Locked", "kind", "boolean", "value", true, "isLocked", true),
		jsrt.NewObject("key", "secret", "label", "Secret", "kind", "text", "value", ""),
		jsrt.NewObject("key", "refused", "label", "Refused", "kind", "text", "value", ""),
	}, nil
}
func (f *fakeEngine) SetConfig(_ context.Context, _, plugin, key string, v host.Value) error {
	if key == "refused" {
		return &host.Refusal{Reason: "the engine keeps it"}
	}
	if key == "secret" {
		return errors.New("disk full")
	}
	f.set[plugin+":"+key] = v
	return nil
}
func (f *fakeEngine) SettingsLayers(context.Context, string) ([]host.Value, error) {
	return []host.Value{jsrt.NewObject("source", "user", "settings", jsrt.NewObject("model", "opus"))}, nil
}

const engineEdges = `{
  toolList: () => $.tool.list().then((l) => l.map((t) => t.name)),
  callNoTool: () => $.tool.call({}),
  call: () => $.tool.call({ tool: 'Bash', command: 'ls', tool_use_id: 'x', consent: 'y' }),
  checkNoTool: () => $.tool.check({}),
  check: () => $.tool.check({ tool: 'Write' }),
  regNotObj: () => $.tool.register('x'),
  regBadName: () => $.tool.register({ name: 'bad name', description: 'd' }),
  regNoDesc: () => $.tool.register({ name: 'ok' }),
  regBadSchema: () => $.tool.register({ name: 'ok', description: 'd', inputSchema: { type: 'string' } }),
  regDispose: async () => { const t = await $.tool.register({ name: 'tmp', description: 'd' }); await t.dispose(); return t.tool },
  cmdList: () => $.command.list().then((l) => l.map((c) => c.name + ':' + c.source)),
  cmdNoName: () => $.command.run({}),
  cmdUnknown: () => $.command.run({ command: '/nosuch' }),
  cmdEngine: () => $.command.run({ command: '/review', args: 'a b' }),
  cmdBuiltin: () => $.command.run({ command: 'compact' }),
  cmdMine: () => $.command.run({ command: 'mine' }),
  cmdRegBuiltin: () => $.command.register({ name: 'compact', description: 'd' }),
  cmdRegBad: () => $.command.register({ name: '-x', description: 'd' }),
  cmdRegNoDesc: () => $.command.register({ name: 'x' }),
  cmdRegNotObj: () => $.command.register(),
  cmdDispose: async () => { const c = await $.command.register({ name: 'tmpc', description: 'd', isHidden: true }); const listed = (await $.command.list()).some((x) => x.name === 'tmpc'); await c.dispose(); return [c.command, listed] },
  cfgList: () => $.config.list().then((l) => l.map((r) => r.key + ':' + r.label)),
  cfgNoKey: () => $.config.set({ key: 'theme' }),
  cfgUnknown: () => $.config.set({ key: 'nope', value: 1 }),
  cfgChoice: () => $.config.set({ key: 'theme', value: 'light' }),
  cfgChoiceBad: () => $.config.set({ key: 'theme', value: 'blue' }),
  cfgChoiceType: () => $.config.set({ key: 'theme', value: 3 }),
  cfgBool: () => $.config.set({ key: 'verbose', value: 'yes' }),
  cfgNum: () => $.config.set({ key: 'width', value: 'wide' }),
  cfgText: () => $.config.set({ key: 'name', value: 5 }),
  cfgLocked: () => $.config.set({ key: 'locked', value: false }),
  cfgRefused: () => $.config.set({ key: 'refused', value: 'x' }),
  cfgFailed: () => $.config.set({ key: 'secret', value: 'x' }),
  cfgHidden: () => $.config.list().then((l) => l.length),
}`

func TestEngineNounEdges(t *testing.T) {
	eng := &fakeEngine{set: map[string]any{}}
	BindEngine(eng)
	t.Cleanup(func() { BindEngine(nil) })
	s := newSession(t, map[string]string{"edge": strings.Replace(edgesMod(engineEdges), "export const register = (on) => {", `export const register = (on) => {
  on('session.start', async ($, e, next) => { await $.command.register({ name: 'mine', description: 'Mine' }); return next(e) })
  on('config.describe', { key: 'secret' }, () => ({ isHidden: true }))
  on('config.describe', { key: 'name' }, ($, e) => ({ label: 'Your name', description: 'who' }))`, 1)})
	got := runEdges(t, s)
	if eng.set["edge:theme"] != "light" {
		t.Errorf("engine writes: %v", eng.set)
	}
	check(t, got, map[string]string{
		"call":          "{\"result\":\"ran Bash ls\"}",
		"callNoTool":    "ERR: edge: $.tool.call: takes { tool, ...arguments }",
		"cfgBool":       "{\"deny\":\"the row takes true or false\"}",
		"cfgChoice":     "{\"value\":\"light\"}",
		"cfgChoiceBad":  "{\"deny\":\"\\\"blue\\\" is not one of the row's options\"}",
		"cfgChoiceType": "{\"deny\":\"the row takes one of its options\"}",
		"cfgFailed":     "ERR: edge: $.config.set: disk full",
		"cfgHidden":     "6",
		"cfgList":       "[\"theme:Theme\",\"verbose:Verbose\",\"width:Width\",\"name:Your name\",\"locked:Locked\",\"refused:Refused\"]",
		"cfgLocked":     "{\"deny\":\"a trusted source owns this row\"}",
		"cfgNoKey":      "ERR: edge: $.config.set: takes { key, value }",
		"cfgNum":        "{\"deny\":\"the row takes a number\"}",
		"cfgRefused":    "{\"deny\":\"the engine keeps it\"}",
		"cfgText":       "{\"deny\":\"the row takes a text\"}",
		"cfgUnknown":    "ERR: edge: $.config.set: no /config row has the key \"nope\"",
		"check":         "{\"decision\":\"deny\",\"reason\":\"engine says no to Write\"}",
		"checkNoTool":   "ERR: edge: $.tool.check: takes { tool, input }",
		"cmdBuiltin":    "{\"text\":\"engine ran /compact \"}",
		"cmdDispose":    "[\"tmpc\",false]",
		"cmdEngine":     "{\"text\":\"engine ran /review a b\"}",
		"cmdList":       "[\"review:skill\",\"mine:plugin\"]",
		"cmdMine":       "{\"text\":\"edge registered /mine but no answer came back. Check that the plugin is turned on, or tell its author.\"}",
		"cmdNoName":     "ERR: edge: $.command.run: takes { command, args }",
		"cmdRegBad":     "ERR: edge: $.command.register: \"-x\" is no command name",
		"cmdRegBuiltin": "ERR: edge: $.command.register: \"/compact\" refused: it is the built-in /compact",
		"cmdRegNoDesc":  "ERR: edge: $.command.register: takes a description, what the menu shows",
		"cmdRegNotObj":  "ERR: edge: $.command.register: takes { name, description }",
		"cmdUnknown":    "ERR: edge: $.command.run: no command is named /nosuch in this session",
		"regBadName":    "ERR: edge: $.tool.register: \"bad name\" is no tool name: 1 to 64 letters, digits, _ and -",
		"regBadSchema":  "ERR: edge: $.tool.register: inputSchema is a JSON schema of type object",
		"regDispose":    "mcp__edge__tmp",
		"regNoDesc":     "ERR: edge: $.tool.register: takes a description, what the model reads",
		"regNotObj":     "ERR: edge: $.tool.register: takes { name, description, inputSchema }",
		"toolList":      "[\"Read\",\"Bash\"]",
	})
}

// Without an engine, the calls answer what a session with none can.
const noEngineEdges = `{
  toolList: () => $.tool.list().then((l) => l.map((t) => t.name)),
  callUnknown: () => $.tool.call({ tool: 'Bash' }),
  callMine: () => $.tool.call({ tool: 'mcp__edge__echo' }),
  check: () => $.tool.check({ tool: 'Bash', input: { command: 'ls' } }),
  cmdUnknown: () => $.command.run({ command: 'review' }),
  cfgList: () => $.config.list(),
  cfgSet: () => $.config.set({ key: 'theme', value: 'x' }),
}`

func TestNoEngineNounEdges(t *testing.T) {
	BindEngine(nil)
	s := newSession(t, map[string]string{"edge": strings.Replace(edgesMod(noEngineEdges), "export const register = (on) => {", `export const register = (on) => {
  on('session.start', async ($, e, next) => { await $.tool.register({ name: 'echo', description: 'Echo' }); return next(e) })`, 1)})
	got := runEdges(t, s)
	check(t, got, map[string]string{
		"callMine":    "{\"isError\":true,\"result\":\"edge registered the tool mcp__edge__echo but no hook answered this call: add on(\\\"tool.run\\\", { tool: \\\"mcp__edge__echo\\\" }, ($, e) => ({ result: ... })) to the plugin.\",\"text\":\"edge registered the tool mcp__edge__echo but no hook answered this call: add on(\\\"tool.run\\\", { tool: \\\"mcp__edge__echo\\\" }, ($, e) => ({ result: ... })) to the plugin.\"}",
		"callUnknown": "ERR: edge: $.tool.call: no tool named \"Bash\" in this session",
		"cfgList":     "ERR: edge: $.config.list: this session has no engine to answer it",
		"cfgSet":      "ERR: edge: $.config.set: this session has no engine to answer it",
		"check":       "{\"decision\":\"ask\"}",
		"cmdUnknown":  "ERR: edge: $.command.run: no command is named /review in this session",
		"toolList":    "[\"mcp__edge__echo\"]",
	})
}

// fakeBackend stands in for the daemon side of $.session, $.model,
// $.agent, $.mcp, $.turn and $.prompt.
type fakeBackend struct {
	submitted []string
	fail      bool
}

func (b *fakeBackend) ModsFacts(context.Context, string) (events.Facts, error) {
	if b.fail {
		return events.Facts{}, errors.New("facts failed")
	}
	return events.Facts{ID: "s1", Cwd: "/w", Root: "/w", Model: "opus", Turns: 3, Surfaces: []string{"terminal"}, StartedAt: 1000,
		ContextTokens: 50, ContextWindow: 200, TranscriptPath: "/t.jsonl", ConfigRoot: "/c", AgentType: "main",
		RepoRoot: "/w", RepoRemote: "git@github.com:own/repo.git"}, nil
}
func (b *fakeBackend) ModsMessages(_ context.Context, _, agentID string) ([]events.Message, error) {
	if agentID == "bad" {
		return nil, errors.New("no such agent")
	}
	return []events.Message{{Role: "user", Text: "one", UUID: "u1"}, {Role: "assistant", Text: "two", UUID: "u2"}, {Role: "user", Text: "three", UUID: "u3"}}, nil
}
func (b *fakeBackend) ModsAbort(_ context.Context, _, turnID string) error {
	if turnID != "t1" {
		return errors.New("no turn " + turnID)
	}
	return nil
}
func (b *fakeBackend) ModsSubmit(_ context.Context, _, plugin, text string, asUser bool, ctx []string) error {
	b.submitted = append(b.submitted, fmt.Sprintf("%s:%s:%v:%v", plugin, text, asUser, ctx))
	return nil
}
func (b *fakeBackend) ModsComplete(_ context.Context, _ string, req events.CompleteRequest, onText func(string)) (events.CompleteResult, error) {
	switch {
	case req.Model == "broken":
		return events.CompleteResult{}, errors.New("transport down")
	case req.Model == "api":
		return events.CompleteResult{Reason: "api-error", Status: 529, Message: "overloaded"}, nil
	case req.Fork && req.Prompt == "nothing":
		return events.CompleteResult{Reason: "nothing-to-fork"}, nil
	case req.MaxTokens == 64:
		if strings.Contains(req.Prompt, "vague") {
			return events.CompleteResult{Answered: true, Text: "I think it is Bug, really"}, nil
		}
		if strings.Contains(req.Prompt, "none") {
			return events.CompleteResult{Answered: true, Text: "unsure"}, nil
		}
		return events.CompleteResult{Answered: true, Text: " 'feature'. "}, nil
	}
	if onText != nil {
		onText("a")
		onText("b")
	}
	var msgs []string
	for _, m := range req.Messages {
		msgs = append(msgs, m.Role+"="+m.Text)
	}
	text := fmt.Sprintf("model=%s sys=%s prompt=%s msgs=%v max=%d effort=%s fork=%v from=%s", req.Model, req.System, req.Prompt, msgs, req.MaxTokens, req.Effort, req.Fork, req.FromAgentID)
	return events.CompleteResult{Answered: true, Text: text, Model: "m-1", Usage: events.Usage{Input: 1, Output: 2}}, nil
}
func (b *fakeBackend) ModsAgents(context.Context, string) ([]events.AgentInfo, error) {
	return []events.AgentInfo{{ID: "a1", Description: "d", Type: "general-purpose", Status: "running", ParentID: "p", Name: "n"}, {ID: "a2", Status: "done"}}, nil
}
func (b *fakeBackend) ModsAgentLimits(context.Context, string) (int, int, bool) { return 4, 2, true }
func (b *fakeBackend) ModsMCPCall(_ context.Context, _, server, tool string, args any, opts events.MCPCallOptions) (any, error) {
	if server == "down" {
		return nil, errors.New("server down is not connected")
	}
	out := map[string]any{"server": server, "tool": tool, "args": args}
	if opts.AsApp {
		out["asApp"] = true
	}
	if opts.Hooked {
		out["hooked"] = true
	}
	return out, nil
}
func (b *fakeBackend) ModsMCPConnect(_ context.Context, _, server string) (any, error) {
	if server == "down" {
		return nil, errors.New("cannot connect")
	}
	return map[string]any{"status": "connected"}, nil
}
func (b *fakeBackend) ModsCompact(_ context.Context, _, instructions string) error {
	if instructions == "no" {
		return errors.New("Not enough messages to compact.")
	}
	return nil
}
func (b *fakeBackend) ModsSend(_ context.Context, _, to, _ string) (bool, string, error) {
	switch to {
	case "gone":
		return false, "no agent is named gone", nil
	case "err":
		return false, "", errors.New("send failed")
	}
	return true, "", nil
}
func (b *fakeBackend) ModsSystem(_ context.Context, sessionID string) (string, string) {
	if b.fail {
		return "", ""
	}
	return "opus", "You are Claude.\n\n# Tone\nBe brief."
}
func (b *fakeBackend) ModsSpawn(_ context.Context, _ string, s events.Spawn) (string, string, error) {
	if s.Prompt == "fail" {
		return "", "", errors.New("spawn failed")
	}
	if s.Background {
		return "a9", "", nil
	}
	return "a8", "report of " + s.SubagentType, nil
}

const backendEdges = `{
  id: () => $.session.id(),
  facts: async () => [await $.session.cwd(), await $.session.root(), await $.session.model(), await $.session.turns(), await $.session.surfaces(), await $.session.surface()],
  repo: () => $.session.repo(),
  usage: () => $.session.usage(),
  info: () => $.session.info().then((i) => [i.configRoot, i.agentType, typeof i.platform]),
  version: () => $.session.version().then((v) => typeof v.version),
  machine: () => $.session.machine().then((m) => typeof m),
  redact: () => $.session.redact('token=abcdefgh and sk-ant-0123456789abcdef'),
  redactBad: () => $.session.redact(3),
  messages: () => $.session.messages().then((l) => l.length),
  messagesLast: () => $.session.messages({ last: 1 }).then((l) => l.length),
  messagesAfter: () => $.session.messages({ after: 'u1' }).then((l) => l.length),
  messagesBad: () => $.session.messages('x'),
  messagesAgent: () => $.session.messages({ agentId: 'bad' }),
  waitUntil: () => $.session.waitUntil(Promise.resolve(), { label: 'w' }),
  compact: () => $.session.compact({ instructions: 'keep' }),
  compactSkip: () => $.session.compact({ instructions: 'no' }),
  send: () => $.session.send({ to: 'a1', text: 'hi' }),
  sendGone: () => $.session.send({ to: 'gone', text: 'hi' }),
  sendErr: () => $.session.send({ to: 'err', text: 'hi' }),
  sendBad: () => $.session.send({ to: 'a1' }),
  identity: () => $.session.identity(),
  authorize: () => $.session.authorize(),
  complete: () => $.model.complete({ model: 'haiku', system: [{ type: 'text', text: 'S' }, 'T'], prompt: [{ type: 'text', text: 'P' }], maxTokens: 9, effort: 'low' }),
  completeMsgs: () => $.model.complete({ prompt: [{ role: 'user', content: 'hi' }, { role: 'assistant', content: [{ text: 'yo' }] }], from: { agentId: 'a1' } }).then((r) => r.text),
  completeNone: () => $.model.complete({ model: 'haiku' }),
  completeApi: () => $.model.complete({ model: 'api', prompt: 'x' }),
  completeBroken: () => $.model.complete({ model: 'broken', prompt: 'x' }),
  fork: () => $.model.fork({ prompt: 'nothing' }),
  forkOk: () => $.model.fork({ prompt: 'go', effort: 'high' }).then((r) => r.text),
  forkBad: () => $.model.fork({}),
  classify: () => $.model.classify('add a button', ['Bug', 'Feature']),
  classifyVague: () => $.model.classify('vague', ['Bug', 'Feature'], { model: 'haiku' }),
  classifyNone: () => $.model.classify('none', ['Bug', 'Feature']).then((r) => r === undefined),
  classifyBad: () => $.model.classify('x', []),
  stream: async () => { const s = $.model.stream({ prompt: 'p' }); const t = []; for await (const p of s) t.push(p.text); return [t.join(''), (await s.result).isAnswered] },
  streamBad: async () => { for await (const p of $.model.stream({})) {} },
  agents: () => $.agent.list(),
  limits: () => $.agent.limits(),
  spawn: () => $.agent.spawn({ prompt: 'look', subagentType: 'Explore' }),
  spawnBg: () => $.agent.spawn({ prompt: 'look', background: true, model: 'haiku', name: 'n' }),
  spawnFail: () => $.agent.spawn({ prompt: 'fail' }),
  spawnBad: () => $.agent.spawn({}),
  mcpCall: () => $.mcp.call('srv', 'echo', { a: 1 }),
  mcpCallNoArgs: () => $.mcp.call('srv', 'echo'),
  mcpCallDown: () => $.mcp.call('down', 'echo'),
  mcpCallBad: () => $.mcp.call('srv'),
  mcpCallApp: () => $.mcp.call('srv', 'hidden', {}, { asApp: true }),
  mcpCallAppOff: () => $.mcp.call('srv', 'hidden', {}, { asApp: false }),
  mcpCallAppBad: () => $.mcp.call('srv', 'hidden', {}, { asApp: 'yes' }),
  mcpCallApp1: () => $.mcp.call('srv', 'hidden', {}, { asApp: 1 }),
  mcpCallBadArgs: () => $.mcp.call('srv', 'echo', 'x'),
  mcpConnect: () => $.mcp.connect('srv'),
  mcpConnectDown: () => $.mcp.connect('down'),
  mcpConnectBad: () => $.mcp.connect(),
  abort: () => $.turn.abort({ turnId: 't1' }).then((r) => r === undefined),
  abortUnknown: () => $.turn.abort({ turnId: 't2' }),
  abortBad: () => $.turn.abort({}),
  submit: () => $.prompt.submit({ text: 'do it', context: ['c1'], asUser: true }).then(() => 'ok'),
  submitText: () => $.prompt.submit('plain').then(() => 'ok'),
  submitBad: () => $.prompt.submit({}),
  compose: () => $.prompt.compose({ model: 'opus', tools: [] }).then((r) => JSON.stringify(r).length > 10),
}`

func TestBackendNounEdges(t *testing.T) {
	b := &fakeBackend{}
	Bind("s1", b)
	t.Cleanup(func() { Unbind("s1") })
	s := newSession(t, map[string]string{"edge": edgesMod(backendEdges)})
	got := runEdges(t, s)
	if strings.Join(b.submitted, "|") != "edge:do it:true:[c1]|edge:plain:false:[]" {
		t.Errorf("submitted: %q", b.submitted)
	}
	check(t, got, map[string]string{
		"abort":          "true",
		"abortBad":       "ERR: edge: $.turn.abort: takes { turnId }: the id turn.start handed this plugin",
		"abortUnknown":   "ERR: edge: $.turn.abort: no turn t2",
		"agents":         "[{\"description\":\"d\",\"id\":\"a1\",\"name\":\"n\",\"parentId\":\"p\",\"status\":\"running\",\"type\":\"general-purpose\"},{\"description\":\"\",\"id\":\"a2\",\"status\":\"done\",\"type\":\"\"}]",
		"authorize":      "ERR: edge: $.session.authorize: this session has no first-party credential to authorize",
		"classify":       "Feature",
		"classifyBad":    "ERR: edge: $.model.classify: takes (text, labels)",
		"classifyNone":   "true",
		"classifyVague":  "Bug",
		"compact":        "{\"isCompacted\":true}",
		"compactSkip":    "{\"skip\":\"Not enough messages to compact.\"}",
		"complete":       "{\"isAnswered\":true,\"model\":\"m-1\",\"text\":\"model=haiku sys=ST prompt=P msgs=[] max=9 effort=low fork=false from=\",\"usage\":{\"cache_creation_input_tokens\":0,\"cache_read_input_tokens\":0,\"input_tokens\":1,\"output_tokens\":2}}",
		"completeApi":    "{\"isAnswered\":false,\"message\":\"overloaded\",\"reason\":\"api-error\",\"status\":529}",
		"completeBroken": "ERR: edge: $.model.complete: transport down",
		"completeMsgs":   "model= sys= prompt= msgs=[user=hi assistant=yo] max=0 effort= fork=true from=a1",
		"completeNone":   "ERR: edge: $.model.complete: takes { model, prompt }",
		"compose":        "true",
		"facts":          "[\"/w\",\"/w\",\"opus\",3,[\"terminal\"],\"terminal\"]",
		"fork":           "{\"isAnswered\":false,\"reason\":\"nothing-to-fork\"}",
		"forkBad":        "ERR: edge: $.model.fork: takes { prompt, effort? }",
		"forkOk":         "model= sys= prompt=go msgs=[] max=0 effort=high fork=true from=",
		"id":             "s1",
		"identity":       "{\"isVerified\":false,\"kind\":\"api-key\"}",
		"info":           "[\"/c\",\"main\",\"string\"]",
		"limits":         "{\"concurrent\":4,\"depth\":2,\"isBackgroundEnabled\":true}",
		"machine":        "object",
		"mcpCall":        "{\"args\":{\"a\":1},\"server\":\"srv\",\"tool\":\"echo\"}",
		"mcpCallBad":     "ERR: edge: mcp.call: takes { server, tool, args? } (host check)",
		"mcpCallBadArgs": "ERR: edge: mcp.call: takes { server, tool, args? } (host check)",
		"mcpCallApp1":    "{\"args\":{},\"server\":\"srv\",\"tool\":\"hidden\"}",
		"mcpCallApp":     "{\"args\":{},\"asApp\":true,\"server\":\"srv\",\"tool\":\"hidden\"}",
		"mcpCallAppOff":  "{\"args\":{},\"server\":\"srv\",\"tool\":\"hidden\"}",
		"mcpCallAppBad":  "{\"args\":{},\"server\":\"srv\",\"tool\":\"hidden\"}",
		"mcpCallDown":    "ERR: edge: $.mcp.call: server down is not connected",
		"mcpCallNoArgs":  "{\"args\":{},\"server\":\"srv\",\"tool\":\"echo\"}",
		"mcpConnect":     "{\"status\":\"connected\"}",
		"mcpConnectBad":  "ERR: edge: $.mcp.connect: takes a server name",
		"mcpConnectDown": "ERR: edge: $.mcp.connect: cannot connect",
		"messages":       "3",
		"messagesAfter":  "2",
		"messagesAgent":  "ERR: edge: $.session.messages: no such agent",
		"messagesBad":    "ERR: edge: $.session.messages: takes { agentId?, last?, as? }",
		"messagesLast":   "1",
		"redact":         "token=[REDACTED] and [REDACTED]",
		"redactBad":      "ERR: edge: $.session.redact: takes a string",
		"repo":           "{\"internal\":false,\"name\":\"own/repo\",\"remote\":\"git@github.com:own/repo.git\",\"root\":\"/w\"}",
		"send":           "{\"isDelivered\":true}",
		"sendBad":        "ERR: edge: $.session.send: takes { to, text }",
		"sendErr":        "ERR: edge: $.session.send: send failed",
		"sendGone":       "{\"isDelivered\":false,\"reason\":\"no agent is named gone\"}",
		"spawn":          "{\"agentId\":\"a8\",\"model\":\"\",\"text\":\"report of Explore\"}",
		"spawnBad":       "ERR: edge: $.agent.spawn: takes { prompt, description?, subagentType?, model?, background? }",
		"spawnBg":        "{\"agentId\":\"a9\",\"model\":\"haiku\"}",
		"spawnFail":      "ERR: edge: $.agent.spawn: spawn failed",
		"stream":         "[\"ab\",true]",
		"streamBad":      "ERR: edge: $.model.stream: takes { model, prompt }",
		"submit":         "ok",
		"submitBad":      "ERR: edge: $.prompt.submit: takes { text, context?, asUser? }",
		"submitText":     "ok",
		"usage":          "{\"context\":{\"percent\":25,\"tokens\":50,\"window\":200},\"rateLimits\":[],\"startedAt\":1000}",
		"version":        "string",
		"waitUntil":      "undefined",
	})
}

// Without a backend, and with one that fails.
const noBackendEdges = `{
  id: () => $.session.id(),
  compact: () => $.session.compact(),
  model: () => $.model.complete({ prompt: 'x' }),
  agents: () => $.agent.list(),
  mcp: () => $.mcp.connect('srv'),
  abort: () => $.turn.abort({ turnId: 't1' }),
  compose: () => $.prompt.compose(),
}`

func TestNoBackendNounEdges(t *testing.T) {
	Unbind("s1")
	s := newSession(t, map[string]string{"edge": edgesMod(noBackendEdges)})
	got := runEdges(t, s)
	Bind("s1", &fakeBackend{fail: true})
	t.Cleanup(func() { Unbind("s1") })
	failing := runEdges(t, s)
	got["failingId"], got["failingCompose"] = failing["id"], failing["compose"]
	check(t, got, map[string]string{
		"abort":          "ERR: edge: $.turn.abort: not available in this session",
		"agents":         "ERR: edge: $.agent.list: not available in this session",
		"compact":        "ERR: edge: $.session.compact: not available in this session",
		"compose":        "ERR: edge: $.prompt.compose: not available in this session",
		"failingCompose": "{\"sections\":[]}",
		"failingId":      "ERR: edge: $.session.id: facts failed",
		"id":             "ERR: edge: $.session.id: not available in this session",
		"mcp":            "ERR: edge: $.mcp.connect: not available in this session",
		"model":          "ERR: edge: $.model.complete: not available in this session",
	})
}

// $.ui's argument refusals, and what a session no terminal draws answers.
const uiEdges = `{
  noticeNoID: () => $.ui.notice(),
  noticeBadText: () => $.ui.notice('toolu_1', 3),
  notice: () => $.ui.notice('toolu_1', 'n').then((r) => r === undefined),
  noticeRemove: () => $.ui.notice('toolu_1').then((r) => r === undefined),
  invalidateBad: () => $.ui.invalidate(3),
  invalidateUnknown: () => $.ui.invalidate('no.such'),
  invalidate: () => $.ui.invalidate('ui.render', { everyMs: 1000 }).then((r) => r === undefined),
  blit: () => $.ui.blit({ id: 'x' }),
  logBad: () => $.ui.log(3),
  logTo: () => $.ui.log('t', { to: 'nowhere' }),
  log: () => $.ui.log('t', { to: 'debug' }).then((r) => r === undefined),
  toastBad: () => $.ui.toast(3),
  toastMs: () => $.ui.toast('t', { timeoutMs: -1 }),
  toastPlace: () => $.ui.toast('t', { place: 'top' }),
  toastKey: () => $.ui.toast('t', { place: 'bar', key: 'bad key' }),
  toastKeyNoPlace: () => $.ui.toast('t', { key: 'k' }),
  toastPriority: () => $.ui.toast('t', { place: 'bar', priority: 'high' }),
  toastPriorityNoPlace: () => $.ui.toast('t', { priority: 'low' }),
  toastRemoveNoKey: () => $.ui.toast(undefined),
  toastPosition: () => $.ui.toast('t', { position: 'bottom' }).then((r) => r === undefined),
  toastPositionBad: () => $.ui.toast('t', { position: 'left' }),
  toast: () => $.ui.toast('t', { place: 'bar', key: 'k', priority: 'low', timeoutMs: 100 }).then((r) => r === undefined),
  toastRemove: () => $.ui.toast(undefined, { place: 'bar', key: 'k' }).then((r) => r === undefined),
  notifyBad: () => $.ui.notify(3),
  notify: () => $.ui.notify('hi', { key: 'k' }),
  cancelBad: () => $.ui.cancelNotify(3),
  cancel: () => $.ui.cancelNotify('k'),
  statusBad: () => $.ui.status(3),
  status: () => $.ui.status('s').then((r) => r === undefined),
  statusRemove: () => $.ui.status().then((r) => r === undefined),
  closeBad: () => $.ui.close({}),
  placeBad: () => $.ui.place({ id: 'bad id!' }),
  copyBad: () => $.ui.copy({}),
  askBad: () => $.ui.ask(''),
  askFew: () => $.ui.ask('q?', ['one']),
  askBadLabel: () => $.ui.ask('q?', ['one', 3]),
  askDenied: () => $.ui.ask('deny?', { options: ['a', 'b'], header: 'H', multiSelect: true }),
  askAnswered: () => $.ui.ask('pick?', ['a', 'b']),
  askDismissed: () => $.ui.ask('skip?', ['a', 'b']),
  askNoTool: () => $.ui.ask('plain?', ['a', 'b']),
}`

func TestUIEdges(t *testing.T) {
	s := newSession(t, map[string]string{"edge": strings.Replace(edgesMod(uiEdges), "export const register = (on) => {", `export const register = (on) => {
  on('tool.call', { tool: 'AskUserQuestion' }, ($, e, next) => {
    const q = e.input.questions[0]
    if (q.question === 'deny?') return { deny: 'no questions now (' + q.header + ',' + q.multiSelect + ')' }
    if (q.question === 'pick?') return { result: { answers: { 'pick?': 'b' } } }
    if (q.question === 'skip?') return { result: { answers: {} } }
    return next(e)
  })`, 1)})
	got := runEdges(t, s)
	check(t, got, map[string]string{
		"askAnswered":          "b",
		"askBad":               "ERR: edge: $.ui.ask: takes (question, options)",
		"askBadLabel":          "ERR: edge: $.ui.ask: takes 2-4 option labels",
		"askDenied":            "ERR: edge: $.ui.ask: no questions now (H,true)",
		"askDismissed":         "ERR: edge: $.ui.ask: the question was dismissed",
		"askFew":               "ERR: edge: $.ui.ask: takes 2-4 option labels",
		"askNoTool":            "ERR: edge: $.tool.call: no tool named \"AskUserQuestion\" in this session",
		"blit":                 "{\"deny\":\"no surface has it mounted\"}",
		"cancel":               "{\"isSent\":false}",
		"cancelBad":            "ERR: edge: $.ui.cancelNotify: takes the notification's key",
		"closeBad":             "ERR: edge: $.ui.close: takes { id }",
		"copyBad":              "ERR: edge: $.ui.copy: takes { text, surface? }",
		"invalidate":           "true",
		"invalidateBad":        "ERR: edge: $.ui.invalidate: takes an event name: [ui.render prompt.section prompt.context prompt.attachment tool.describe command.describe config.describe tool.list tool.offer ui.offer]",
		"invalidateUnknown":    "ERR: edge: $.ui.invalidate: takes one of [ui.render prompt.section prompt.context prompt.attachment tool.describe command.describe config.describe tool.list tool.offer ui.offer]",
		"log":                  "true",
		"logBad":               "ERR: edge: $.ui.log: takes a string",
		"logTo":                "ERR: edge: $.ui.log: to is \"transcript\" or \"debug\"",
		"notice":               "true",
		"noticeBadText":        "ERR: edge: $.ui.notice: takes a string (or undefined to remove the line)",
		"noticeNoID":           "ERR: edge: $.ui.notice: takes (tool_use_id, text)",
		"noticeRemove":         "true",
		"notify":               "{\"isSent\":false,\"reason\":\"no-surface\"}",
		"notifyBad":            "ERR: edge: $.ui.notify: takes a string",
		"placeBad":             "ERR: edge: $.ui.place: takes { id }: 1-64 of letters, digits, _ or -",
		"status":               "true",
		"statusBad":            "ERR: edge: $.ui.status: takes a string (or undefined to remove the line)",
		"statusRemove":         "true",
		"toast":                "true",
		"toastBad":             "ERR: edge: $.ui.toast: takes a string (or undefined to remove the key's line)",
		"toastKey":             "ERR: edge: $.ui.toast: key is 1 to 64 of letters, digits, _ and -",
		"toastKeyNoPlace":      "ERR: edge: $.ui.toast: key is refused without place: \"bar\"",
		"toastMs":              "ERR: edge: $.ui.toast: timeoutMs is a number of milliseconds",
		"toastPlace":           "ERR: edge: $.ui.toast: place is \"bar\" or left out",
		"toastPosition":        "true",
		"toastPositionBad":     "ERR: edge: $.ui.toast: position is \"top\" or \"bottom\"",
		"toastPriority":        "ERR: edge: $.ui.toast: priority is \"low\" or \"medium\"",
		"toastPriorityNoPlace": "ERR: edge: $.ui.toast: priority is refused without place: \"bar\"",
		"toastRemove":          "true",
		"toastRemoveNoKey":     "ERR: edge: $.ui.toast: undefined removes a line by its key: give { place: \"bar\", key }",
	})
}
