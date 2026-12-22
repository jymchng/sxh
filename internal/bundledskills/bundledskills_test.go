package bundledskills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/instructions"
)

// testdata/cc holds the prompts Claude Code sent for each bundled skill
// (captured in print mode with no arguments, "_0", and with the
// arguments "ARGSX", "_A"; 2.1.337, re-captured from 2.1.346 on
// 2026-12-13, when dataviz, update-config, claude-api and /doctor
// prompt-audit changed and the others did not; see
// docs/cc-parity/captures/cc-2.1.346/bundled-skills; re-captured from
// 2.1.353 on 2026-12-20, when claude-api, dataviz, debug, doctor,
// plugin-authoring, run-skill-generator and update-config changed; see
// docs/cc-parity/captures/cc-2.1.353/bundled-skills; claude-api and
// /doctor prompt-audit re-captured from 2.1.354 on 2026-12-22, see
// docs/cc-parity/captures/cc-2.1.354/bundled-skills), with the parity
// substitutions applied and
// the paths written {{DIR}} (the skill's files), {{HOME}} (the user
// configuration directory), {{WS}} (the workspace) and {{SID}} (the
// session).

type testFacts struct {
	ws, home string
	git      bool
	agent    bool
	debug    DebugLog
	loop     *LoopFile
	// noClaudeAPI: the session has no claude-api skill.
	noClaudeAPI bool
	// machine are /doctor's machine checks.
	machine []MachineCheck
}

func (f *testFacts) MachineChecks() []MachineCheck { return f.machine }

func (f *testFacts) Workspace() string { return f.ws }
func (f *testFacts) SessionID() string { return "sid1" }
func (f *testFacts) HasSkill(name string) bool {
	return name == ClaudeAPIName && !f.noClaudeAPI
}
func (f *testFacts) UserDir() string    { return f.home }
func (f *testFacts) GitRepo() bool      { return f.git }
func (f *testFacts) WorktreeHook() bool { return false }
func (f *testFacts) AgentTool() bool    { return f.agent }
func (f *testFacts) Debug() DebugLog    { return f.debug }
func (f *testFacts) LoopFile() (LoopFile, bool) {
	if f.loop == nil {
		return LoopFile{}, false
	}
	return *f.loop, true
}

func cc(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "cc", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// sameText fails with the first differing line.
func sameText(t *testing.T, name, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			t.Fatalf("%s: line %d differs (got %d lines, Claude Code %d)\n got: %q\nwant: %q", name, i+1, len(g), len(w), gl, wl)
		}
	}
	t.Fatalf("%s differs", name)
}

