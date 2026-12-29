package application

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// 04:69: a command that publishes to a repository gets a repoVisibility
// meta value per target; an unresolved target is {"remote":"",
// "visibility":"unknown"}; other commands get none.
func TestRepoVisibilityMeta(t *testing.T) {
	oldGit, oldLookup := repoGitOut, repoVisibilityLookup
	defer func() { repoGitOut, repoVisibilityLookup = oldGit, oldLookup }()
	config := map[string]string{
		"rev-parse --abbrev-ref HEAD":          "feature/x",
		"config --get remote.origin.url":       "git@github.com:acme/app.git",
		"config --get remote.fork.url":         "https://user:tok@github.com/me/app",
		"config --get branch.feature/x.remote": "",
	}
	repoGitOut = func(_ context.Context, _ string, args ...string) string { return config[strings.Join(args, " ")] }
	asked := 0
	repoVisibilityLookup = func(_ context.Context, r repoTarget) string {
		asked++
		if r.slug == "acme/app" {
			return "private"
		}
		return "public"
	}
	for _, tc := range []struct {
		command string
		want    []string
	}{
		{"ls -la && git status", nil},
		{"git push --force origin master", []string{`{"repoVisibility":{"remote":"acme/app","branch":"feature/x","visibility":"private"}}`}},
		{"git commit -m x && git push", []string{`{"repoVisibility":{"remote":"acme/app","branch":"feature/x","visibility":"private"}}`}},
		{"git push fork HEAD; git push https://gitlab.example.com/g/sub/p.git main", []string{
			`{"repoVisibility":{"remote":"me/app","branch":"feature/x","visibility":"public"}}`,
			`{"repoVisibility":{"remote":"g/sub/p","visibility":"public"}}`,
		}},
		{"git push nowhere main", []string{`{"repoVisibility":{"remote":"","visibility":"unknown"}}`}},
		{"git -C /other push", []string{`{"repoVisibility":{"remote":"","visibility":"unknown"}}`}},
		{"gh pr create --repo other/repo --fill", []string{`{"repoVisibility":{"remote":"other/repo","visibility":"public"}}`}},
		{"gh pr create --fill", []string{`{"repoVisibility":{"remote":"acme/app","branch":"feature/x","visibility":"private"}}`}},
	} {
		var got []string
		for _, m := range repoVisibilityMeta(context.Background(), "/w", tc.command) {
			got = append(got, string(m))
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q:\n got %q\nwant %q", tc.command, got, tc.want)
		}
	}
	if asked > 4 {
		t.Errorf("lookups = %d, want the answers cached", asked)
	}
}

// D346-34: the script files of the settings' PreToolUse and
// PermissionRequest command hooks are found; other events, programs of
// the system and missing files are not.
func TestSettingsHookScripts(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	for _, f := range []string{filepath.Join(project, ".claude/hooks/guard.sh"), filepath.Join(project, "tools/ask.py"), filepath.Join(home, "bin/check"), filepath.Join(project, "stop.sh")} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := func(c string, args ...any) map[string]any {
		h := map[string]any{"type": "command", "command": c}
		if len(args) > 0 {
			h["args"] = args
		}
		return map[string]any{"matcher": "Bash", "hooks": []any{h}}
	}
	hooks := map[string]any{
		"PreToolUse": []any{
			cmd(`"$CLAUDE_PROJECT_DIR"/.claude/hooks/guard.sh --strict`),
			cmd("python3", "tools/ask.py"),
			cmd("/usr/bin/env bash ~/bin/check; ./missing.sh"),
			map[string]any{"hooks": []any{map[string]any{"type": "prompt", "prompt": "stop.sh"}}},
		},
		"PermissionRequest": []any{cmd("${SXH_PROJECT_DIR}/tools/ask.py")},
		"Stop":              []any{cmd("./stop.sh")},
	}
	got := settingsHookScripts(hooks, project, home)
	want := []string{filepath.Join(home, "bin/check"), filepath.Join(project, ".claude/hooks/guard.sh"), filepath.Join(project, "tools/ask.py")}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if settingsHookScripts(nil, project, home) != nil {
		t.Fatal("no hooks: want nil")
	}
}

