package history_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// compactHookEnv is an L3 session whose plugin hooks session.compact
// with register (the body of its register.ts).
func compactHookEnv(t *testing.T, register string) *env {
	t.Helper()
	e := setup(t, daemontest.Options{})
	dir := filepath.Join(e.d.Dir, "compacter")
	for p, body := range map[string]string{
		".claude-plugin/plugin.json": `{"name":"compacter","version":"0.1.0"}`,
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
	sess, err := e.d.App.SessionCreateWith(ctx(t), application.CreateOptions{Name: "hooked", WorkspacePath: e.ws,
		Config: map[string]string{"plugin_dirs": dir}})
	if err != nil {
		t.Fatal(err)
	}
	e.sid = sess.ID
	e.attach(t)
	return e
}

func (e *env) compact(t *testing.T) {
	t.Helper()
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
}

// D347-47: a session.compact hook's answer is what the transcript
// becomes (Claude Code's SessionCompacted.messages): the messages it
// left out are gone from the model's context, after a restart too, and
// no summary is made when it never called next(e).
func TestCompactHookMessagesReplaceTheTranscript(t *testing.T) {
	e := compactHookEnv(t, `
export const register = on => {
  on('session.compact', ($, e, next) => ({ messages: e.messages.filter(m => !m.text.includes('SECRET')) }))
}`)
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"first answer"}}, fake.TextStep{Chunks: []string{"SECRET answer"}},
		fake.TextStep{Chunks: []string{"third answer"}}, fake.TextStep{Chunks: []string{"after restart"}})
	e.run(t, "first question")
	e.run(t, "SECRET question")
	before := len(f.Requests())
	e.compact(t)
	if n := len(f.Requests()); n != before {
		t.Fatalf("a summary request was made (%d requests, %d before)", n, before)
	}
	e.run(t, "third question")
	text := requestText(lastRequest(t, f))
	if strings.Contains(text, "SECRET") || !strings.Contains(text, "first question") || !strings.Contains(text, "first answer") {
		t.Fatalf("after the hook's compaction:\n%s", text)
	}
	e.d.Restart(t)
	e.connect(t)
	e.attach(t)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"after restart"}})
	e.run(t, "fourth question")
	text = requestText(lastRequest(t, e.d.Fake()))
	if strings.Contains(text, "SECRET") || !strings.Contains(text, "first question") || !strings.Contains(text, "third answer") {
		t.Fatalf("after a restart:\n%s", text)
	}
}

// next(e) is core's compaction, resolving to its summary; a hook may
// add a message of its own after it, and a list it hands next(e) is
// what the summary is made from.
func TestCompactHookAroundCore(t *testing.T) {
	e := compactHookEnv(t, `
export const register = on => {
  on('session.compact', async ($, e, next) => {
    const r = await next({ ...e, messages: e.messages.filter(m => !m.text.includes('SECRET')) })
    if (r.skip) return r
    return { messages: [...r.messages, { role: 'user', text: 'NOTE FROM HOOK', toolUses: [] }] }
  })
}`)
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"first answer"}}, fake.TextStep{Chunks: []string{"SECRET answer"}},
		fake.TextStep{Chunks: []string{"<summary>HOOK-SUMMARY</summary>"}}, fake.TextStep{Chunks: []string{"third answer"}})
	e.run(t, "first question")
	e.run(t, "SECRET question")
	e.compact(t)
	sum := requestText(lastRequest(t, f))
	if strings.Contains(sum, "SECRET") || !strings.Contains(sum, "first question") {
		t.Fatalf("summary request:\n%s", sum)
	}
	e.run(t, "third question")
	text := requestText(lastRequest(t, f))
	if !strings.Contains(text, "HOOK-SUMMARY") || !strings.Contains(text, "NOTE FROM HOOK") || strings.Contains(text, "first question") {
		t.Fatalf("after the compaction:\n%s", text)
	}
	if strings.Index(text, "HOOK-SUMMARY") > strings.Index(text, "NOTE FROM HOOK") {
		t.Fatalf("the hook's message is not after the summary:\n%s", text)
	}
}

// A hook that hands core's answer on leaves core's compaction as it is;
// a skip vetoes it.
func TestCompactHookPassThroughAndSkip(t *testing.T) {
	e := compactHookEnv(t, `
let n = 0
export const register = on => {
  on('session.compact', async ($, e, next) => (++n === 1 ? { skip: 'not now' } : next(e)))
}`)
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"first answer"}}, fake.TextStep{Chunks: []string{"<summary>CORE-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"second answer"}})
	e.run(t, "first question")
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "FAILED")
	e.compact(t)
	e.run(t, "second question")
	text := requestText(lastRequest(t, f))
	if !strings.Contains(text, "CORE-SUMMARY") || strings.Contains(text, "first question") {
		t.Fatalf("after core's compaction:\n%s", text)
	}
}