func TestPromptsAreClaudeCodes(t *testing.T) {
	f := &testFacts{ws: "/ws", home: "/home/u/.sxh", git: true, agent: true,
		// The capture's machine: a 4 ms shell.
		machine: []MachineCheck{shellStartCheck("/usr/bin/bash", 4*time.Millisecond)}}
	for _, c := range []struct{ skill, capture, args string }{
		{"batch", "batch_0", ""}, {"batch", "batch_A", "ARGSX"},
		{"dataviz", "dataviz_0", ""}, {"dataviz", "dataviz_A", "ARGSX"},
		{"doctor", "doctor_0", ""}, {"doctor", "doctor_A", "ARGSX"},
		{"fewer-permission-prompts", "fewer-permission-prompts_A", "ARGSX"},
		{"run", "run_A", "ARGSX"},
		{"run-skill-generator", "run-skill-generator_A", "ARGSX"},
		{"simplify", "simplify_0", ""}, {"simplify", "simplify_A", "ARGSX"},
		{"update-config", "update-config_0", ""}, {"update-config", "update-config_A", "ARGSX"},
		{"update-config", "update-config_hooks-only", "[hooks-only] ARGSX"},
		{"verify", "verify_0", ""}, {"verify", "verify_A", "ARGSX"},
		{"loop", "loop_EMPTY", ""}, {"loop", "loop_5m", "5m"},
		{"loop", "loop_5m_foo", "5m /foo"}, {"loop", "loop_check_the_deploy", "check the deploy"},
		{"doctor", "doctor_prompt-audit", "prompt-audit"}, {"doctor", "doctor_prompt-audit_path", "prompt-audit src/prompts"},
		{"claude-api", "claude-api_0", ""}, {"claude-api", "claude-api_A", "ARGSX"},
		{"claude-api", "claude-api_mao", "managed-agents-onboard"},
		{"claude-api", "claude-api_maoname", "managed-agents-onboard deep-researcher"},
		{"claude-api", "claude-api_maourl", "managed-agents-onboard https://example.com/agent"},
		{"claude-api", "claude-api_multi", "managed-agents-onboard\nsecond line"},
		{"claude-api", "claude-api_upname", "managed-agents-onboard Deep-Researcher"},
		{"claude-api", "claude-api_prosename", "managed-agents-onboard build deep-researcher"},
		{"plugin-authoring", "plugin-authoring_0", ""}, {"plugin-authoring", "plugin-authoring_A", "ARGSX"},
	} {
		t.Run(c.capture, func(t *testing.T) {
			s, ok := Lookup(c.skill)
			if !ok {
				t.Fatalf("no bundled skill %s", c.skill)
			}
			got := s.Render(c.args, f)
			if s.Files != "" {
				dir, err := Extract(s)
				if err != nil {
					t.Fatal(err)
				}
				got = strings.ReplaceAll(got, dir, "{{DIR}}/"+s.Name)
			}
			if c.skill == "doctor" { // prompt-audit renders claude-api
				dir, err := Extract(claudeAPI())
				if err != nil {
					t.Fatal(err)
				}
				got = strings.ReplaceAll(got, dir, "{{DIR}}/"+ClaudeAPIName)
			}
			want := strings.ReplaceAll(cc(t, c.capture), "{{DIR}}/"+s.Name, "{{DIR}}/"+s.Name)
			sameText(t, c.capture, got, want)
		})
	}
}

func TestDebugPrompt(t *testing.T) {
	f := &testFacts{ws: "{{WS}}", home: "{{HOME}}", debug: DebugLog{
		Path:          "{{HOME}}/debug/{{SID}}.txt",
		Log:           FileTail{Missing: true},
		DaemonLock:    FileTail{Missing: true},
		DaemonStatus:  FileTail{Missing: true},
		DaemonLogPath: "{{HOME}}/daemon.log",
		UserSettings:  "{{HOME}}/settings.json", ProjectSettings: "{{WS}}/.sxh/settings.json", LocalSettings: "{{WS}}/.sxh/settings.local.json",
	}}
	s, _ := Lookup("debug")
	sameText(t, "debug_0", s.Render("", f), cc(t, "debug_0"))
	sameText(t, "debug_A", s.Render("ARGSX", f), cc(t, "debug_A"))

	// Logging already on, a log with more than 20 lines, a running daemon.
	var lines []string
	for i := 1; i <= 25; i++ {
		lines = append(lines, "line "+strings.Repeat("x", i))
	}
	f.debug.WasOn = true
	f.debug.Log = FileTail{Content: strings.Join(lines, "\n"), Size: 1536}
	f.debug.DaemonLock = FileTail{Content: "1234\n"}
	f.debug.DaemonLog = FileTail{Missing: true}
	f.debug.RosterPath, f.debug.JobsDir = "{{HOME}}/sessions", "{{HOME}}/jobs"
	got := s.Render("", f)
	for _, want := range []string{
		"Log size: 1.5KB\n\n### Last 20 lines\n\n```\nline xxxxxx\n",
		"### daemon.lock\n```json\n1234\n\n```\n\n### daemon.status.json\n```json\n(missing)\n```",
		"### Daemon log (`{{HOME}}/daemon.log`)\nNo log file exists yet.",
		"- `{{HOME}}/jobs/<short>/state.json` — per-job state",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "Debug Logging Just Enabled") || strings.Contains(got, "line x\n") {
		t.Errorf("wrong prompt:\n%s", got)
	}
}

func TestFormatBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 bytes", 1023: "1023 bytes", 1024: "1KB", 1536: "1.5KB", 3670016: "3.5MB", 1 << 30: "1GB"} {
		if got := formatBytes(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}

func TestRegistration(t *testing.T) {
	var names []string
	for _, s := range All() {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, ","); got != "dataviz,update-config,verify,debug,simplify,batch,fewer-permission-prompts,doctor,loop,run,run-skill-generator,keybindings-help,claude-api,plugin-authoring,init,commit,pr,explain-usage,setup-claude,eval-builder" {
		t.Fatalf("order %s", got)
	}
	want := map[string]struct {
		menu, hint, aliases string
		hidden, survives    bool
	}{
		"doctor":                   {"", "[prompt-audit [<path>]]", "checkup", true, true},
		"loop":                     {"Repeat a prompt or command on an interval (e.g. /loop 5m /foo)", "[interval] [prompt]", "proactive", false, false},
		"debug":                    {"Turn on debug logging and investigate problems", "[issue description]", "", true, false},
		"verify":                   {"Try your change and report if it works", "", "", true, false},
		"batch":                    {"", "<instruction>", "", true, false},
		"fewer-permission-prompts": {"Pre-approve safe read-only commands based on your usage", "", "", false, false},
	}
	for name, w := range want {
		s, ok := Lookup(name)
		if !ok {
			t.Fatalf("no %s", name)
		}
		if w.menu != "" && s.MenuDescription != w.menu {
			t.Errorf("%s menu %q", name, s.MenuDescription)
		}
		if s.ArgumentHint != w.hint || strings.Join(s.Aliases, ",") != w.aliases ||
			s.DisableModelInvocation != w.hidden || s.SurvivesKillSwitch != w.survives {
			t.Errorf("%s: %+v", name, s)
		}
	}
	if s, _ := Lookup("keybindings-help"); !s.ModelOnly || s.DisableModelInvocation {
		t.Error("keybindings-help is Claude Code's userInvocable: false skill")
	}
	var ranked []string
	for _, n := range []string{"plugin-authoring", "init", "run-skill-generator", "claude-api", "keybindings-help"} {
		ranked = append(ranked, fmt.Sprint(Rank(n)))
	}
	if got := strings.Join(ranked, ","); got != "14,16,15,11,2" {
		t.Errorf("ranks %s", got)
	}
	if s, ok := Lookup("proactive"); !ok || s.Name != "loop" {
		t.Error("/proactive is not /loop")
	}
	if s, _ := Lookup("doctor"); s.TypedArgsHint(Env{}) != "/status checks your setup if the model can't be reached" {
		t.Error("doctor notice")
	}
}

func TestLoopParsing(t *testing.T) {
	for in, want := range map[string]string{"every 5 minutes": "`5m`", "every 2 hours": "`2h`", "5m": "`5m`", "every 30 sec": "`30s`"} {
		s, _ := Lookup("loop")
		got := s.Render(in, &testFacts{})
		if !strings.Contains(got, "The user invoked `/loop` with no prompt (input was empty or just the interval "+want+")") {
			t.Errorf("%q: no interval %s in\n%.400s", in, want, got)
		}
	}
	if got := everyInterval([]string{"", "5", "minutes"}); got != "5m" {
		t.Error(got)
	}
	if got := everyInterval([]string{"", "2", "Hours"}); got != "2h" {
		t.Error(got)
	}
}