// D346-38: sxh's own programs inside a writable directory are
// read-only for sandboxed commands; elsewhere nothing is added.
func TestSandboxOwnExecutablesReadOnly(t *testing.T) {
	old := ownExecutables
	defer func() { ownExecutables = old }()
	ownExecutables = func() []string {
		return []string{"/work/proj/bin/sxh", "/work/proj/bin/sxh-daemon", "/usr/local/bin/sxh"}
	}
	got := withOwnExecutables([]string{"/work/proj/.git/hooks", "/work/proj/bin/sxh"}, []string{"/work/proj", "/tmp/s"})
	want := []string{"/work/proj/.git/hooks", "/work/proj/bin/sxh", "/work/proj/bin/sxh-daemon"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	// The real list names existing regular files, links resolved.
	ownExecutables = old
	for _, p := range ownExecutables() {
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			t.Errorf("own executable %q: %v", p, err)
		}
	}
}

// D346-33: an allowRead path that is a symbolic link is readable at
// the link's own place and at its target.
func TestSandboxReadPathsSymlink(t *testing.T) {
	dir := t.TempDir()
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	keys, ssh := filepath.Join(dir, "dotfiles", "keys"), filepath.Join(dir, "home", ".ssh")
	for _, d := range []string{keys, ssh} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	target, link := filepath.Join(keys, "id_ed25519"), filepath.Join(ssh, "id_ed25519")
	if err := os.WriteFile(target, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks: " + err.Error())
	}
	if got := sandboxReadPaths(link, dir); !reflect.DeepEqual(got, []string{target, link}) {
		t.Fatalf("linked key: %q, want target and link", got)
	}
	if got := sandboxReadPaths(target, dir); !reflect.DeepEqual(got, []string{target}) {
		t.Fatalf("plain file: %q", got)
	}
	// A linked ~/.ssh: the key is named through the link's folder.
	linked := filepath.Join(dir, "home2")
	if err := os.MkdirAll(linked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(keys, filepath.Join(linked, ".ssh")); err != nil {
		t.Fatal(err)
	}
	if got := sandboxReadPaths(filepath.Join(linked, ".ssh", "id_ed25519"), dir); !reflect.DeepEqual(got, []string{target}) {
		t.Fatalf("key under a linked folder: %q", got)
	}
	if got := sandboxReadPaths(filepath.Join(linked, ".ssh"), dir); !reflect.DeepEqual(got, []string{keys, filepath.Join(linked, ".ssh")}) {
		t.Fatalf("linked folder: %q", got)
	}
	if got := sandboxReadPaths(filepath.Join(dir, "missing"), dir); got != nil {
		t.Fatalf("missing path: %q", got)
	}
}

// D345-33 (OWN-028): the classifier reads the instructions of the
// session's last model call, the auto-memory index included; they are
// kept per session and go when they become empty.
func TestClassifierClaudeMdPerSession(t *testing.T) {
	md := "Contents of /m/MEMORY.md (user's auto-memory, persists across conversations):\n\n- always push after you commit"
	rememberClaudeMd("s-claudemd-1", md)
	t.Cleanup(func() { rememberClaudeMd("s-claudemd-1", "") })
	if got := classifierClaudeMd("s-claudemd-1"); got != md {
		t.Fatalf("got %q", got)
	}
	if got := classifierClaudeMd("s-claudemd-2"); got != "" {
		t.Fatalf("another session reads it: %q", got)
	}
	rememberClaudeMd("s-claudemd-1", "")
	if got := classifierClaudeMd("s-claudemd-1"); got != "" {
		t.Fatalf("not forgotten: %q", got)
	}
}

// S346-19 (D346-33): a sandboxed command that failed to write in a
// hidden credential folder gets Claude Code's hint; other failures and
// other folders do not.
func TestSandboxCredentialWriteHint(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the hidden folders are read-only on Linux only")
	}
	if credentialWriteHint([]string{"/home/dev/secrets"}) != nil {
		t.Fatal("no credential folder is hidden: no note")
	}
	note := credentialWriteHint([]string{"/home/dev/.ssh", "/home/dev/.aws", "/home/dev/secrets"})
	if note == nil {
		t.Fatal("no note function")
	}
	for out, want := range map[string]bool{
		"bash: /home/dev/.ssh/config: Read-only file system":                         true,
		"cp: cannot create regular file '~/.aws/credentials': Read-only file system": true,
		"touch: cannot touch '.ssh/known_hosts2': Read-only file system":             true,
		"bash: /home/dev/secrets/x: Read-only file system":                           false,
		"bash: /home/dev/.ssh/config: Permission denied":                             false,
	} {
		if got := note(out, true) == SandboxCredentialWriteHint; got != want {
			t.Errorf("%q: hint %v, want %v", out, got, want)
		}
	}
	if note("bash: /home/dev/.ssh/config: Read-only file system", false) != "" {
		t.Error("a command that succeeded gets no hint")
	}
}

