package modjs

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot() string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "..", "..")
}

func TestScanProbeSample(t *testing.T) {
	root := filepath.Join(repoRoot(), "docs", "mods", "samples", "probe")
	r := Scan(root, filepath.Join(root, "hooks", "register.tsx"))
	if len(r.Issues) > 0 {
		t.Fatalf("issues: %v", r.Issues)
	}
	want := []string{
		"./register.tsx hooks: session.start, tool.run{tool=mcp__probe__echo}, command.run{command=probe}",
		"./register.tsx answers its own command: command.run{command=probe}",
		"./register.tsx gating hook without .catch: tool.run{tool=mcp__probe__echo}",
		"./register.tsx calls: $.command.register, $.fs.read, $.fs.write, $.http.fetch, $.process.run, $.state.get, $.state.set, $.store.get, $.store.set, $.tool.register, $.ui.ask, $.ui.log, $.ui.notify, $.ui.status, $.ui.toast",
		"./register.tsx spelled at $.command.register: probe",
		"./register.tsx spelled at $.tool.register: echo",
		"./register.tsx may draw a footer line with no plugin name",
		"./register.tsx state writes: probe.count",
		"./register.tsx state reads: probe.count",
	}
	got := r.Lines("./register.tsx")
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(got, "\n"))
	}
}

func TestScanSamplesAndExamples(t *testing.T) {
	samples, _ := filepath.Glob(filepath.Join(repoRoot(), "docs", "mods", "samples", "*", "hooks", "*.ts*"))
	for _, f := range samples {
		if strings.HasSuffix(f, ".d.ts") || strings.Contains(f, ".test.") || strings.Contains(f, "broken-syntax") {
			continue
		}
		root := filepath.Dir(filepath.Dir(f))
		if r := Scan(root, f); len(r.Issues) > 0 {
			t.Errorf("%s: %v", f, r.Issues)
		}
	}
}

func scanSrc(t *testing.T, src string) []Issue {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, "hooks", "register.ts")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte(src), 0o644)
	return Scan(root, p).Issues
}

func TestScanRefusals(t *testing.T) {
	cases := map[string]string{
		`export function register(on) { const o = on; o('x', () => {}) }`:                                                                            `"on" is used other than as a call`,
		`export function register(on) { on(name, () => {}) }`:                                                                                        "the event name passed to on() is not a string literal",
		`export function register(on) { on('tool.call', () => {}); on('tool.call', () => {}) }`:                                                      `on("tool.call") is registered twice without a matcher; the first is at line 1, column 32`,
		`export function register(on) { const r = on('tool.call', () => {}) }`:                                                                       `the registration of on("tool.call") is kept`,
		`export function register(on) { on('tool.call', ($, e, next) => $['fs'].read('x')) }`:                                                        `a computed or optional member access on "$"`,
		`export function register(on) { on('tool.call', ($, e, next) => { const f = $.fs.read; return next(e) }) }`:                                  `$.fs.read is used as a value`,
		`export function register(on) { on('turn.step', async ($, e, next) => next(e)) }`:                                                            `is not an async generator`,
		`export function register(on) { on('tool.calls', () => {}) }`:                                                                                `"tool.calls" is not an event`,
		`export function register(on) { on('session.start', async ($, e, next) => { await $.state.get({ plugin: p, key: 'k' }); return next(e) }) }`: "$.state.get takes a reference whose plugin and key are string literals",
		`export const register = 3`:  `"register" is exported as something other than a const function`,
		`export function other() {}`: "exports no register(on, options) function",
	}
	KnownEvents = func(s string) bool { return s == "tool.call" || s == "turn.step" || s == "session.start" }
	defer func() { KnownEvents = nil }()
	for src, want := range cases {
		is := scanSrc(t, src)
		if len(is) == 0 || !strings.Contains(is[0].Message, want) {
			t.Errorf("%s\n  got %v\n  want %q", src, is, want)
		}
	}
}
