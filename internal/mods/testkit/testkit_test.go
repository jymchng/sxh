package testkit

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, s string) {
	t.Helper()
	p := filepath.Join(root, rel)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

const tally = `
import { atom, update, read } from 'claude-code'
const count = atom({ plugin: 'tally', key: 'count' } as const, 0)
export function register(on) {
  on('session.start', async ($, e, next) => {
    await $.command.register({ name: 'tally', description: 'Count tool calls' })
    return next(e)
  })
  on('tool.call', async ($, e, next) => {
    await update($, count, (n) => n + 1)
    return next(e)
  })
  on('command.run', { command: 'tally' }, async ($) => {
    const runs = Number((await $.store.get('runs')) ?? 0) + 1
    await $.store.set('runs', runs)
    return { text: 'seen ' + (await read($, count)) + ' runs ' + runs + ' at ' + (await $.clock.now()) }
  })
}
`

const tallyTest = `
import { expect, test, mock } from 'claude-code/testing'

test('/tally reports the tool calls the mod has seen', async ($, on) => {
  const registered = []
  on('command.register', (_, e) => { registered.push(e.name); return { value: undefined } })
  on('session.start', (_, e) => ({ cwd: e.cwd }))
  on('tool.call', () => ({ result: 'ok' }))
  const store = mock.store(on, { runs: 4 })
  const clock = mock.clock(on, { now: 100 })
  await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })
  await $.tool.call({ tool: 'Bash', command: 'ls' })
  await $.tool.call({ tool: 'Bash', command: 'pwd' })
  const slept = clock.sleep(1000)
  await clock.advance(1000)
  await slept
  const r = await $.command.run({ command: 'tally', args: '' })
  expect(r.text).toBe('seen 2 runs 5 at 1100')
  expect(registered).toEqual(['tally'])
  expect(store.get('runs')).toBe(5)
})

test('each test starts fresh', async ($, on) => {
  on('tool.call', () => ({ result: 'ok' }))
  on('store.get', () => ({ value: 0 }))
  on('store.set', () => ({ value: undefined }))
  mock.clock(on)
  const r = $.command.run({ command: 'tally', args: '' })
  expect(r).resolves.toBeDefined()
  await expect($.ui.close({})).rejects.toThrow('is a call a mod makes')
})
`

func TestPluginTest(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tally")
	write(t, root, ".claude-plugin/plugin.json", `{"name":"tally","version":"0.1.0"}`)
	write(t, root, "hooks/hooks.json", `{"modules":["./register.ts"]}`)
	write(t, root, "hooks/register.ts", tally)
	write(t, root, "tests/tally.test.ts", tallyTest)
	var out, errb bytes.Buffer
	code := Run(context.Background(), root, &out, &errb)
	got := regexp.MustCompile(`\[[0-9.]+m?s\]`).ReplaceAllString(out.String(), "[T]")
	want := "Testing the mod in " + root + "\n\ntests/tally.test.ts:\n(pass) /tally reports the tool calls the mod has seen [T]\n(pass) each test starts fresh [T]\n\n 2 pass\n 0 fail\nRan 2 tests across 1 file. [T]\n"
	if code != 0 || got != want {
		t.Fatalf("code %d\n%s\nstderr %s", code, out.String(), errb.String())
	}

	write(t, root, "hooks/fail.test.ts", `
import { expect, test } from 'claude-code/testing'
test('fails on purpose', () => { expect(1 + 1).toBe(3) })
`)
	write(t, root, "hooks/empty.test.ts", `import { expect } from 'claude-code/testing'`)
	out.Reset()
	code = Run(context.Background(), root, &out, &errb)
	got = regexp.MustCompile(`\[[0-9.]+m?s\]`).ReplaceAllString(out.String(), "[T]")
	for _, w := range []string{
		"hooks/empty.test.ts:\n(fail) hooks/empty.test.ts\n  declares no test(): nothing ran\n",
		"hooks/fail.test.ts:\n(fail) fails on purpose [T]\n  AssertionError: expect(received).toBe()\n  \n  Expected: 3\n  Received: 2\n\n",
		" 2 pass\n 2 fail\nRan 4 tests across 3 files. [T]\n",
	} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in\n%s", w, got)
		}
	}
	if code != 1 {
		t.Fatal("exit", code)
	}
}

