package sxhhome

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/lockfile"
)

// STORE-01: ~/.sxh, SXH_CONFIG_DIR and the global file follow Claude
// Code's rules for ~/.claude, CLAUDE_CONFIG_DIR and .claude.json.
func TestDirAndGlobalFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(EnvDir, "")
	if got := Dir(); got != filepath.Join(home, ".sxh") {
		t.Fatalf("Dir = %q", got)
	}
	if got := GlobalFile(); got != filepath.Join(home, ".sxh.json") {
		t.Fatalf("GlobalFile = %q", got)
	}
	if Overridden() {
		t.Fatal("not overridden")
	}
	alt := filepath.Join(home, "alt")
	t.Setenv(EnvDir, alt)
	if got := Dir(); got != alt {
		t.Fatalf("Dir = %q", got)
	}
	if got := GlobalFile(); got != filepath.Join(alt, ".sxh.json") {
		t.Fatalf("GlobalFile = %q", got)
	}
	t.Setenv(EnvDir, "relative/dir") // not absolute: ignored
	if got := Dir(); got != filepath.Join(home, ".sxh") {
		t.Fatalf("Dir = %q", got)
	}
	// The daemon's layout is the default one for the default directory,
	// and self-contained for another data directory.
	t.Setenv(EnvDir, "")
	if l := For(filepath.Join(home, ".sxh")); l.GlobalFile() != filepath.Join(home, ".sxh.json") {
		t.Fatalf("default layout global = %q", l.GlobalFile())
	}
	if l := For(filepath.Join(home, "data")); l.GlobalFile() != filepath.Join(home, "data", ".sxh.json") {
		t.Fatalf("custom layout global = %q", l.GlobalFile())
	}
}

func TestProjectSlugIsClaudeCodes(t *testing.T) {
	for in, want := range map[string]string{
		"/root/golang_projects/sxh":      "-root-golang-projects-sxh",
		"/tmp/claude-0/s/1/cc/proj":      "-tmp-claude-0-s-1-cc-proj",
		"/home/me/My App.v2/":            "-home-me-My-App-v2",
		"/home/me/.config/x":             "-home-me--config-x",
		"/srv/données":                   "-srv-donn-es",
		"/a/" + strings.Repeat("x", 300): "",
	} {
		got := ProjectSlug(in)
		if want == "" {
			if len(got) != maxSlug+13 || !strings.HasPrefix(got, "-a-xxx") {
				t.Fatalf("long slug %d %q", len(got), got)
			}
			if got == ProjectSlug("/a/"+strings.Repeat("x", 301)) {
				t.Fatal("long paths must not collide")
			}
			continue
		}
		if got != want {
			t.Errorf("ProjectSlug(%q) = %q, want %q", in, got, want)
		}
	}
	l := At("/h")
	if got := l.Transcript("/w/p", "ses-1"); got != "/h/projects/-w-p/ses-1.jsonl" {
		t.Fatal(got)
	}
	if got := l.SubagentTranscript("/w/p", "ses-1", "a1"); got != "/h/projects/-w-p/ses-1/subagents/agent-a1.jsonl" {
		t.Fatal(got)
	}
	if got := l.Todos("ses-1"); got != "/h/todos/ses-1-agent-ses-1.json" {
		t.Fatal(got)
	}
	if got := l.ProjectMemory("/w/p"); got != "/h/projects/-w-p/memory" {
		t.Fatal(got)
	}
}

