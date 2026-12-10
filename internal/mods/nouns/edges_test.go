package nouns

import (
	"compress/flate"
	"compress/gzip"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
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
		b, _ := json.Marshal(got[k])
		g := string(b)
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
