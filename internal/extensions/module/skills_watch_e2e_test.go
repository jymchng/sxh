package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// Live skill and command reload (OWN-063): the daemon watches the skill
// and command folders of a workspace with sessions and sends
// extensions.reloaded {reason: "files_changed"} when what the session
// lists changed, as Claude Code 2.1.346 reloads its "/" menu live.

// reloadWatch reads a session's extensions.reloaded events.
type reloadWatch struct {
	t      *testing.T
	stream *client.EventStream
}

func watchReloads(t *testing.T, e *env, sid string) *reloadWatch {
	t.Helper()
	stream, err := e.c.Subscribe(context.Background(), sid, 0, 256)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stream.Unsubscribe)
	return &reloadWatch{t: t, stream: stream}
}

// next waits for the next extensions.reloaded event and returns its
// reason ("" after the timeout).
func (r *reloadWatch) next(timeout time.Duration) string {
	r.t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case env, ok := <-r.stream.C:
			if !ok {
				r.t.Fatal("stream closed")
			}
			if env.Type != "extensions.reloaded" {
				continue
			}
			var p struct {
				Reason string `json:"reason"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			return p.Reason
		case <-deadline:
			return ""
		}
	}
}

// want waits for an extensions.reloaded of a reason.
func (r *reloadWatch) want(reason string) {
	r.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if got := r.next(time.Until(deadline)); got == reason {
			return
		}
	}
	r.t.Fatalf("no extensions.reloaded of reason %q", reason)
}

// quiet checks that no extensions.reloaded comes for a while.
func (r *reloadWatch) quiet(d time.Duration) {
	r.t.Helper()
	if got := r.next(d); got != "" {
		r.t.Fatalf("unexpected extensions.reloaded %q", got)
	}
}

func commandByName(t *testing.T, e *env, sid, name string) (client.CommandInfo, bool) {
	t.Helper()
	list, err := e.c.CommandsList(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list.Commands {
		if c.Name == name {
			return c, true
		}
	}
	return client.CommandInfo{}, false
}

// testSkillWatch adds, edits and removes a SKILL.md and a command file
// while a session is open: each change is told to the session before
// anything asked for its lists, and commands.list then shows it. The
// commands folder does not exist when the session starts.
func testSkillWatch(t *testing.T, poll bool) {
	e := newEnv(t, envOpts{
		skillWatchPoll: poll,
		files:          map[string]string{"~/skills/old/SKILL.md": "---\nname: old\ndescription: old skill\n---\nbody\n"},
	})
	sid := e.session(e.c, "admin")
	r := watchReloads(t, e, sid)
	if _, ok := commandByName(t, e, sid, "old"); !ok {
		t.Fatal("old skill not listed")
	}
	// Let the watcher take its first look (the folder list is read
	// again every second; polling compares with the first look).
	time.Sleep(1500 * time.Millisecond)

	e.write("~/skills/fresh/SKILL.md", "---\nname: fresh\ndescription: a new skill\nargument-hint: <what>\n---\nbody\n")
	r.want(extmodule.ReasonFilesChanged)
	if c, ok := commandByName(t, e, sid, "fresh"); !ok || c.Description != "a new skill" || c.ArgumentHint != "<what>" {
		t.Fatalf("fresh = %+v, %v", c, ok)
	}

	e.write("~/skills/fresh/SKILL.md", "---\nname: fresh\ndescription: edited\n---\nbody\n")
	r.want(extmodule.ReasonFilesChanged)
	if c, _ := commandByName(t, e, sid, "fresh"); c.Description != "edited" {
		t.Fatalf("fresh after the edit = %+v", c)
	}

	if err := os.RemoveAll(e.path("~/skills/fresh")); err != nil {
		t.Fatal(err)
	}
	r.want(extmodule.ReasonFilesChanged)
	if _, ok := commandByName(t, e, sid, "fresh"); ok {
		t.Fatal("removed skill still listed")
	}

	// A folder created after the start: ~/commands.
	e.write("~/commands/hello.md", "---\ndescription: say hello\n---\nHello\n")
	r.want(extmodule.ReasonFilesChanged)
	if c, ok := commandByName(t, e, sid, "hello"); !ok || c.Description != "say hello" {
		t.Fatalf("hello = %+v, %v", c, ok)
	}
	if err := os.Remove(e.path("~/commands/hello.md")); err != nil {
		t.Fatal(err)
	}
	r.want(extmodule.ReasonFilesChanged)
	if _, ok := commandByName(t, e, sid, "hello"); ok {
		t.Fatal("removed command still listed")
	}

	// A file that is no skill or command changes nothing.
	e.write("~/skills/old/notes.txt", "x")
	r.quiet(2 * time.Second)
}

func TestSkillWatchFilesChanged(t *testing.T) {
	t.Parallel()
	testSkillWatch(t, false)
}

// TestSkillWatchPolling: the same where file notifications cannot be had.
func TestSkillWatchPolling(t *testing.T) {
	t.Parallel()
	testSkillWatch(t, true)
}

// TestSkillWatchDebounce: several files written at once are one reload:
// one ConfigChange run (with the batch's first path) and one event.
func TestSkillWatchDebounce(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "cc.jsonl")
	e := newEnv(t, envOpts{
		files: map[string]string{"~/skills/old/SKILL.md": "---\nname: old\ndescription: old\n---\nbody\n"},
		configure: func(c *config.Config) {
			c.Hooks.ConfigChange = hookList(config.HookSpec{Matcher: "skills", Command: `cat >> '` + logf + `'; echo >> '` + logf + `'`})
		},
	})
	sid := e.session(e.c, "admin")
	r := watchReloads(t, e, sid)
	if _, err := e.c.CommandsList(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	for _, n := range []string{"a", "b", "c", "d"} {
		e.write("~/skills/"+n+"/SKILL.md", "---\nname: "+n+"\ndescription: skill "+n+"\n---\nbody\n")
	}
	r.want(extmodule.ReasonFilesChanged)
	r.quiet(2 * time.Second)
	b, _ := os.ReadFile(logf)
	runs := strings.Count(string(b), `"hook_event_name":"ConfigChange"`)
	if runs != 1 || !strings.Contains(string(b), `"source":"skills"`) || !strings.Contains(string(b), "SKILL.md") {
		t.Fatalf("ConfigChange runs = %d:\n%s", runs, b)
	}
	for _, n := range []string{"a", "b", "c", "d"} {
		if _, ok := commandByName(t, e, sid, n); !ok {
			t.Fatalf("skill %s not listed", n)
		}
	}
}

// TestSkillWatchConfigChangeBlocks: a ConfigChange hook that blocks a
// skill reload keeps the skills in effect (Claude Code: "ConfigChange
// hook blocked skill reload (N paths)"), past the snapshot's lifetime
// too; /reload-skills (extensions.reload) loads them without asking.
func TestSkillWatchConfigChangeBlocks(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "cc.jsonl")
	e := newEnv(t, envOpts{
		files: map[string]string{"~/skills/old/SKILL.md": "---\nname: old\ndescription: old\n---\nbody\n"},
		configure: func(c *config.Config) {
			c.Hooks.ConfigChange = hookList(config.HookSpec{Matcher: "skills",
				Command: `cat >> '` + logf + `'; echo >> '` + logf + `'; echo "no skill edits" >&2; exit 2`})
		},
	})
	e.trust.trust(e.ws)
	sid := e.session(e.c, "admin")
	// An added directory's skills are held too.
	extra := t.TempDir()
	if err := os.MkdirAll(filepath.Join(extra, ".claude", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionAddDir(context.Background(), sid, extra); err != nil {
		t.Fatal(err)
	}
	r := watchReloads(t, e, sid)
	if _, err := e.c.CommandsList(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	e.write("~/skills/delta/SKILL.md", "---\nname: delta\ndescription: while blocked\n---\nbody\n")
	if err := os.MkdirAll(filepath.Join(extra, ".claude", "skills", "extra"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extra, ".claude", "skills", "extra", "SKILL.md"), []byte("---\nname: extra\ndescription: added dir\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the ConfigChange hook", func() bool {
		b, _ := os.ReadFile(logf)
		return strings.Contains(string(b), "SKILL.md")
	})
	// Longer than the snapshot's lifetime (3 s): still the old list.
	r.quiet(4 * time.Second)
	for _, name := range []string{"delta", "extra"} {
		if _, ok := commandByName(t, e, sid, name); ok {
			t.Fatalf("a blocked skill reload took effect: %s", name)
		}
	}
	b, _ := os.ReadFile(logf)
	runs := strings.Count(string(b), `"hook_event_name":"ConfigChange"`)
	if runs < 1 || runs > 2 {
		t.Fatalf("ConfigChange ran %d times:\n%s", runs, b)
	}
	if err := e.c.Do(context.Background(), "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"delta", "extra"} {
		if _, ok := commandByName(t, e, sid, name); !ok {
			t.Fatalf("extensions.reload did not load the held skill %s", name)
		}
	}
	b, _ = os.ReadFile(logf)
	if n := strings.Count(string(b), `"hook_event_name":"ConfigChange"`); n != runs {
		t.Fatalf("extensions.reload ran ConfigChange hooks (%d runs, %d before)", n, runs)
	}
}

// TestSkillWatchStops: the watcher follows a workspace while it has
// sessions and ends with the last one, and with the daemon.
func TestSkillWatchStops(t *testing.T) {
	t.Parallel()
	var ext *extmodule.Module
	e := newEnv(t, envOpts{module: func(m *extmodule.Module) { ext = m }})
	sid := e.session(e.c, "admin")
	if _, err := e.c.CommandsList(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	if running, n := ext.SkillWatchState(); !running || n != 1 {
		t.Fatalf("watcher running=%v workspaces=%d", running, n)
	}
	if _, err := e.c.SessionArchive(context.Background(), sid, "other"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the watcher to end", func() bool {
		running, n := ext.SkillWatchState()
		return !running && n == 0
	})
	other := e.session(e.c, "admin")
	if _, err := e.c.CommandsList(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	if running, _ := ext.SkillWatchState(); !running {
		t.Fatal("watcher not started again")
	}
	e.d.Stop()
	if running, _ := ext.SkillWatchState(); running {
		t.Fatal("watcher still running after the daemon stopped")
	}
}

// TestNestedSkillsWithheldBySandbox: once the Bash sandbox is on in a
// session, a nested folder's skills no longer join it when a file under
// it is read (Claude Code 2.1.346: sandboxed commands can write there);
// skills.list says so (nested_withheld) for /skills' note.
func TestNestedSkillsWithheldBySandbox(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"pkg/web/.claude/skills/nested/SKILL.md": "---\ndescription: Nested.\n---\nNESTED-BODY\n",
		"pkg/web/src/a.txt":                      "a\n",
	}, func(c *config.Config) { c.Sandbox.Enabled = true })
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	args, _ := json.Marshal(map[string]any{"file_path": filepath.Join(e.ws, "pkg/web/src/a.txt")})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "touch", Match: "^touch$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: args}}},
			{Text: []string{"done"}},
		}},
	}})
	if tr := e.run(e.c, sid, "touch"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if _, ok := skillMap(t, e, sid)["nested"]; ok {
		t.Fatal("a nested skill joined with the sandbox on")
	}
	var res struct {
		NestedWithheld bool `json:"nested_withheld"`
	}
	if err := e.c.Do(ctx, "skills.list", map[string]any{"session_id": sid}, &res); err != nil || !res.NestedWithheld {
		t.Fatalf("skills.list nested_withheld = %v, %v", res.NestedWithheld, err)
	}
}
