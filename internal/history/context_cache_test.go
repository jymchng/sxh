package history_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/events/subscription"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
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
// removed, which count at the very next call; a skill added, which
// counts once the skill watcher applied it after its debounce; a
// project MCP server added); then after a compaction, a turn after it,
// and in a fork (PERF-DMN-10, -12: the session's mapped history kept
// in memory is dropped too).
//
// PERF-DMN-10: the request preview (system prompt, tools, messages) and
// the report are kept in SessionState between changes; at each step the
// cached request equals a from-scratch assembly too, after agents,
// workflows, the permission mode, the model and the workspace's trust
// changed as well (TestPreviewCachedEqualsFresh in the extensions
// module covers MCP servers and plugins).
func TestContextCachedEqualsFresh(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		// Workflows on (the setup turns them off by default).
		c.SystemSettings = json.RawMessage(`{"enableWorkflows": true}`)
	}})
	raw := func() string {
		t.Helper()
		var rep map[string]any
		if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid}, &rep); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rep)
		p, err := e.d.App.PreviewRequest(ctx(t), e.sid)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := json.Marshal(struct {
			Model, System string
			Tools, Msgs   any
		}{p.Model, p.System, p.Tools, p.Messages})
		return string(b) + "\n" + string(req)
	}
	check := func(step string) string {
		t.Helper()
		cached := raw()
		// A read right after a reload can race a late watcher event (the
		// agents folder is watched): that invalidation builds the request
		// once more with the same content. Nothing changes after it, so
		// one of a few reads in a row must hit the cache.
		var again string
		hit := false
		for i := 0; i < 3 && !hit; i++ {
			hits, _ := application.PromptStateCounters()
			again = raw()
			h, _ := application.PromptStateCounters()
			hit = h > hits
		}
		if !hit {
			t.Errorf("%s: the second read built the request again (no hit)", step)
		}
		e.d.App.DB().ForgetCachedRows()
		e.d.App.ForgetSessionStates()
		fresh := raw()
		if cached != fresh || again != fresh {
			t.Fatalf("%s: cached session.context or request differs from a fresh one:\ncached %s\nagain  %s\nfresh  %s", step, cached, again, fresh)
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

	// Outside edits of the instruction files, no session change in
	// between: the instructions block stays as the conversation first
	// sent it (Claude Code 2.1.347 and later, D347-18), so the request
	// does not change; a resume adds what differs
	// (internal/server TestInstructionsStayAsFirstSentAndAreReReadAtResume).
	same := func(step, before string) string {
		t.Helper()
		if after := raw(); after != before {
			t.Fatalf("%s: session.context changed:\n%s\nwas\n%s", step, after, before)
		}
		return check(step)
	}
	claude := filepath.Join(e.ws, "CLAUDE.md")
	write(claude, "# Project\n\nAlways answer in French.\n")
	cur = same("CLAUDE.md created", cur)
	write(claude, "# Project\n\nAlways answer in French, and keep every answer under twenty words long.\n")
	cur = same("CLAUDE.md edited", cur)
	rule := filepath.Join(e.ws, ".claude", "rules", "style.md")
	write(rule, "Use tabs for indentation in every Go file you write or edit.\n")
	cur = same("rule file created", cur)
	if err := os.Remove(claude); err != nil {
		t.Fatal(err)
	}
	cur = same("CLAUDE.md removed", cur)
	// reloaded runs edit and waits for the extensions module to apply
	// it (extensions.reloaded with reason): the skill watcher applies a
	// change after its debounce, and its apply changes the prompt
	// generation (the held folders are dropped). Read before, the apply
	// could land between the cached read and the second one, of this
	// step or of the next.
	reloaded := func(reason string, edit func()) {
		t.Helper()
		sub := e.d.App.Bus().Subscribe(e.sid, subscription.Ephemeral, 256)
		defer sub.Unsubscribe()
		edit()
		wctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for {
			ev, ok := sub.Next(wctx)
			if !ok {
				t.Fatalf("no extensions.reloaded %q", reason)
			}
			if ev.Type == extmodule.EventExtensionsReloaded && strings.Contains(string(ev.Payload), `"`+reason+`"`) {
				return
			}
		}
	}
	reloaded(extmodule.ReasonFilesChanged, func() {
		write(filepath.Join(e.ws, ".claude", "skills", "deploy", "SKILL.md"),
			"---\nname: deploy\ndescription: Deploy the service to the staging cluster and check its health.\n---\n\nRun make deploy.\n")
	})
	cur = check("skill added")
	// A project MCP server (not loaded while the workspace is not
	// trusted: it joins the view at "workspace trusted" below, waiting
	// for the user's approval).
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

	// setTrust records a trust decision and waits for the settings
	// module to tell the session (settings.changed, reason trust: its
	// poll sees the decision a moment later and changes the inputs
	// again then).
	setTrust := func(trusted bool) {
		t.Helper()
		sub := e.d.App.Bus().Subscribe(e.sid, subscription.Ephemeral, 256)
		defer sub.Unsubscribe()
		if _, err := e.c.WorkspaceTrustSet(ctx(t), e.ws, trusted); err != nil {
			t.Fatal(err)
		}
		wctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for {
			ev, ok := sub.Next(wctx)
			if !ok {
				t.Fatalf("trust %t: no settings.changed", trusted)
			}
			if ev.Type == "settings.changed" && strings.Contains(string(ev.Payload), `"trust"`) {
				return
			}
		}
	}
	// The workspace trusted (project agents and workflows load), agents
	// (a watched folder: told at a turn), workflows (read at every
	// request), the permission mode, the model, the trust withdrawn.
	setTrust(true)
	cur = check("workspace trusted")
	afterTurns := func(step, want string) string {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); !strings.Contains(raw(), want) && time.Now().Before(deadline); {
			f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
			e.run(t, "next")
		}
		got := check(step)
		if !strings.Contains(got, want) {
			t.Fatalf("%s: %q never showed: %s", step, want, got)
		}
		return got
	}
	write(filepath.Join(e.ws, ".claude", "agents", "reviewer.md"), "---\nname: reviewer\ndescription: Reviews diffs for bugs.\n---\nYou review.\n")
	cur = afterTurns("agent added", "Reviews diffs for bugs.")
	write(filepath.Join(e.ws, ".claude", "workflows", "release.js"), "export const meta = { name: 'release', description: 'Cut a release of the service.' }\nreturn 'ok'\n")
	cur = afterTurns("workflow added", "Cut a release of the service.")
	if _, err := e.c.SessionConfigure(ctx(t), e.sid, client.ConfigureOptions{PermissionMode: client.String("plan")}); err != nil {
		t.Fatal(err)
	}
	cur = check("permission mode plan")
	if _, err := e.c.SessionConfigure(ctx(t), e.sid, client.ConfigureOptions{PermissionMode: client.String("default")}); err != nil {
		t.Fatal(err)
	}
	cur = check("permission mode default")
	if _, err := e.c.SessionConfigure(ctx(t), e.sid, client.ConfigureOptions{Model: client.String("sxh-fake-2")}); err != nil {
		t.Fatal(err)
	}
	cur = changed("model changed", cur)
	setTrust(false)
	check("workspace untrusted")

	fork, err := e.c.SessionFork(ctx(t), e.sid, client.ForkOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.sid = fork.ID
	check("in a fork")
}
