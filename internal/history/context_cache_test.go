package history_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestContextCachedEqualsFresh (PERF-DMN-07): session.context, answered
// with the history kept in memory (read incrementally), is exactly what
// a read with every cache dropped gives, at every step of a session:
// new, after turns, after a configuration change, after a settings
// change, after a rewind, and after edits outside the session with no
// session change in between (an instructions file edited, created and
// removed, a skill added, a project MCP server added), which count at
// the very next call; then after a compaction, a turn after it, and in
// a fork (PERF-DMN-10, -12: the session's mapped history kept in memory
// is dropped too).
func TestContextCachedEqualsFresh(t *testing.T) {
	e := setup(t, daemontest.Options{})
	raw := func() string {
		t.Helper()
		var rep map[string]any
		if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid}, &rep); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rep)
		return string(b)
	}
	check := func(step string) string {
		t.Helper()
		cached := raw()
		again := raw()
		e.d.App.DB().ForgetCachedRows()
		e.d.App.ForgetSessionStates()
		fresh := raw()
		if cached != fresh || again != fresh {
			t.Fatalf("%s: cached session.context differs from a fresh one:\ncached %s\nagain  %s\nfresh  %s", step, cached, again, fresh)
		}
		return fresh
	}
	write := func(p, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	changed := func(step, before string) string {
		t.Helper()
		after := raw() // the very next call, before any cache is dropped
		if after == before {
			t.Fatalf("%s: session.context did not change:\n%s", step, after)
		}
		check(step)
		return after
	}
	check("new session")
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 1200, OutputTokens: 10}},
		fake.TextStep{Chunks: []string{"second answer, a bit longer than the first one"}, Usage: providers.Usage{InputTokens: 1300, OutputTokens: 12}},
		fake.TextStep{Chunks: []string{"third answer"}, Usage: providers.Usage{InputTokens: 1400, OutputTokens: 5}},
		fake.TextStep{Chunks: []string{"<summary>SUMMARY OF THE TALK</summary>"}},
		fake.TextStep{Chunks: []string{"answer after the compaction"}},
	)
	first := e.run(t, "hello")
	check("after a turn")
	e.run(t, "and again")
	cur := check("after a second turn")

	if _, err := e.c.SessionConfigure(ctx(t), e.sid, client.ConfigureOptions{SystemPrompt: client.String("You are terse. Answer in one line, with no preamble at all.")}); err != nil {
		t.Fatal(err)
	}
	cur = changed("after session.configure", cur)

	// Outside edits, no session change in between.
	claude := filepath.Join(e.ws, "CLAUDE.md")
	write(claude, "# Project\n\nAlways answer in French.\n")
	cur = changed("CLAUDE.md created", cur)
	write(claude, "# Project\n\nAlways answer in French, and keep every answer under twenty words long.\n")
	cur = changed("CLAUDE.md edited", cur)
	rule := filepath.Join(e.ws, ".claude", "rules", "style.md")
	write(rule, "Use tabs for indentation in every Go file you write or edit.\n")
	cur = changed("rule file created", cur)
	if err := os.Remove(claude); err != nil {
		t.Fatal(err)
	}
	cur = changed("CLAUDE.md removed", cur)
	write(filepath.Join(e.ws, ".claude", "skills", "deploy", "SKILL.md"),
		"---\nname: deploy\ndescription: Deploy the service to the staging cluster and check its health.\n---\n\nRun make deploy.\n")
	cur = check("skill added")
	// A project MCP server (waiting for the user's approval: not
	// started, but part of the workspace's extensions view).
	write(filepath.Join(e.ws, ".mcp.json"), `{"mcpServers": {"notes": {"command": "notes-server", "args": ["--stdio"]}}}`)
	cur = check("MCP server added")

	// A settings file: the settings poll picks it up within a second or
	// two; then the cached answer equals a fresh one.
	write(filepath.Join(e.ws, ".claude", "settings.json"), `{"autoCompactWindow": 150000}`)
	for deadline := time.Now().Add(10 * time.Second); raw() == cur && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	check("after a settings change")

	if _, err := e.c.SessionRewind(ctx(t), e.sid, first, client.RewindOptions{}); err != nil {
		t.Fatal(err)
	}
	check("after a rewind")

	e.run(t, "a third question")
	cur = check("a turn after the rewind")
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
	cur = changed("after a compaction", cur)
	e.run(t, "after the compaction")
	check("a turn after the compaction")

	fork, err := e.c.SessionFork(ctx(t), e.sid, client.ForkOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.sid = fork.ID
	check("in a fork")
}
