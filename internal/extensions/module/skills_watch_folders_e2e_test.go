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
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

// OWN-064: the skill watcher watches exactly Claude Code 2.1.337's
// folders (`me()`); the folders it does not watch (managed, above the
// workspace, nested, an added directory's commands) are held as first
// read: a change there is not live, and shows at the next reload of a
// watched change or at /reload-skills (extensions.reload).

// writeAt writes a file at an absolute path.
func writeAt(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skillDoc(name, desc string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\nbody\n"
}

// sessionAt creates a session on a folder.
func sessionAt(t *testing.T, e *env, dir string) string {
	t.Helper()
	ctx := context.Background()
	created, err := e.c.SessionCreate(ctx, "ext", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := e.c.SessionAttach(ctx, sid, "admin"); err != nil {
		t.Fatal(err)
	}
	return sid
}

func wantDesc(t *testing.T, e *env, sid, name, desc string) {
	t.Helper()
	c, ok := commandByName(t, e, sid, name)
	if !ok || c.Description != desc {
		t.Fatalf("%s = %+v (listed %v), want description %q", name, c, ok, desc)
	}
}

// TestSkillWatchNotLiveOutsideWatchedFolders: a session in a folder of
// a git repository reads the managed skills, the repository root's
// skills and (once touched) a nested folder's, but none of these
// folders is watched: an edit there sends no files_changed and the
// lists keep what was read, past the snapshot's 3 s lifetime. A change
// in a watched folder reloads everything, the held folders included;
// extensions.reload (/reload-skills) does too, with no event needed.
func TestSkillWatchNotLiveOutsideWatchedFolders(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	writeAt(t, managed, "{}")
	t.Setenv(settings.EnvManagedFile, managed)
	managedSkill := filepath.Join(dir, ".claude", "skills", "mgd", "SKILL.md")
	writeAt(t, managedSkill, skillDoc("mgd", "managed v1"))

	e := fullEnv(t, map[string]string{
		".git/HEAD":                            "ref: refs/heads/main\n",
		".claude/skills/up/SKILL.md":           skillDoc("up", "parent v1"),
		"sub/.claude/skills/own/SKILL.md":      skillDoc("own", "own v1"),
		"sub/pkg/.claude/skills/nest/SKILL.md": skillDoc("nest", "nested v1"),
		"sub/pkg/a.txt":                        "a\n",
	}, func(c *config.Config) {})
	ctx := context.Background()
	sub := filepath.Join(e.ws, "sub")
	for _, d := range []string{e.ws, sub} {
		if _, err := e.c.WorkspaceTrustSet(ctx, d, true); err != nil {
			t.Fatal(err)
		}
	}
	sid := sessionAt(t, e, sub)
	// The nested folder joins once a file under it is read.
	args, _ := json.Marshal(map[string]any{"file_path": filepath.Join(sub, "pkg", "a.txt")})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "touch", Match: "^touch$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: args}}},
			{Text: []string{"done"}},
		}},
	}})
	if tr := e.run(e.c, sid, "touch"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	wantDesc(t, e, sid, "mgd", "managed v1")
	wantDesc(t, e, sid, "up", "parent v1")
	wantDesc(t, e, sid, "own", "own v1")
	wantDesc(t, e, sid, "nest", "nested v1")
	r := watchReloads(t, e, sid)
	time.Sleep(1500 * time.Millisecond) // the watcher's first look

	writeAt(t, managedSkill, skillDoc("mgd", "managed v2"))
	e.write(".claude/skills/up/SKILL.md", skillDoc("up", "parent v2"))
	e.write(".claude/skills/up2/SKILL.md", skillDoc("up2", "parent new"))
	e.write("sub/pkg/.claude/skills/nest/SKILL.md", skillDoc("nest", "nested v2"))
	r.quiet(4 * time.Second) // longer than the snapshot's lifetime
	wantDesc(t, e, sid, "mgd", "managed v1")
	wantDesc(t, e, sid, "up", "parent v1")
	wantDesc(t, e, sid, "nest", "nested v1")
	if _, ok := commandByName(t, e, sid, "up2"); ok {
		t.Fatal("a skill new in a folder above the workspace is live")
	}

	// A change in a watched folder: everything is read again.
	e.write("sub/.claude/skills/own/SKILL.md", skillDoc("own", "own v2"))
	r.want(extmodule.ReasonFilesChanged)
	wantDesc(t, e, sid, "own", "own v2")
	wantDesc(t, e, sid, "mgd", "managed v2")
	wantDesc(t, e, sid, "up", "parent v2")
	wantDesc(t, e, sid, "up2", "parent new")
	wantDesc(t, e, sid, "nest", "nested v2")

	// Unwatched again, then /reload-skills.
	e.write(".claude/skills/up/SKILL.md", skillDoc("up", "parent v3"))
	r.quiet(4 * time.Second)
	wantDesc(t, e, sid, "up", "parent v2")
	if err := e.c.Do(ctx, "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	wantDesc(t, e, sid, "up", "parent v3")
}

// TestSkillWatchAddedDirCommandsNotLive: an added directory's
// .claude/skills is watched, its .claude/commands is not (Claude Code
// watches only the skills of each added directory).
func TestSkillWatchAddedDirCommandsNotLive(t *testing.T) {
	t.Parallel()
	extra := t.TempDir()
	writeAt(t, filepath.Join(extra, ".claude", "commands", "xc.md"), "---\ndescription: extra cmd v1\n---\nx\n")
	writeAt(t, filepath.Join(extra, ".claude", "skills", "xs", "SKILL.md"), skillDoc("xs", "extra skill v1"))
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	if _, err := e.c.SessionAddDir(ctx, sid, extra); err != nil {
		t.Fatal(err)
	}
	wantDesc(t, e, sid, "xc", "extra cmd v1")
	wantDesc(t, e, sid, "xs", "extra skill v1")
	r := watchReloads(t, e, sid)
	time.Sleep(1500 * time.Millisecond)
	writeAt(t, filepath.Join(extra, ".claude", "commands", "xc.md"), "---\ndescription: extra cmd v2\n---\nx\n")
	r.quiet(4 * time.Second)
	wantDesc(t, e, sid, "xc", "extra cmd v1")
	writeAt(t, filepath.Join(extra, ".claude", "skills", "xs", "SKILL.md"), skillDoc("xs", "extra skill v2"))
	r.want(extmodule.ReasonFilesChanged)
	wantDesc(t, e, sid, "xs", "extra skill v2")
	wantDesc(t, e, sid, "xc", "extra cmd v2")
}

// fakeWorktree makes wt a linked git worktree of main, as `git worktree
// add` lays it out.
func fakeWorktree(t *testing.T, main, wt string) {
	t.Helper()
	gitDir := filepath.Join(main, ".git", "worktrees", filepath.Base(wt))
	writeAt(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeAt(t, filepath.Join(gitDir, "commondir"), "../..\n")
	writeAt(t, filepath.Join(gitDir, "gitdir"), filepath.Join(wt, ".git")+"\n")
	writeAt(t, filepath.Join(wt, ".git"), "gitdir: "+gitDir+"\n")
}

// TestSkillWatchWorktreeFallback: a session in a linked git worktree
// without its own .claude/skills loads the main checkout's skills,
// commands and agents, and watches the main checkout's .claude/skills
// (not its commands), as Claude Code 2.1.346 does live. Once the
// worktree has a .claude/skills of its own, that one is watched and
// the main checkout's skills no longer load.
func TestSkillWatchWorktreeFallback(t *testing.T) {
	t.Parallel()
	main := t.TempDir()
	e := fullEnv(t, nil, nil)
	wt := filepath.Join(e.ws, "wt")
	fakeWorktree(t, main, wt)
	writeAt(t, filepath.Join(main, ".claude", "skills", "ms", "SKILL.md"), skillDoc("ms", "main skill v1"))
	writeAt(t, filepath.Join(main, ".claude", "commands", "mc.md"), "---\ndescription: main cmd v1\n---\nx\n")
	writeAt(t, filepath.Join(main, ".claude", "agents", "ma.md"), "---\nname: ma\ndescription: main agent\n---\nYou are main.\n")
	ctx := context.Background()
	for _, d := range []string{wt, main} {
		if _, err := e.c.WorkspaceTrustSet(ctx, d, true); err != nil {
			t.Fatal(err)
		}
	}
	sid := sessionAt(t, e, wt)
	wantDesc(t, e, sid, "ms", "main skill v1")
	wantDesc(t, e, sid, "mc", "main cmd v1")
	defs, err := e.c.AgentDefinitions(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if !hasAgent(defs, "ma", "main agent") {
		t.Fatalf("agents = %+v", defs.Definitions)
	}
	r := watchReloads(t, e, sid)
	time.Sleep(1500 * time.Millisecond)

	writeAt(t, filepath.Join(main, ".claude", "commands", "mc.md"), "---\ndescription: main cmd v2\n---\nx\n")
	r.quiet(4 * time.Second)
	wantDesc(t, e, sid, "mc", "main cmd v1")

	writeAt(t, filepath.Join(main, ".claude", "skills", "ms", "SKILL.md"), skillDoc("ms", "main skill v2"))
	r.want(extmodule.ReasonFilesChanged)
	wantDesc(t, e, sid, "ms", "main skill v2")
	wantDesc(t, e, sid, "mc", "main cmd v2")

	// The worktree's own skills folder appears: watched from then on,
	// and the main checkout's skills are no longer read.
	writeAt(t, filepath.Join(wt, ".claude", "skills", "own", "SKILL.md"), skillDoc("own", "worktree skill"))
	r.want(extmodule.ReasonFilesChanged)
	wantDesc(t, e, sid, "own", "worktree skill")
	if _, ok := commandByName(t, e, sid, "ms"); ok {
		t.Fatal("the main checkout's skill still loads beside the worktree's own folder")
	}
}

func hasAgent(defs *client.AgentDefinitions, name, desc string) bool {
	for _, d := range defs.Definitions {
		if d.Name == name && d.Description == desc {
			return true
		}
	}
	return false
}

// TestSkillWatchAgentsFolders: Claude Code watches the user's and the
// project's agents folders and reloads its agents on a change
// (reloadCommandsAndAgents: the Agent tool's list, the "@" list). sxh
// watches the same folders, reads its agents again and tells the
// session (files_changed), whose TUI reads the agents again.
func TestSkillWatchAgentsFolders(t *testing.T) {
	t.Parallel()
	userAgents := t.TempDir()
	e := fullEnv(t, nil, func(c *config.Config) { c.Agents.UserDir = userAgents })
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	// The session's lists are read (the TUI does at its start): the
	// watcher follows its workspace from then on.
	if _, err := e.c.CommandsList(ctx, sid); err != nil {
		t.Fatal(err)
	}
	r := watchReloads(t, e, sid)
	time.Sleep(1500 * time.Millisecond)

	agentsHave := func(name, desc string) bool {
		defs, err := e.c.AgentDefinitions(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		return hasAgent(defs, name, desc)
	}
	writeAt(t, filepath.Join(userAgents, "helper.md"), "---\nname: helper\ndescription: user helper v1\n---\nHelp.\n")
	r.want(extmodule.ReasonFilesChanged)
	if !agentsHave("helper", "user helper v1") {
		t.Fatal("the user's new agent is not listed")
	}
	writeAt(t, filepath.Join(userAgents, "helper.md"), "---\nname: helper\ndescription: user helper v2\n---\nHelp.\n")
	r.want(extmodule.ReasonFilesChanged)
	if !agentsHave("helper", "user helper v2") {
		t.Fatal("the user's edited agent is not listed")
	}
	// The project's agents folder, created while the session runs.
	e.write(".claude/agents/proj.md", "---\nname: proj\ndescription: project agent\n---\nWork.\n")
	r.want(extmodule.ReasonFilesChanged)
	if !agentsHave("proj", "project agent") {
		t.Fatal("the project's new agent is not listed")
	}
}

// TestSkillWatchNewFolderGate: a folder of the watch list created while
// the session runs is looked at once it has files in it (an empty one
// waits); ConfigChange hooks of source "skills" are asked about it with
// the folder's path before it is watched, and a folder they refuse is
// never watched (Claude Code's "look for new folders", `Ee()`).
// /reload-skills still loads its files.
func TestSkillWatchNewFolderGate(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "cc.jsonl")
	e := newEnv(t, envOpts{
		files: map[string]string{"~/skills/old/SKILL.md": skillDoc("old", "old")},
		configure: func(c *config.Config) {
			c.Hooks.ConfigChange = hookList(config.HookSpec{Matcher: "skills",
				Command: `cat >> '` + logf + `'; echo >> '` + logf + `'; exit 2`})
		},
	})
	sid := e.session(e.c, "admin")
	r := watchReloads(t, e, sid)
	if _, err := e.c.CommandsList(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if err := os.MkdirAll(e.path("~/commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond)
	if b, _ := os.ReadFile(logf); len(b) != 0 {
		t.Fatalf("ConfigChange ran for an empty folder:\n%s", b)
	}
	e.write("~/commands/hello.md", "---\ndescription: hello\n---\nHi\n")
	folder, _ := json.Marshal(e.path("~/commands"))
	waitFor(t, "the ConfigChange hook on the new folder", func() bool {
		b, _ := os.ReadFile(logf)
		return strings.Contains(string(b), `"file_path":`+string(folder))
	})
	r.quiet(3 * time.Second)
	e.write("~/commands/hello.md", "---\ndescription: hello again\n---\nHi\n")
	r.quiet(3 * time.Second)
	b, _ := os.ReadFile(logf)
	if n := strings.Count(string(b), `"hook_event_name":"ConfigChange"`); n != 1 {
		t.Fatalf("ConfigChange ran %d times, want once (a refused folder is not watched):\n%s", n, b)
	}
	if _, ok := commandByName(t, e, sid, "hello"); ok {
		t.Fatal("the refused folder's command is listed")
	}
	if err := e.c.Do(context.Background(), "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	wantDesc(t, e, sid, "hello", "hello again")
}

// TestSkillWatchAgentsHeld: Claude Code caches its agent definitions
// (agentDefinitions) until a watched change, /reload-skills or
// /reload-plugins clears them, so an agent edited in a folder nobody
// watches (the managed folder, a project folder above the working
// directory) shows only after the next reload. sxh holds each agents
// folder as first read the same way.
func TestSkillWatchAgentsHeld(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	writeAt(t, managed, "{}")
	t.Setenv(settings.EnvManagedFile, managed)
	managedAgent := filepath.Join(dir, ".claude", "agents", "mgd.md")
	agentDoc := func(name, desc string) string {
		return "---\nname: " + name + "\ndescription: " + desc + "\n---\nWork.\n"
	}
	writeAt(t, managedAgent, agentDoc("mgd", "managed v1"))
	e := fullEnv(t, map[string]string{
		".git/HEAD":                     "ref: refs/heads/main\n",
		".claude/agents/up.md":          agentDoc("up", "parent v1"),
		"sub/.claude/agents/own.md":     agentDoc("own", "own v1"),
		"sub/.claude/skills/s/SKILL.md": skillDoc("s", "s"),
	}, func(c *config.Config) {})
	ctx := context.Background()
	sub := filepath.Join(e.ws, "sub")
	for _, d := range []string{e.ws, sub} {
		if _, err := e.c.WorkspaceTrustSet(ctx, d, true); err != nil {
			t.Fatal(err)
		}
	}
	sid := sessionAt(t, e, sub)
	if _, err := e.c.CommandsList(ctx, sid); err != nil {
		t.Fatal(err)
	}
	r := watchReloads(t, e, sid)
	time.Sleep(1500 * time.Millisecond) // the watcher's first look
	want := func(name, desc string) {
		t.Helper()
		defs, err := e.c.AgentDefinitions(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		if !hasAgent(defs, name, desc) {
			t.Fatalf("agent %s: want %q, have %+v", name, desc, defs.Definitions)
		}
	}
	want("mgd", "managed v1")
	want("up", "parent v1")
	want("own", "own v1")

	writeAt(t, managedAgent, agentDoc("mgd", "managed v2"))
	e.write(".claude/agents/up.md", agentDoc("up", "parent v2"))
	r.quiet(4 * time.Second)
	want("mgd", "managed v1")
	want("up", "parent v1")

	// A change in a watched folder reads every folder again.
	e.write("sub/.claude/agents/own.md", agentDoc("own", "own v2"))
	r.want(extmodule.ReasonFilesChanged)
	want("own", "own v2")
	want("mgd", "managed v2")
	want("up", "parent v2")

	// Unwatched again, then /reload-skills (extensions.reload).
	e.write(".claude/agents/up.md", agentDoc("up", "parent v3"))
	r.quiet(4 * time.Second)
	want("up", "parent v2")
	if err := e.c.Do(ctx, "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	want("up", "parent v3")
}

// TestAgentsProjectConfigRoot: with --project-config-root the project
// agents come from that folder (and the folders above it), not from
// the working directory, and a linked worktree's main checkout is not
// read, as Claude Code's agent loader starts from gr() and skips O9r.
func TestAgentsProjectConfigRoot(t *testing.T) {
	t.Parallel()
	agentDoc := func(name, desc string) string {
		return "---\nname: " + name + "\ndescription: " + desc + "\n---\nWork.\n"
	}
	e := fullEnv(t, map[string]string{
		"main/.claude/agents/mainonly.md": agentDoc("mainonly", "main"),
		"wt/.claude/agents/wtonly.md":     agentDoc("wtonly", "wt"),
		"cfg/.claude/agents/cfgonly.md":   agentDoc("cfgonly", "cfg"),
		"cfg/.git":                        "gitdir: nowhere\n",
	}, func(c *config.Config) {})
	main, wt, cfg := filepath.Join(e.ws, "main"), filepath.Join(e.ws, "wt2"), filepath.Join(e.ws, "cfg")
	fakeWorktree(t, main, wt)
	ctx := context.Background()
	for _, d := range []string{main, wt, cfg} {
		if _, err := e.c.WorkspaceTrustSet(ctx, d, true); err != nil {
			t.Fatal(err)
		}
	}
	plain := sessionAt(t, e, wt)
	defs, err := e.c.AgentDefinitions(ctx, plain)
	if err != nil {
		t.Fatal(err)
	}
	if !hasAgent(defs, "mainonly", "main") {
		t.Fatal("a worktree without agents does not read the main checkout's")
	}
	sid := sessionAt(t, e, wt)
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "project_config_root": cfg}, nil); err != nil {
		t.Fatal(err)
	}
	defs, err = e.c.AgentDefinitions(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if !hasAgent(defs, "cfgonly", "cfg") {
		t.Fatalf("the config root's agent is missing: %+v", defs.Definitions)
	}
	if hasAgent(defs, "mainonly", "main") {
		t.Fatal("the main checkout's agent loads under a config root")
	}
}

// TestOutputStylesProjectFoldersHeld: Claude Code 2.1.346 (live) reads
// .claude/output-styles from every project folder up to the git root (a
// nearer folder wins a name) and keeps the styles as first read for the
// life of the process: an edited or new style file shows neither after
// a watched change nor after /reload-skills or /reload-plugins. sxh
// holds each folder until the workspace's last session ends.
func TestOutputStylesProjectFoldersHeld(t *testing.T) {
	t.Parallel()
	styleDoc := func(name, desc string) string {
		return "---\nname: " + name + "\ndescription: " + desc + "\n---\nBe it.\n"
	}
	var ext *extmodule.Module
	e := newEnv(t, envOpts{module: func(m *extmodule.Module) { ext = m }, files: map[string]string{
		".git/HEAD":                        "ref: refs/heads/main\n",
		".claude/output-styles/up.md":      styleDoc("upstyle", "up v1"),
		".claude/output-styles/dup.md":     styleDoc("dup", "dup from parent"),
		"sub/.claude/output-styles/own.md": styleDoc("ownstyle", "own v1"),
		"sub/.sxh/output-styles/dup.md":    styleDoc("dup", "dup from sub"),
		"sub/.claude/skills/s/SKILL.md":    skillDoc("s", "s v1"),
	}})
	ctx := context.Background()
	sub := filepath.Join(e.ws, "sub")
	e.trust.trust(e.ws)
	e.trust.trust(sub)
	sid := sessionAt(t, e, sub)
	if _, err := e.c.CommandsList(ctx, sid); err != nil {
		t.Fatal(err)
	}
	r := watchReloads(t, e, sid)
	time.Sleep(1500 * time.Millisecond) // the watcher's first look
	styles := func(sid string) map[string]string {
		t.Helper()
		l, err := e.c.OutputStyleList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, s := range l.Styles {
			out[s.Name] = s.Description
		}
		return out
	}
	want := func(sid string, w map[string]string) {
		t.Helper()
		have := styles(sid)
		for k, v := range w {
			if have[k] != v {
				t.Fatalf("style %s = %q, want %q (all: %v)", k, have[k], v, have)
			}
		}
	}
	want(sid, map[string]string{"upstyle": "up v1", "ownstyle": "own v1", "dup": "dup from sub"})

	e.write(".claude/output-styles/up.md", styleDoc("upstyle", "up v2"))
	e.write("sub/.claude/output-styles/own.md", styleDoc("ownstyle", "own v2"))
	e.write("sub/.claude/output-styles/new.md", styleDoc("newstyle", "new v1"))
	e.write("sub/.claude/skills/s/SKILL.md", skillDoc("s", "s v2"))
	r.want(extmodule.ReasonFilesChanged)
	if err := e.c.Do(ctx, "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	want(sid, map[string]string{"upstyle": "up v1", "ownstyle": "own v1", "newstyle": ""})

	// The workspace's last session ends: the next one reads afresh.
	if err := e.c.Do(ctx, "session.archive", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the watcher to let the workspace go", func() bool {
		running, n := ext.SkillWatchState()
		return !running && n == 0
	})
	next := sessionAt(t, e, sub)
	want(next, map[string]string{"upstyle": "up v2", "ownstyle": "own v2", "newstyle": "new v1"})
}