// A folder with no hooks module, a plugin or an empty folder, says so on
// stderr and exits 1, as Claude Code 2.1.339 does (live).
func TestPluginTestNoModule(t *testing.T) {
	plugin := filepath.Join(t.TempDir(), "nomod")
	write(t, plugin, ".claude-plugin/plugin.json", `{"name":"nomod"}`)
	empty := t.TempDir()
	for _, dir := range []string{plugin, empty} {
		var out, errb bytes.Buffer
		code := Run(context.Background(), dir, &out, &errb)
		want := "sxh plugin test: " + dir + `: no hooks module to load; there is no hooks/hooks.json naming one in "modules"` + "\n"
		if code != 1 || out.Len() != 0 || errb.String() != want {
			t.Fatalf("%s: code %d out %q err %q", dir, code, out.String(), errb.String())
		}
	}
}

const chainMod = `
export function register(on) {
  on('tool.call', async ($, e, next) => {
    const r = await next(e)
    return { ...r, result: String(r.result) + '+tally' }
  })
}
`

const inlineTest = `
import { expect, test } from 'claude-code/testing'

test('inline plugins load beside the one under test', {
  plugins: [
    { name: 'beside', register(on) {
      on('tool.call', async ($, e, next) => {
        const r = await next(e)
        return { ...r, result: String(r.result) + '+beside' }
      })
    } },
    { name: 'org', tier: 'prepend', register: (on) => {
      on('tool.call', async ($, e, next) => {
        const r = await next(e)
        return { ...r, result: String(r.result) + '+org' }
      })
    } },
  ],
}, async ($, on) => {
  on('tool.call', () => ({ result: 'core' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('core+beside+tally+org')
})

test('without them the plugin is alone', async ($, on) => {
  on('tool.call', () => ({ result: 'core' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('core+tally')
})

const outer = 'closed over'
test('an inline register closes over nothing', {
  plugins: [{ name: 'closer', register(on) { on('tool.call', async ($, e, next) => ({ result: outer })) } }],
}, async ($, on) => {
  on('tool.call', () => ({ result: 'core' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('core+tally')
})

test('the engine report of a skipped inline hook', {
  plugins: [{ name: 'closer', register(on) { on('tool.call', async ($, e, next) => ({ result: outer })) } }],
}, async ($, on) => {
  on('tool.call', () => ({ result: 'core' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('Y')
})

test('a bad inline plugin', { plugins: [{ name: 'bad' }] }, async ($, on) => {})
test('same name twice', { plugins: [{ name: 'tally', register(on) {} }] }, async ($, on) => {})
`

// MOD-16: test(name, { plugins }, body) loads inline plugins beside the
// one under test, each from its register's own source and in its tier.
// Order, the closure rule and both error texts are Claude Code 2.1.346's
// (live: docs/cc-parity/captures/cc-2.1.346/plugin-test-inline).
func TestPluginTestInlinePlugins(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tally")
	write(t, root, ".claude-plugin/plugin.json", `{"name":"tally","version":"0.1.0"}`)
	write(t, root, "hooks/hooks.json", `{"modules":["./register.ts"]}`)
	write(t, root, "hooks/register.ts", chainMod)
	write(t, root, "tests/inline.test.ts", inlineTest)
	var out, errb bytes.Buffer
	code := Run(context.Background(), root, &out, &errb)
	got := regexp.MustCompile(`\[[0-9.]+m?s\]`).ReplaceAllString(out.String(), "[T]")
	for _, w := range []string{
		"(pass) inline plugins load beside the one under test [T]\n",
		"(pass) without them the plugin is alone [T]\n",
		"(pass) an inline register closes over nothing [T]\n",
		"(fail) a bad inline plugin [T]\n  TypeError: test(name, { plugins }): each is { name, tier?, register(on) { ... } }\n",
		"(fail) same name twice [T]\n  HooksError: test(name, { plugins }): tally is loaded twice\n",
		// Claude Code 2.1.346's report of the skipped hook, word for word.
		"  Expected: \"Y\"\n  Received: \"core+tally\"\n  \n  the engine reported:\n    closer's tool.call hook was skipped: closer: outer is not defined\n",
		" 3 pass\n 3 fail\n",
	} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in\n%s\nstderr %s", w, got, errb.String())
		}
	}
	if code != 1 {
		t.Fatal("exit", code)
	}
}