func TestLoopFile(t *testing.T) {
	dir := t.TempDir()
	ws, home := filepath.Join(dir, "ws"), filepath.Join(dir, "home")
	if _, ok := ReadLoopFile(LoopFilePaths(ws, home)...); ok {
		t.Fatal("found a loop file")
	}
	os.MkdirAll(filepath.Join(ws, ".sxh"), 0o700)
	os.MkdirAll(home, 0o700)
	os.WriteFile(filepath.Join(home, "loop.md"), []byte("user tasks\n"), 0o600)
	os.WriteFile(filepath.Join(ws, ".sxh", "loop.md"), []byte("  \n"), 0o600)
	if f, ok := ReadLoopFile(LoopFilePaths(ws, home)...); !ok || f.Content != "user tasks" {
		t.Fatalf("%+v %v", f, ok)
	}
	os.WriteFile(filepath.Join(ws, ".sxh", "loop.md"), []byte("project tasks"), 0o600)
	f, ok := ReadLoopFile(LoopFilePaths(ws, home)...)
	if !ok || f.Content != "project tasks" || f.Path != filepath.Join(ws, ".sxh", "loop.md") {
		t.Fatalf("%+v %v", f, ok)
	}
	long := strings.Repeat("a task line\n", 3000)
	os.WriteFile(filepath.Join(ws, ".sxh", "loop.md"), []byte(long), 0o600)
	f, _ = ReadLoopFile(LoopFilePaths(ws, home)...)
	if !strings.HasSuffix(f.Content, "a task line\n\n> WARNING: loop.md was truncated to 25000 bytes. Keep the task list concise.") || len(f.Content) > 25100 {
		t.Fatalf("truncation: %d %q", len(f.Content), f.Content[len(f.Content)-120:])
	}
}

func TestExpandLoopPrompt(t *testing.T) {
	if _, ok := ExpandLoopPrompt(&LoopState{}, "check the deploy", nil); ok {
		t.Fatal("a plain prompt was expanded")
	}
	st := &LoopState{}
	first, _ := ExpandLoopPrompt(st, SentinelAutonomousDynamic, nil)
	if !strings.HasPrefix(first, text("loop/preamble.md")+"\n\n---\n\n") || !strings.HasSuffix(first, text("loop/tick-R.md")) {
		t.Fatalf("first tick %.200q", first)
	}
	if next, _ := ExpandLoopPrompt(st, SentinelAutonomousDynamic, nil); next != text("loop/tick-R.md") {
		t.Fatalf("second tick %.200q", next)
	}
	// loop.md: the tasks on the first fire and when they change.
	st = &LoopState{}
	file := LoopFile{Path: "/ws/.sxh/loop.md", Content: "1. check CI"}
	read := func() (LoopFile, bool) { return file, true }
	got, _ := ExpandLoopPrompt(st, SentinelLoopFile, read)
	if !strings.HasPrefix(got, "# /loop tick — tasks from /ws/.sxh/loop.md\n\n") || !strings.Contains(got, "\n\n---\n\n1. check CI\n\n---\n\n") || !strings.HasSuffix(got, text("loop/tick-C.md")) {
		t.Fatalf("loop.md tick %q", got)
	}
	if got, _ := ExpandLoopPrompt(st, SentinelLoopFile, read); got != text("loop/tick-C.md") {
		t.Fatalf("unchanged loop.md %q", got)
	}
	file.Content = "1. check CI\n2. check deploy"
	if got, _ := ExpandLoopPrompt(st, SentinelLoopFile, read); !strings.Contains(got, "2. check deploy") {
		t.Fatalf("changed loop.md %q", got)
	}
	// The file went away: the autonomous default, once.
	none := func() (LoopFile, bool) { return LoopFile{}, false }
	if got, _ := ExpandLoopPrompt(st, SentinelLoopFileDynamic, none); !strings.HasPrefix(got, text("loop/preamble.md")) {
		t.Fatalf("no loop.md %.100q", got)
	}
	if got, _ := ExpandLoopPrompt(st, SentinelLoopFileDynamic, none); got != text("loop/tick-M.md") {
		t.Fatalf("no loop.md again %.100q", got)
	}
}

