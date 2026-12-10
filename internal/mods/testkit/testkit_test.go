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