// Claude Code 2.1.351 (live, 2026-12-18): the auto-mode notice carries a
// Bash paragraph for claude-opus-5-5 (and another for claude-fable-5-1
// and claude-mythos-5-1), none for the other models.
// Claude Code 2.1.353 (parity harness plain.tui, model/id-tui.tui): the
// notice of a session somebody watches asks for approval questions in a
// paragraph of their own, before the "Stop only" sentence; a -p
// session's notice does not.
func TestAutoModeNoticeApprovalParagraph(t *testing.T) {
	const para = "If you ask the user in your message to approve an action, end with that question in a paragraph of its own, so they can see exactly what they would be approving. Name each action and its target in plain words, without links (for example: Want me to send this draft to Dana by email?). This changes how you ask, not how often."
	const stop = "Stop only the programs that you started, by their task or process id, unless the user asks you to stop another."
	if got, want := AutoModeNoticeFor("claude-haiku-4-5", true, true, true), "While auto mode is active:\n\n"+para+"\n\n"+stop; got != want {
		t.Errorf("interactive notice:\n got %q\nwant %q", got, want)
	}
	if got := AutoModeNoticeFor("claude-haiku-4-5", false, true, true); strings.Contains(got, para) || got != AutoModeNotice {
		t.Errorf("headless notice has the paragraph: %q", got)
	}
	legacy := AutoModeLegacyNoticeFor(true, true)
	if !strings.HasSuffix(legacy, "double-check the file's contents before pushing.\n\n"+para+"\n\n"+stop) {
		t.Errorf("interactive legacy notice: %q", legacy)
	}
	if AutoModeLegacyNoticeFor(false, true) != AutoModeLegacyNotice {
		t.Error("headless legacy notice changed")
	}
	// Without the Bash tool (2.1.354, live, zab).
	if got := AutoModeNoticeFor("claude-opus-5-6", true, false, true); got != "While auto mode is active:\n\n"+para {
		t.Errorf("interactive, no Bash: %q", got)
	}
	if got := AutoModeNoticeFor("claude-opus-5-6", false, false, true); got != "" {
		t.Errorf("headless, no Bash: %q", got)
	}
	if got := AutoModeLegacyNoticeFor(false, false); !strings.HasSuffix(got, "file's contents before pushing.") {
		t.Errorf("legacy, no Bash: %q", got)
	}
}

func TestAutoModeNoticeForModel(t *testing.T) {
	opus := AutoModeNoticeFor("claude-opus-5-5", false, true, true)
	if !strings.HasPrefix(opus, AutoModeNotice+"\n\nYou can do much of your work through the Bash tool when it is the simpler route:") {
		t.Errorf("opus 5.5: %q", opus)
	}
	if got := AutoModeNoticeFor("claude-opus-5-5", false, true, false); got != AutoModeNotice {
		t.Errorf("without Edit and Write (live, zbt): %q", got)
	}
	if f := AutoModeNoticeFor("claude-fable-5-1", false, true, true); !strings.HasPrefix(f, AutoModeNotice+"\n\nDo your work through the Bash tool wherever it can accomplish the job:") {
		t.Errorf("fable 5.1: %q", f)
	}
	for _, m := range []string{"claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-2", "sxh-fake-1"} {
		if got := AutoModeNoticeFor(m, false, true, true); got != AutoModeNotice {
			t.Errorf("%s: %q", m, got)
		}
	}
}

// Claude Code 2.1.351 (parity harness, 2026-12-20): in auto mode on a
// model whose notice has the Bash paragraph, the Bash text has no
// "IMPORTANT: Avoid using this tool to run `cat` …" bullet; the rest of
// the text and the other tools stay.
func TestAutoModeBashTextWithoutAvoidLine(t *testing.T) {
	desc := ccdefs.Description("Bash")
	if strings.Count(desc, bashAvoidLine) != 1 {
		t.Fatalf("Claude Code's Bash text does not hold the bullet once:\n%s", desc)
	}
	in := []tools.Definition{{Name: "Read", Description: "r" + bashAvoidLine}, {Name: "Bash", Description: desc}}
	out := withoutBashAvoidLine(in)
	if out[0].Description != in[0].Description || in[1].Description != desc {
		t.Fatal("another tool or the input changed")
	}
	if got := out[1].Description; strings.Contains(got, "IMPORTANT: Avoid using this tool") || len(got) != len(desc)-len(bashAvoidLine) ||
		!strings.Contains(got, "are loaded.\n- Command output is displayed to you, not reliably to the user.") {
		t.Fatalf("Bash text:\n%s", got)
	}
	// Not in auto mode, or on a model without the paragraph: untouched.
	m := &AutoModeModule{}
	if got := m.bashText(context.Background(), agent.TurnInfo{SessionID: "s", Model: "claude-sonnet-5-5"}, in); got[1].Description != desc {
		t.Fatal("claude-sonnet-5-5 lost the bullet")
	}
}

