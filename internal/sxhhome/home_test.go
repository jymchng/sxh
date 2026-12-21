package sxhhome

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	// A line as the documented by-hand conversion writes it
	// (docs/cc-parity/claude-storage.md §7).
	byHand := []byte(`{"display": "héllo \"q\"", "pastedContents": {}, "timestamp": 1767323045123, "project": "/w", "sessionId": ""}`)
	if p, ok := DecodeHistory(dir, byHand); !ok || p.Text != `héllo "q"` || p.Project != "/w" || p.Time.UnixMilli() != 1767323045123 {
		t.Fatalf("converted line %+v %v", p, ok)
	}
	// A line of the shape versions up to 0.1.27 wrote is not a prompt.
	old := []byte(`{"ts":"2026-01-02T03:04:05Z","workspace":"/w","session_id":"s9","text":"hello"}`)
	if _, ok := DecodeHistory(dir, old); ok {
		t.Fatal("a line of the old shape was accepted")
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
	if prev, updated, err := l.RecordReleaseNotesSeen("1.2.5"); err != nil || prev != "" || updated {
		t.Fatal(prev, updated, err)
	}
	if g, _ = l.ReadGlobal(); g.LastReleaseNotesSeen != "1.2.5" || g.NumStartups != 6 {
		t.Fatalf("%+v", g)
	}
	// The first showing after an update moves the earlier version to
	// versionBeforeUpdate (Claude Code 2.1.346); later showings keep it.
	if prev, updated, err := l.RecordReleaseNotesSeen("1.2.6"); err != nil || prev != "1.2.5" || !updated {
		t.Fatal(prev, updated, err)
	}
	if prev, updated, err := l.RecordReleaseNotesSeen("1.2.6"); err != nil || prev != "1.2.5" || updated {
		t.Fatal(prev, updated, err)
	}
	if g, _ = l.ReadGlobal(); g.LastReleaseNotesSeen != "1.2.6" || g.VersionBeforeUpdate != "1.2.5" {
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

// STORE-04, STORE-09: the keys Claude Code 2.1.339 writes that sxh has a
// use for. A project object the file did not have gets Claude Code's
// default object; one that is there is not completed. The first start
// writes migrationVersion 15, `sxh install` the installer's three keys,
// and messageIdleNotifThresholdMs is read with its default of 60000.
func TestGlobalFileClaudeCodeKeys(t *testing.T) {
	l := At(filepath.Join(t.TempDir(), "home"))
	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := `{"projects": {"/old": {"hasTrustDialogAccepted": true}}}`
	if err := os.WriteFile(l.GlobalFile(), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := l.RecordStartup("1.0.0", time.Now(), false)
	if err != nil || g.MigrationVersion != 15 {
		t.Fatalf("migrationVersion = %d, %v", g.MigrationVersion, err)
	}
	if err := l.UpdateGlobal(func(g *Global) error {
		g.MigrationVersion = 12 // a value that is there stays
		g.ProjectState("/new").HasTrustDialogAccepted = true
		g.ProjectState("/old").LastSessionID = "ses-1"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if g, _ = l.RecordStartup("1.0.0", time.Now(), false); g.MigrationVersion != 12 {
		t.Fatalf("migrationVersion = %d, want the stored 12", g.MigrationVersion)
	}
	raw, _ := os.ReadFile(l.GlobalFile())
	var file struct {
		Projects map[string]map[string]json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"allowedTools": "[]", "mcpContextUris": "[]", "mcpServers": "{}", "enabledMcpjsonServers": "[]",
		"disabledMcpjsonServers": "[]", "hasTrustDialogAccepted": "true",
		"hasClaudeMdExternalIncludesApproved": "false", "hasClaudeMdExternalIncludesWarningShown": "false",
	}
	fresh := file.Projects["/new"]
	if len(fresh) != len(want) {
		t.Fatalf("new project = %s", raw)
	}
	for k, v := range want {
		if string(fresh[k]) != v {
			t.Fatalf("new project %s = %s, want %s", k, fresh[k], v)
		}
	}
	old := file.Projects["/old"]
	if _, ok := old["mcpContextUris"]; ok || string(old["lastAPIDurationWithoutRetries"]) != "0" || string(old["lastSessionId"]) != `"ses-1"` {
		t.Fatalf("old project = %s", raw)
	}

	if d := l.MessageIdleNotifThreshold(); d != time.Minute {
		t.Fatalf("idle threshold = %v, want Claude Code's 60 s", d)
	}
	if err := l.RecordNativeInstall(); err != nil {
		t.Fatal(err)
	}
	if err := l.UpdateGlobal(func(g *Global) error {
		g.SetRaw(KeyMessageIdleNotifThresholdMs, json.RawMessage("1500"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if d := l.MessageIdleNotifThreshold(); d != 1500*time.Millisecond {
		t.Fatalf("idle threshold = %v", d)
	}
	g, _ = l.ReadGlobal()
	if string(g.Raw("installMethod")) != `"native"` || string(g.Raw("autoUpdates")) != "false" || string(g.Raw("autoUpdatesProtectedForNative")) != "true" {
		t.Fatalf("install keys = %s %s %s", g.Raw("installMethod"), g.Raw("autoUpdates"), g.Raw("autoUpdatesProtectedForNative"))
	}
}

// Knowledge 02:47 (OWN-039): CLAUDE_CODE_PROJECT_DIR_NAME names the
// project's folder; Claude Code 2.1.337 (ECl) takes 1 to 64 letters,
// digits, "_" or "-" and no Windows device name.
func TestProjectDirName(t *testing.T) {
	for _, ok := range []string{"my-proj", "A_b-9", "x", strings.Repeat("a", 64), "console", "com", "lpt10"} {
		if got := ProjectDirName(ok); got != ok {
			t.Errorf("ProjectDirName(%q) = %q, want the value", ok, got)
		}
	}
	for _, bad := range []string{"", strings.Repeat("a", 65), "a b", "a/b", "..", "a.b", "é", "con", "CON", "Prn", "aux", "nul", "com1", "COM9", "lpt0", "LPT7"} {
		if got := ProjectDirName(bad); got != "" {
			t.Errorf("ProjectDirName(%q) = %q, want it refused", bad, got)
		}
	}
	l := For("/data")
	if got := l.ProjectNamed("/home/me/app", "my-proj"); got != filepath.Join("/data", ProjectsDir, "my-proj") {
		t.Fatalf("named: %s", got)
	}
	if got := l.ProjectNamed("/home/me/app", ""); got != l.Project("/home/me/app") {
		t.Fatalf("not named: %s", got)
	}
}

// D352-07: a config directory variable that still holds "~" is named
// at startup; other values that are not full paths are not (Claude Code
// 2.1.352 warns for `~` and `~/…` only).
func TestTildeNotice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, v := range []string{"~", "~/.cfg"} {
		t.Setenv(EnvDir, v)
		short, long := TildeNotice()
		if short != "SXH_CONFIG_DIR needs a full path · ~ isn't expanded" {
			t.Errorf("%q: short = %q", v, short)
		}
		if want := "SXH_CONFIG_DIR needs a full path. ~ isn't expanded, so " + filepath.Join(home, ".sxh") + " is used"; long != want {
			t.Errorf("%q: long = %q, want %q", v, long, want)
		}
	}
	for _, v := range []string{"", "rel/x", "./x", "~user/x", filepath.Join(home, "alt")} {
		t.Setenv(EnvDir, v)
		if short, long := TildeNotice(); short != "" || long != "" {
			t.Errorf("%q: notice %q, %q", v, short, long)
		}
	}
}