// STORE-02: history lines are Claude Code's; lines of earlier sxh
// versions are read and converted.
func TestHistoryCodec(t *testing.T) {
	dir := t.TempDir()
	at := time.UnixMilli(1796635219486).UTC()
	long := strings.Repeat("x", PasteInlineMax+1)
	line, err := EncodeHistory(dir, HistoryPrompt{Time: at, Project: "/p", SessionID: "s"},
		"[Pasted text #1 +2 lines] and [Pasted text #2 +9 lines] end", map[int]string{1: "short\npaste", 2: long, 3: "unused"})
	if err != nil {
		t.Fatal(err)
	}
	var rec HistoryRecord
	if err := json.Unmarshal(line, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Timestamp != 1796635219486 || rec.Project != "/p" || rec.SessionID != "s" || len(rec.PastedContents) != 2 {
		t.Fatalf("record %+v", rec)
	}
	if pc := rec.PastedContents["1"]; pc.Content != "short\npaste" || pc.ContentHash != "" || pc.Type != "text" || pc.ID != 1 {
		t.Fatalf("inline paste %+v", pc)
	}
	pc := rec.PastedContents["2"]
	if pc.Content != "" || pc.ContentHash != PasteHash(long) {
		t.Fatalf("cached paste %+v", pc)
	}
	if b, err := os.ReadFile(filepath.Join(dir, pc.ContentHash+".txt")); err != nil || string(b) != long {
		t.Fatalf("paste file: %v", err)
	}
	p, ok := DecodeHistory(dir, line)
	if !ok || p.Text != "short\npaste and "+long+" end" || !p.Time.Equal(at) || p.Project != "/p" {
		t.Fatalf("decoded %+v %v", p.Project, ok)
	}
	// The cache file is gone (cleanup): the placeholder stays.
	_ = os.Remove(filepath.Join(dir, pc.ContentHash+".txt"))
	if p, _ := DecodeHistory(dir, line); !strings.Contains(p.Text, "[Pasted text #2 +9 lines]") {
		t.Fatalf("missing paste: %q", p.Text[:40])
	}
	// A line of an earlier version.
	old := []byte(`{"ts":"2026-01-02T03:04:05Z","workspace":"/w","session_id":"s9","text":"hello"}`)
	p, ok = DecodeHistory(dir, old)
	if !ok || p.Text != "hello" || p.Project != "/w" || p.SessionID != "s9" || p.Time.Year() != 2026 {
		t.Fatalf("legacy %+v %v", p, ok)
	}
	conv := ConvertHistory(append(append(old, '\n'), append(line, []byte("\nnot json\n")...)...))
	lines := strings.Split(strings.TrimSpace(string(conv)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"display":"hello"`) || !strings.Contains(lines[0], `"project":"/w"`) || lines[1] != string(line) {
		t.Fatalf("converted:\n%s", conv)
	}
	for _, bad := range []string{`{}`, `{"display":""}`, `{"text":""}`, `nope`} {
		if _, ok := DecodeHistory(dir, []byte(bad)); ok {
			t.Errorf("%s accepted", bad)
		}
	}
}

// STORE-03: the global file keeps unknown keys, is private, and its
// previous versions go to backups/ (five are kept).
func TestGlobalFile(t *testing.T) {
	root := t.TempDir()
	l := At(filepath.Join(root, "home"))
	seed := `{"numStartups": 3, "futureKey": {"a": 1}, "projects": {"/p": {"hasTrustDialogAccepted": true, "mcpServers": {"x": {}}, "allowedTools": []}}}`
	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.GlobalFile(), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	g, err := l.RecordStartup("1.2.3", time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC), false)
	if err != nil {
		t.Fatal(err)
	}
	if g.NumStartups != 4 || g.FirstStartVersion != "1.2.3" || g.FirstStartTime != "2026-12-07T09:00:00.000Z" || g.HasCompletedOnboarding {
		t.Fatalf("%+v", g)
	}
	// The first start with a configured provider completes the
	// onboarding; a later version does not redo it.
	if g, err = l.RecordStartup("1.2.4", time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC), true); err != nil || !g.HasCompletedOnboarding || g.LastOnboardingVersion != "1.2.4" {
		t.Fatalf("%+v %v", g, err)
	}
	if g, err = l.RecordStartup("1.2.5", time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), true); err != nil || g.LastOnboardingVersion != "1.2.4" || g.LastVersion != "1.2.5" || g.FirstStartVersion != "1.2.3" {
		t.Fatalf("%+v %v", g, err)
	}
	if err := l.RecordReleaseNotesSeen("1.2.5"); err != nil {
		t.Fatal(err)
	}
	if g, _ = l.ReadGlobal(); g.LastReleaseNotesSeen != "1.2.5" || g.NumStartups != 6 {
		t.Fatalf("%+v", g)
	}
	if err := l.UpdateGlobal(func(g *Global) error {
		p := g.ProjectState("/p")
		p.LastSessionID, p.LastCost = "ses-1", 0.25
		p.LastModelUsage = map[string]ModelUsage{"m": {InputTokens: 10, CostUSD: 0.25}}
		g.ProjectState("/q").HasTrustDialogAccepted = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(l.GlobalFile())
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if string(m["futureKey"]) == "" || string(m["numStartups"]) != "6" {
		t.Fatalf("keys lost: %s", raw)
	}
	var projects map[string]map[string]json.RawMessage
	_ = json.Unmarshal(m["projects"], &projects)
	if string(projects["/p"]["mcpServers"]) == "" || string(projects["/p"]["lastSessionId"]) != `"ses-1"` ||
		string(projects["/p"]["hasTrustDialogAccepted"]) != "true" || string(projects["/q"]["allowedTools"]) != "[]" {
		t.Fatalf("projects: %s", m["projects"])
	}
	if fi, _ := os.Stat(l.GlobalFile()); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// One backup (the seed); a second change within the minute adds none.
	names := backupNames(l.Backups(), ".sxh.json.backup.")
	if len(names) != 1 {
		t.Fatalf("backups %v", names)
	}
	if b, _ := os.ReadFile(filepath.Join(l.Backups(), names[0])); string(b) != seed {
		t.Fatalf("backup content %s", b)
	}
	// Older backups beyond five are dropped.
	for i := 0; i < 7; i++ {
		_ = os.WriteFile(filepath.Join(l.Backups(), ".sxh.json.backup."+string(rune('1'+i))), []byte("{}"), 0o600)
	}
	_ = os.Remove(filepath.Join(l.Backups(), names[0]))
	_ = l.UpdateGlobal(func(g *Global) error { g.PromptQueueUseCount++; return nil })
	if names = backupNames(l.Backups(), ".sxh.json.backup."); len(names) != backupKeep {
		t.Fatalf("kept %v", names)
	}
	// An unchanged state writes nothing; a broken file is left alone.
	before, _ := os.Stat(l.GlobalFile())
	_ = l.UpdateGlobal(func(*Global) error { return nil })
	if after, _ := os.Stat(l.GlobalFile()); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("rewritten without a change")
	}
	_ = os.WriteFile(l.GlobalFile(), []byte("{broken"), 0o600)
	if err := l.UpdateGlobal(func(g *Global) error { g.NumStartups = 99; return nil }); err == nil {
		t.Fatal("broken file must not be overwritten")
	}
	if b, _ := os.ReadFile(l.GlobalFile()); string(b) != "{broken" {
		t.Fatalf("file changed: %s", b)
	}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

// STORE-04: the directories of earlier versions move into ~/.sxh once,
// nothing is overwritten, and the old paths still resolve.
func TestMigrateUser(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".sxh")
	lg := Legacy{ConfigDirs: []string{filepath.Join(root, ".config", "sxh")}, StateDir: filepath.Join(root, ".local", "state", "sxh"),
		DataDir: filepath.Join(root, ".local", "share", "sxh")}
	writeTree(t, lg.ConfigDirs[0], map[string]string{
		"settings.json": `{"a":1}`, "tui.json": `{"theme":"dark"}`, "agents/x.md": "agent", "skills/s/SKILL.md": "skill",
	})
	writeTree(t, lg.StateDir, map[string]string{
		"history.jsonl":    `{"ts":"2026-01-02T03:04:05Z","workspace":"/w","session_id":"s","text":"old prompt"}` + "\n",
		"tui/drafts.json":  `{}`,
		"crash-1.log":      "boom",
		"feedback-2.json":  "{}",
		"something-else.x": "x",
	})
	// The new directory already has a tui.json and an agent: they win.
	writeTree(t, home, map[string]string{"tui.json": `{"theme":"new"}`, "agents/y.md": "mine",
		"history.jsonl": `{"display":"new prompt","pastedContents":{},"timestamp":1,"project":"/w"}` + "\n"})

	rep, err := MigrateUser(home, lg)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(home, "settings.json")) != `{"a":1}` || read(t, filepath.Join(home, "agents", "x.md")) != "agent" ||
		read(t, filepath.Join(home, "agents", "y.md")) != "mine" || read(t, filepath.Join(home, "skills", "s", "SKILL.md")) != "skill" {
		t.Fatal("config entries not moved")
	}
	if read(t, filepath.Join(home, "tui.json")) != `{"theme":"new"}` || read(t, filepath.Join(lg.ConfigDirs[0], "tui.json")) != `{"theme":"dark"}` {
		t.Fatal("a conflicting file must stay on both sides")
	}
	if len(rep.Kept) != 1 || !strings.HasSuffix(rep.Kept[0], "tui.json") {
		t.Fatalf("kept %v", rep.Kept)
	}
	hist := strings.Split(strings.TrimSpace(read(t, filepath.Join(home, "history.jsonl"))), "\n")
	if len(hist) != 2 || !strings.Contains(hist[0], `"display":"old prompt"`) || !strings.Contains(hist[1], "new prompt") {
		t.Fatalf("history %v", hist)
	}
	if read(t, filepath.Join(home, "debug", "crash-1.log")) != "boom" || read(t, filepath.Join(home, "feedback-bundles", "feedback-2.json")) != "{}" ||
		read(t, filepath.Join(home, "tui", "drafts.json")) != "{}" || read(t, filepath.Join(home, "something-else.x")) != "x" {
		t.Fatal("state entries not moved")
	}
	// The emptied state directory is a link to the new one; the config
	// directory still has its kept file and stays a directory.
	if dst, err := os.Readlink(lg.StateDir); err != nil || dst != home {
		t.Fatalf("state link %q %v", dst, err)
	}
	if fi, _ := os.Lstat(lg.ConfigDirs[0]); !fi.IsDir() {
		t.Fatal("config dir with a kept file must stay")
	}
	if read(t, filepath.Join(lg.StateDir, "tui", "drafts.json")) != "{}" {
		t.Fatal("old path does not resolve")
	}
	// Again: nothing to do, nothing changes.
	rep2, err := MigrateUser(home, lg)
	if err != nil || len(rep2.Moved) != 0 || len(rep2.Linked) != 0 {
		t.Fatalf("second run %+v %v", rep2, err)
	}
	if len(strings.Split(strings.TrimSpace(read(t, filepath.Join(home, "history.jsonl"))), "\n")) != 2 {
		t.Fatal("history duplicated")
	}
}

func TestMigrateData(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".sxh")
	legacy := filepath.Join(root, ".local", "share", "sxh")
	writeTree(t, legacy, map[string]string{
		"sxh.db": "db", "sxh.db-wal": "wal", "sxh-daemon.log": "log", "http.token": "tok", "artifacts/ab/abcd": "blob",
		"plans/ses-1.md": "plan", "worktrees/r/w/.git": "gitdir: x", "sxh.sock": "", "run/x": "",
	})
	// A daemon of the earlier version holds the lock: nothing moves.
	held, err := lockfile.Acquire(filepath.Join(legacy, "sxh.db.lock"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = MigrateData(home, legacy)
	var running *ErrLegacyDaemon
	if !errors.As(err, &running) || running.PID != os.Getpid() || running.Dir != legacy {
		t.Fatalf("err = %v", err)
	}
	if read(t, filepath.Join(legacy, "sxh.db")) != "db" {
		t.Fatal("moved under a live daemon")
	}
	if _, err := os.Stat(filepath.Join(home, "sxh.db")); err == nil {
		t.Fatal("moved under a live daemon")
	}
	_ = held.Release()

	rep, err := MigrateData(home, legacy)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"sxh.db": "db", "sxh.db-wal": "wal", "debug/sxh-daemon.log": "log", "http.token": "tok",
		"artifacts/ab/abcd": "blob", "plans/ses-1.md": "plan", "worktrees/r/w/.git": "gitdir: x"} {
		if read(t, filepath.Join(home, name)) != want {
			t.Fatalf("%s not moved", name)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "sxh.sock")); err == nil {
		t.Fatal("the dead daemon's socket must not move")
	}
	// Old absolute paths (worktrees, tokens) resolve through the link.
	if dst, _ := os.Readlink(legacy); dst != home || len(rep.Linked) != 1 {
		t.Fatalf("link %q %v", dst, rep.Linked)
	}
	if read(t, filepath.Join(legacy, "worktrees", "r", "w", ".git")) != "gitdir: x" {
		t.Fatal("old path does not resolve")
	}
	// A second legacy directory beside an existing database stays.
	legacy2 := filepath.Join(root, "other")
	writeTree(t, legacy2, map[string]string{"sxh.db": "other"})
	rep, err = MigrateData(home, legacy2)
	if err != nil || len(rep.Kept) != 1 || read(t, filepath.Join(home, "sxh.db")) != "db" || read(t, filepath.Join(legacy2, "sxh.db")) != "other" {
		t.Fatalf("%+v %v", rep, err)
	}
}

// The automatic move never runs in a Go test, with an overridden
// directory, or when turned off.
func TestAutoMigrateGuards(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv(EnvDir, "")
	writeTree(t, filepath.Join(home, ".config", "sxh"), map[string]string{"settings.json": "{}"})
	rep, err := AutoMigrateUser()
	if err != nil || !rep.Empty() {
		t.Fatalf("migrated in a test: %+v %v", rep, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".sxh")); err == nil {
		t.Fatal("created ~/.sxh")
	}
	lg := DefaultLegacy()
	if len(lg.ConfigDirs) == 0 || lg.ConfigDirs[0] != filepath.Join(home, ".config", "sxh") ||
		lg.StateDir != filepath.Join(home, ".local", "state", "sxh") || lg.DataDir != filepath.Join(home, ".local", "share", "sxh") {
		t.Fatalf("legacy %+v", lg)
	}
	// Home inside the legacy directory, or the reverse, is refused.
	if usable(filepath.Join(home, ".config", "sxh"), filepath.Join(home, ".config", "sxh", "new")) ||
		usable(filepath.Join(home, ".config", "sxh"), filepath.Join(home, ".config")) || usable("", home) {
		t.Fatal("nested directories accepted")
	}
}