func TestExtract(t *testing.T) {
	old := tempBase
	tempBase = t.TempDir
	rootMu.Lock()
	rootDir, written = "", map[string]string{}
	rootMu.Unlock()
	t.Cleanup(func() {
		tempBase = old
		rootMu.Lock()
		rootDir, written = "", map[string]string{}
		rootMu.Unlock()
	})
	s, _ := Lookup("verify")
	dir, err := Extract(s)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "examples", "cli.md"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	if d, _ := os.Stat(dir); d.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", d.Mode())
	}
	if !strings.HasPrefix(s.Render("", nil), "Base directory for this skill: "+dir+"\n\n") {
		t.Fatal("no base directory line")
	}
	// A file changed behind its back is refused.
	os.WriteFile(filepath.Join(dir, "examples", "cli.md"), []byte("evil"), 0o600)
	os.RemoveAll(filepath.Join(dir, "examples", "server.md"))
	written = map[string]string{}
	if _, err := Extract(s); err == nil {
		t.Fatal("a changed file was accepted")
	}
}

// /doctor prompt-audit in a session without claude-api (kill switch,
// CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL): Claude Code's text.
func TestDoctorPromptAudit(t *testing.T) {
	s, _ := Lookup("doctor")
	got := s.Render("prompt-audit src/prompts", &testFacts{noClaudeAPI: true})
	if !strings.HasPrefix(got, "I ran `/doctor prompt-audit`, which hands off to the bundled claude-api skill's prompt audit. That skill is not available in this session") {
		t.Fatalf("%q", got)
	}
}