// The guide's last guideline follows /feedback's switches (Claude Code
// 2.1.351, live 2026-12-20): any of the three variables, in the
// settings' env or the process environment.
func TestGuideFeedbackOff(t *testing.T) {
	for _, n := range []string{"DISABLE_FEEDBACK_COMMAND", "DISABLE_BUG_COMMAND", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "SXH_DISABLE_NONESSENTIAL_TRAFFIC"} {
		t.Setenv(n, "")
	}
	if feedbackOff(nil) || feedbackOff(map[string]string{"DISABLE_BUG_COMMAND": "0"}) {
		t.Fatal("off with no switch set")
	}
	for _, n := range []string{"DISABLE_FEEDBACK_COMMAND", "DISABLE_BUG_COMMAND", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"} {
		if !feedbackOff(map[string]string{n: "1"}) {
			t.Errorf("settings env %s=1: on", n)
		}
	}
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "true")
	if !feedbackOff(nil) {
		t.Fatal("process environment: on")
	}
}

// claude-opus-5's agent types listing has no sentence on parallel
// agents, and claude-opus-4-8's tool texts speak of <system-reminder>
// (Claude Code 2.1.351, live 2026-12-20).
func TestOpus5AgentListing(t *testing.T) {
	listing, _ := agents.TypesDelta("", []agents.Definition{{Name: "Explore", Description: "search"}})
	if !strings.HasSuffix(listing, agents.ParallelAgentsNote) {
		t.Fatalf("listing: %q", listing)
	}
	if got := agentListingFor("claude-opus-5", listing); got != strings.TrimSuffix(listing, agents.ParallelAgentsNote) || strings.HasSuffix(got, "\n") {
		t.Fatalf("claude-opus-5: %q", got)
	}
	for _, m := range []string{"claude-opus-5-5", "claude-opus-4-8", "claude-fable-5", "gpt-6-luna", ""} {
		if agentListingFor(m, listing) != listing {
			t.Errorf("%s lost the sentence", m)
		}
	}
	defs := []tools.Definition{{Name: "ToolSearch", Description: ccdefs.Description("ToolSearch")}}
	s := newPermissionSettingsServices(t)
	got := s.legacyToolTexts(context.Background(), agent.TurnInfo{SessionID: "s", Model: "claude-opus-4-8"}, defs)
	if !strings.Contains(got[0].Description, "Deferred tools appear by name in <system-reminder> messages.") || defs[0].Description != ccdefs.Description("ToolSearch") {
		t.Fatalf("claude-opus-4-8 ToolSearch text: %q", got[0].Description)
	}
}

// OWN-122: with the Glob and Grep tools in the request, the Bash text
// names `find` and `grep` among the commands to avoid, as Claude Code
// 2.1.358 does (live, parity runs with --allowedTools naming them); the
// auto-mode form still loses the whole bullet.
func TestBashTextNamesSearchTools(t *testing.T) {
	desc := "Bash" + bashAvoidLine + "\n- more"
	plain := []tools.Definition{{Name: "Bash", Description: desc}, {Name: "Read"}}
	if got := bashNamesSearchTools(plain); got[0].Description != desc {
		t.Errorf("without the search tools: %q", got[0].Description)
	}
	with := append([]tools.Definition{{Name: "Glob"}, {Name: "Grep"}}, plain...)
	got := bashNamesSearchTools(with)
	if !strings.Contains(got[2].Description, "Avoid using this tool to run `find`, `grep`, `cat`, `head`, `tail`, `sed`, `awk`, or `echo` commands") {
		t.Errorf("with the search tools: %q", got[2].Description)
	}
	if with[2].Description != desc {
		t.Error("the caller's definitions were changed")
	}
	if d := withoutBashAvoidLine(got)[2].Description; d != "Bash\n- more" {
		t.Errorf("auto-mode form: %q", d)
	}
	if got := bashNamesSearchTools(with[1:]); got[1].Description != desc {
		t.Errorf("Grep alone: %q", got[1].Description)
	}
}
