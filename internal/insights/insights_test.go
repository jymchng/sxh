package insights

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func at(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

func sampleLog(id string) *Log {
	return &Log{
		SessionID: id, ProjectPath: "/work/proj", Created: at(0), Modified: at(600),
		FirstPrompt: "fix the bug", PermissionMode: "default", InputTokens: 100, OutputTokens: 50,
		Messages: []Message{
			{Role: "user", Time: at(0), Texts: []string{"fix the bug"}},
			{Role: "assistant", Time: at(5), Texts: []string{"Looking."}},
			{Role: "assistant", Time: at(6), ToolUses: []ToolUse{{Name: "Edit", Input: map[string]any{
				"file_path": "/work/proj/main.go", "old_string": "a\nb\nc", "new_string": "a\nB\nc\nd"}}}},
			{Role: "user", Time: at(7), ToolResults: []ToolResult{{IsError: true, Content: "String to replace not found in file"}}},
			{Role: "assistant", Time: at(8), ToolUses: []ToolUse{{Name: "Write", Input: map[string]any{
				"file_path": "/work/proj/x.py", "content": "one\ntwo"}}}},
			{Role: "assistant", Time: at(9), ToolUses: []ToolUse{{Name: "Bash", Input: map[string]any{
				"command": "git commit -m x && git push --force origin main"}}}},
			{Role: "assistant", Time: at(10), ToolUses: []ToolUse{{Name: "Bash", Input: map[string]any{"command": "ls"}}}},
			{Role: "assistant", Time: at(11), ToolUses: []ToolUse{{Name: "mcp__srv__do"}, {Name: "Agent"}, {Name: "WebFetch"}}},
			{Role: "user", Time: at(40), Texts: []string{"thanks, now the tests"}},
			{Role: "user", Time: at(50), Texts: []string{"[Request interrupted by user]"}},
		},
	}
}

func TestExtractMeta(t *testing.T) {
	ReadOnlyCommand = func(c string) bool { return c == "ls" }
	defer func() { ReadOnlyCommand = func(string) bool { return false } }()
	m := ExtractMeta(sampleLog("sess-123456789"))
	if m.DurationMinutes != 10 || m.UserMessageCount != 3 || m.AssistantMessageCount != 6 {
		t.Fatalf("counts: %+v", m)
	}
	if m.ToolCounts["Bash"] != 2 || m.ToolCounts["Edit"] != 1 || m.ToolCounts["mcp__srv__do"] != 1 {
		t.Fatalf("tool counts: %v", m.ToolCounts)
	}
	if m.Languages["Go"] != 1 || m.Languages["Python"] != 1 {
		t.Fatalf("languages: %v", m.Languages)
	}
	// Edit: b->B, +d (2 added, 1 removed); Write: 2 lines.
	if m.LinesAdded != 4 || m.LinesRemoved != 1 || m.FilesModified != 2 || m.FileEditToolCount != 2 {
		t.Fatalf("lines: +%d -%d files %d edits %d", m.LinesAdded, m.LinesRemoved, m.FilesModified, m.FileEditToolCount)
	}
	if m.GitCommits != 1 || m.GitPushes != 1 || *m.BashWouldPromptCount != 1 || m.DestructiveCommandCount != 1 {
		t.Fatalf("git/bash: %+v", m)
	}
	if !m.UsesMCP || !m.UsesTaskAgent || !m.UsesWebFetch || m.UsesWebSearch {
		t.Fatalf("flags: %+v", m)
	}
	if m.ToolErrors != 1 || m.ToolErrorCategories["Edit Failed"] != 1 {
		t.Fatalf("errors: %v", m.ToolErrorCategories)
	}
	if m.UserInterruptions != 1 {
		t.Fatalf("interruptions: %d", m.UserInterruptions)
	}
	// 40s after the assistant's last message at 11s: 29s.
	if len(m.UserResponseTimes) != 2 || m.UserResponseTimes[0] != 29 {
		t.Fatalf("response times: %v", m.UserResponseTimes)
	}
	if m.StartTime != "2026-12-01T10:00:00.000Z" {
		t.Fatalf("start: %s", m.StartTime)
	}
}

func TestDestructive(t *testing.T) {
	for cmd, want := range map[string]bool{
		"git reset --hard HEAD~1": true, "git push -f": true, "git clean -fd": true, "git clean -n -f": false,
		"rm -rf build": true, "echo hi": false, "git status": false, "psql -c 'DROP TABLE x'": true,
		"kubectl delete pod x": true, "git commit --amend": true, "git checkout .": true, "git checkout main": false,
	} {
		if got := Destructive(cmd); got != want {
			t.Errorf("Destructive(%q) = %v", cmd, got)
		}
	}
}

func TestAggregate(t *testing.T) {
	a := ExtractMeta(sampleLog("a"))
	l := sampleLog("b")
	l.Created, l.Modified = at(86400), at(86400+120)
	b := ExtractMeta(l)
	facets := map[string]*Facets{"a": {
		Outcome: "fully_achieved", PrimarySuccess: "good_debugging", ClaudeHelpfulness: "very_helpful",
		GoalCategories: map[string]int{"fix_bug": 1, "write_tests": 0}, FrictionCounts: map[string]int{"buggy_code": 2},
		UserSatisfactionCounts: map[string]int{"satisfied": 1}, SessionType: "single_task", UnderlyingGoal: "fix",
	}}
	d := Aggregate([]Meta{a, b}, facets)
	if d.TotalSessions != 2 || d.SessionsWithFacets != 1 || d.TotalMessages != 6 || d.DaysActive != 2 || d.MessagesPerDay != 3 {
		t.Fatalf("totals: %+v", d)
	}
	if d.DateRange.Start != "2026-12-01" || d.DateRange.End != "2026-12-02" {
		t.Fatalf("range: %+v", d.DateRange)
	}
	if d.GoalCategories["fix_bug"] != 1 || len(d.GoalCategories) != 1 || d.Friction["buggy_code"] != 2 || d.Success["good_debugging"] != 1 {
		t.Fatalf("facets: %+v", d)
	}
	if d.AutoModeStats.NonAutoSessions != 2 || d.AutoModeStats.EstimatedPromptsInNonAuto != 8 {
		t.Fatalf("auto stats: %+v", d.AutoModeStats)
	}
	if d.SessionSummaries[0].Summary != "fix the bug" || d.SessionSummaries[0].Goal != "fix" {
		t.Fatalf("summaries: %+v", d.SessionSummaries)
	}
}

func TestMultiClauding(t *testing.T) {
	ts := func(s int) string { return isoTime(at(s)) }
	mc := multiClauding([]Meta{
		{SessionID: "a", UserMessageTimestamps: []string{ts(0), ts(120)}},
		{SessionID: "b", UserMessageTimestamps: []string{ts(60)}},
	})
	if mc.OverlapEvents != 1 || mc.SessionsInvolved != 2 || mc.UserMessagesDuring != 3 {
		t.Fatalf("multi-clauding: %+v", mc)
	}
}

func TestRecommendAndTip(t *testing.T) {
	d := Data{AutoModeStats: AutoModeStats{NonAutoSessions: 6, EstimatedPromptsInNonAuto: 1234}}
	if Recommend(d, Gates{}) != nil {
		t.Fatal("no auto mode: no recommendation")
	}
	r := Recommend(d, Gates{AutoModeAvailable: true})
	if r == nil || r.Kind != "switch_to_auto" {
		t.Fatalf("reco: %+v", r)
	}
	want := "Tip: auto mode could have handled up to ~1,200 permission prompts across 6 of your recent sessions — press Shift+Tab until the mode indicator shows auto."
	if got := TipLine(r); got != want {
		t.Fatalf("tip:\n%s\n%s", got, want)
	}
}

// fakeModel answers each prompt kind with canned JSON.
type fakeModel struct {
	mu      sync.Mutex
	prompts []string
}

func (f *fakeModel) call(_ context.Context, prompt string, _ int) (string, error) {
	f.mu.Lock()
	f.prompts = append(f.prompts, prompt)
	if !strings.HasPrefix(prompt, ccprompt.HelperMarker) {
		return "", fmt.Errorf("request without the helper marker: %.80q", prompt)
	}
	prompt = strings.TrimPrefix(prompt, ccprompt.HelperMarker)
	f.mu.Unlock()
	switch {
	case strings.Contains(prompt, "extract structured facets"):
		return "Here:\n" + `{"underlying_goal":"fix the bug","goal_categories":{"fix_bug":1},"outcome":"fully_achieved",` +
			`"user_satisfaction_counts":{"satisfied":1},"claude_helpfulness":"very_helpful","session_type":"single_task",` +
			`"friction_counts":{},"friction_detail":"","primary_success":"good_debugging","brief_summary":"Fixed a bug <fast>."}`, nil
	case strings.Contains(prompt, "At a Glance"), strings.Contains(prompt, "at a glance"):
		return `{"whats_working":"You **debug** well.","whats_hindering":"","quick_wins":"Try hooks.","ambitious_workflows":""}`, nil
	case strings.HasPrefix(prompt, sectionPrompts[0].prompt):
		return `{"areas":[{"name":"Proj & co","session_count":1,"description":"Bug fixing"}]}`, nil
	case strings.HasPrefix(prompt, sectionPrompts[1].prompt):
		return `{"narrative":"You iterate.\n\n- fast","key_pattern":"Short loops"}`, nil
	}
	return `not json`, nil
}

type fakeSource struct{ logs map[string]*Log }

func (s fakeSource) List(context.Context) ([]SessionInfo, error) {
	var out []SessionInfo
	for id, l := range s.logs {
		out = append(out, SessionInfo{ID: id, Mtime: l.Mtime})
	}
	return out, nil
}

func (s fakeSource) Load(_ context.Context, id string) (*Log, error) { return s.logs[id], nil }

func TestRunWritesReportAndCaches(t *testing.T) {
	dir := t.TempDir()
	fm := &fakeModel{}
	short := &Log{SessionID: "short", Created: at(0), Modified: at(10), Mtime: 1,
		Messages: []Message{{Role: "user", Time: at(0), Texts: []string{"hi"}}}}
	src := fakeSource{logs: map[string]*Log{"sess-a": sampleLog("sess-a"), "short": short}}
	src.logs["sess-a"].Mtime = 5
	now := time.Date(2026, 12, 8, 9, 5, 7, 0, time.Local)
	res, err := Run(context.Background(), Options{Dir: dir, Model: fm.call, Source: src, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if res.Data.TotalSessions != 1 || res.Data.TotalSessionsScanned != 2 || res.Data.SessionsWithFacets != 1 {
		t.Fatalf("data: %+v", res.Data)
	}
	if res.HTMLPath != filepath.Join(dir, "report-2026-12-08-090507.html") {
		t.Fatalf("path: %s", res.HTMLPath)
	}
	html, err := os.ReadFile(res.HTMLPath)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(dir, "report.html")); st == nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("report.html: %v", st)
	}
	for _, want := range []string{
		"<title>sxh Insights</title>", "Proj &amp; co", "~1 session</span>", "How You Use sxh",
		"<p>You iterate.</p>\n<p>• fast</p>", "You <strong>debug</strong> well.", "Fix Bug",
		`const rawHourCounts = {"`, "No parallel session usage detected. You typically work with one sxh session at a time.",
	} {
		if !strings.Contains(string(html), want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if strings.Contains(string(html), "Claude Code") {
		t.Error("report names Claude Code")
	}
	for _, p := range []string{"facets/sess-a.json", "session-meta/sess-a.json", "session-meta/short.json"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Errorf("cache %s: %v", p, err)
		}
	}
	var meta map[string]any
	b, _ := os.ReadFile(filepath.Join(dir, "session-meta/sess-a.json"))
	_ = json.Unmarshal(b, &meta)
	if meta["transcript_mtime"] != float64(5) || meta["bash_would_prompt_count"] == nil {
		t.Errorf("meta cache: %v", meta)
	}

	prompt := Prompt(res, dir)
	for _, want := range []string{
		"The user just ran /insights to generate a usage report analyzing their sxh sessions.",
		"Report URL: file://" + filepath.ToSlash(res.HTMLPath),
		"Facets directory: " + filepath.Join(dir, "facets"),
		"# sxh Insights\n\n2 sessions total · 1 analyzed · 3 messages · 0h · 1 commit\n2026-12-01 to 2026-12-01\n\n## At a Glance",
		"**What's working:** You **debug** well. See _Impressive Things You Did_.\n\n\n\n**Quick wins to try:**",
		"Your shareable insights report is ready:\nfile://" + filepath.ToSlash(res.HTMLPath) + "\n\nWant to dig into any section or try one of the suggestions?",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q\n%s", want, prompt)
		}
	}

	// A second run reuses both caches: no facet call.
	fm2 := &fakeModel{}
	if _, err := Run(context.Background(), Options{Dir: dir, Model: fm2.call, Source: src, Now: now}); err != nil {
		t.Fatal(err)
	}
	for _, p := range fm2.prompts {
		if strings.Contains(p, "extract structured facets") {
			t.Fatal("facets extracted again")
		}
	}
}

func TestNothingToReport(t *testing.T) {
	dir := t.TempDir()
	fm := &fakeModel{}
	short := &Log{SessionID: "s", Created: at(0), Modified: at(10), Messages: []Message{{Role: "user", Time: at(0), Texts: []string{"hi"}}}}
	res, err := Run(context.Background(), Options{Dir: dir, Model: fm.call, Source: fakeSource{logs: map[string]*Log{"s": short}}})
	if err != nil {
		t.Fatal(err)
	}
	want := "The user just ran /insights, but no session qualified for analysis, so there is no report to share.\n\n" +
		"Respond with exactly the following, and nothing else. Do not add, omit, or reword any line:\n\n" +
		"There's nothing to report yet (1 session found).\n" +
		"/insights needs a session with at least two of your messages, lasting about a minute or more."
	if got := Prompt(res, dir); got != want {
		t.Fatalf("got:\n%s", got)
	}
	if NothingPrompt(2) == want {
		t.Fatal("plural")
	}
}

// Claude Code 2.1.341 sends a long transcript whole, with no chunk
// summaries (captured live: 90 exchanges, 76,243 characters, one call).
func TestLongTranscriptIsSentWhole(t *testing.T) {
	l := sampleLog("long")
	for i := 0; i < 200; i++ {
		l.Messages = append(l.Messages, Message{Role: "user", Time: at(100 + i), Texts: []string{strings.Repeat("x", 400)}})
	}
	model := func(context.Context, string, int) (string, error) {
		t.Error("a model call for the transcript")
		return "", nil
	}
	if text := sessionText(context.Background(), model, l); text != transcriptText(l) || strings.Contains(text, "parts summarized") {
		t.Fatalf("text %q", text[:200])
	}
}

func TestSelfAnalysisSkipped(t *testing.T) {
	l := sampleLog("x")
	l.Messages[0].Texts = []string{"... RESPOND WITH ONLY A VALID JSON OBJECT ..."}
	if !selfAnalysis(l) {
		t.Fatal("not detected")
	}
}

func TestPromptsAreSubstituted(t *testing.T) {
	for _, p := range append([]string{facetPrompt, facetSchema}, glanceParts...) {
		if strings.Contains(p, "Claude Code") {
			t.Errorf("prompt names Claude Code: %.80q", p)
		}
	}
	for _, s := range sectionPrompts {
		if strings.Contains(s.prompt, "Claude Code") {
			t.Errorf("%s names Claude Code", s.name)
		}
	}
	if len(pageParts) != 38 || len(scriptParts) != 2 {
		t.Fatalf("template parts: %d %d", len(pageParts), len(scriptParts))
	}
}