// TestClaudeAPILanguage checks Claude Code's detected-language section
// (captured in a workspace with go.mod, and with pyproject.toml).
func TestClaudeAPILanguage(t *testing.T) {
	s, _ := Lookup("claude-api")
	dir, err := Extract(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ file, capture, args string }{
		{"go.mod", "claude-api_go", ""}, {"go.mod", "claude-api_go_A", "ARGSX"},
		{"pyproject.toml", "claude-api_python", ""},
		{"go.mod", "claude-api_goup", "user-profiles"}, {"go.mod", "claude-api_goname", "managed-agents-onboard deep-researcher"},
		{"Cargo.toml", "claude-api_rust", ""},
	} {
		ws := t.TempDir()
		if err := os.WriteFile(filepath.Join(ws, c.file), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		got := strings.ReplaceAll(s.Render(c.args, &testFacts{ws: ws, home: "/home/u/.sxh"}), dir, "{{DIR}}/claude-api")
		sameText(t, c.capture, got, cc(t, c.capture))
	}
}

// TestDetectAPILanguage pins the precedence and markers observed in
// Claude Code 2.1.339 (top-level names only).
func TestDetectAPILanguage(t *testing.T) {
	for _, c := range []struct {
		files []string
		want  string
	}{
		{nil, ""}, {[]string{"sub/a.go"}, ""}, {[]string{"a.go"}, "go"}, {[]string{"go.mod", "package.json"}, "typescript"},
		{[]string{"Cargo.toml", "main.rs"}, "rust"}, {[]string{"main.rs"}, "rust"}, {[]string{"Cargo.lock"}, ""}, {[]string{"src/main.rs"}, ""},
		{[]string{"Cargo.toml", "composer.json"}, "php"}, {[]string{"Cargo.toml", "x.csproj"}, "csharp"}, {[]string{"a.js"}, ""}, {[]string{"a.kt"}, ""}, {[]string{"a.ts", "b.py"}, "python"},
		{[]string{"x.csproj"}, "csharp"}, {[]string{"Gemfile"}, "ruby"}, {[]string{"requirements.txt"}, "python"},
		{[]string{"pom.xml"}, "java"}, {[]string{"composer.json"}, "php"}, {[]string{"a.tsx"}, "typescript"},
		{[]string{"tsconfig.json"}, "typescript"}, {[]string{"Pipfile"}, "python"}, {[]string{"build.gradle"}, "java"},
		{[]string{"build.gradle.kts"}, ""}, {[]string{"build.sbt"}, ""}, {[]string{"pom.xml", "go.mod"}, "java"},
		{[]string{"go.mod", "Gemfile"}, "go"}, {[]string{"Gemfile", "x.csproj"}, "ruby"}, {[]string{"x.csproj", "composer.json"}, "csharp"},
		{[]string{".x.py"}, "python"}, {[]string{"go.mod/x"}, "go"},
	} {
		ws := t.TempDir()
		for _, f := range c.files {
			p := filepath.Join(ws, f)
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := DetectAPILanguage(ws); got != c.want {
			t.Errorf("%v: %q, want %q", c.files, got, c.want)
		}
	}
}

// TestInit: /init is instructions.InitPrompt (AGENTS.md), whatever the
// arguments, as Claude Code's prompt ignores them.
func TestInit(t *testing.T) {
	s, ok := Lookup("init")
	if !ok {
		t.Fatal("no init")
	}
	want, _ := instructions.InitPrompt("", nil)
	if s.Render("", nil) != want || s.Render("ARGSX", nil) != want {
		t.Error("init prompt")
	}
	if s.Description != "Initialize a new AGENTS.md file with codebase documentation" {
		t.Errorf("description %q", s.Description)
	}
}

// TestClaudeAPISubcommands checks the language section Claude Code
// 2.1.339 writes for each kind of request when no language is detected
// (captured: prompt-audit, prompt-audit src/, harness-audit,
// user-profiles and managed-agents-secure get none; migrate, MIGRATE,
// upgrade python, cost-optimize, hillclimb, build-eval, api-version,
// latency-optimize and preserved-thinking-migration the short one;
// customer-zdr-eligibility and prose the long one).
func TestClaudeAPISubcommands(t *testing.T) {
	s, _ := Lookup("claude-api")
	head := text("claude-api/prompt.md")
	long := cc(t, "claude-api_A")
	long = long[strings.Index(long, "No project language"):strings.Index(long, "\n\n## User Request")]
	const short = "No project language was auto-detected. Ask the user which language they are using (see Language Detection above), then Read the matching `{lang}/claude-api/README.md` (or `curl/examples.md` for cURL/raw HTTP or an unsupported language) from the base directory before anything else."
	f := &testFacts{ws: "/nonexistent"}
	for args, section := range map[string]string{
		"prompt-audit": "", "prompt-audit src/": "", "harness-audit": "", "user-profiles": "", "managed-agents-secure": "",
		"migrate": short, "MIGRATE": short, "upgrade python": short, "cost-optimize": short, "hillclimb": short,
		"build-eval": short, "api-version": short, "latency-optimize": short, "preserved-thinking-migration": short,
		"customer-zdr-eligibility": long, "how do I stream": long,
	} {
		want := strings.TrimSuffix(head, "\n\n")
		if section != "" {
			want = head + section
		}
		want += "\n\n## User Request\n\n" + args
		if got := s.Prompt(Env{Args: args, Facts: f}); got != want {
			sameText(t, args, got, want)
		}
	}
}

// CLAUDE_CODE_NEW_INIT (SXH_NEW_INIT) makes /init Claude Code 2.1.339's
// interactive variant, with sxh's file names.
func TestNewInitVariant(t *testing.T) {
	t.Setenv("SXH_NEW_INIT", "")
	t.Setenv("CLAUDE_CODE_NEW_INIT", "")
	s, _ := Lookup(InitName)
	if s.Description != "Initialize a new AGENTS.md file with codebase documentation" {
		t.Fatalf("default description %q", s.Description)
	}
	t.Setenv("CLAUDE_CODE_NEW_INIT", "1")
	s, _ = Lookup(InitName)
	if s.Description != "Initialize new AGENTS.md file(s) and optional skills/hooks with codebase documentation" {
		t.Fatalf("new description %q", s.Description)
	}
	p := s.Prompt(Env{})
	if !strings.HasPrefix(p, "Set up a minimal AGENTS.md (and optionally skills and hooks) for this repo.") ||
		!strings.Contains(p, "## Phase 8: Summary and next steps") || strings.Contains(p, "Claude Code") ||
		!strings.Contains(p, "This file provides guidance to sxh when working with code in this repository.") {
		t.Fatalf("new prompt:\n%s", p)
	}
	t.Setenv("CLAUDE_CODE_NEW_INIT", "0")
	if s, _ = Lookup(InitName); strings.Contains(s.Description, "skills/hooks") {
		t.Fatal("0 turned the new /init on")
	}
}
