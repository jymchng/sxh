package server_test

// L3 tests of the full instruction resolver (MEM-01) and its limits
// (MEM-05): docs/protocol/workspace.md.

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

func TestInstructionsResolverOrderOverTheProtocol(t *testing.T) {
	repo := gitRepo(t, map[string]string{
		"AGENTS.md":                      "R-AGENTS-MARKER\n",
		"CLAUDE.md":                      "R-CLAUDE-MARKER\n",
		".claude/CLAUDE.md":              "R-DOTCLAUDE-MARKER\n",
		".sxh/instructions.md":           "R-SXH-MARKER\n",
		".sxh/rules/deep/er/style.md":    "R-SXHRULE-MARKER\n",
		".claude/rules/team/review.md":   "R-CLAUDERULE-MARKER\n",
		"CLAUDE.local.md":                "R-LOCAL-MARKER\n",
		".sxh/instructions.local.md":     "R-SXHLOCAL-MARKER\n",
		"svc/api/CLAUDE.md":              "W-CLAUDE-MARKER\n",
		"svc/api/.sxh/instructions.md":   "W-SXH-MARKER\n",
		"svc/api/.claude/rules/local.md": "W-RULE-MARKER\n",
	})
	managedDir := t.TempDir()
	writeFile(t, managedDir, "instructions.md", "MANAGED-MARKER\n")
	managed := filepath.Join(managedDir, "instructions.md")
	d, userDir := startWS(t, func(c *config.Config) { c.Instructions.ManagedFile = managed })
	writeFile(t, userDir, "instructions.md", "U-INSTR-MARKER\n")
	writeFile(t, userDir, "rules/a/b/mine.md", "U-RULE-MARKER\n")
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(repo, "svc", "api")
	sid := newSession(t, c, ws, "controller")

	l, err := c.InstructionsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ path, scope string }
	want := []row{
		{managed, "managed"},
		{filepath.Join(userDir, "instructions.md"), "user"},
		{filepath.Join(userDir, "rules/a/b/mine.md"), "user_rule"},
		// Claude Code 2.1.335's order (claude-code-memory.md §7.1).
		{filepath.Join(repo, "CLAUDE.md"), "ancestor"},
		{filepath.Join(repo, ".claude/CLAUDE.md"), "ancestor"},
		// AGENTS.md: not loaded in a CLAUDE.md project
		// (cc-plugin-agents-md's default claude-md-or-agents-md).
		{filepath.Join(repo, ".sxh/instructions.md"), "ancestor"},
		{filepath.Join(repo, ".claude/rules/team/review.md"), "rule"},
		{filepath.Join(repo, ".sxh/rules/deep/er/style.md"), "rule"},
		{filepath.Join(repo, "CLAUDE.local.md"), "local"},
		{filepath.Join(repo, ".sxh/instructions.local.md"), "local"},
		{filepath.Join(ws, "CLAUDE.md"), "project"},
		{filepath.Join(ws, ".sxh/instructions.md"), "project"},
		{filepath.Join(ws, ".claude/rules/local.md"), "rule"},
	}
	var got []row
	for _, f := range l.Files {
		if !f.Loaded {
			t.Fatalf("not loaded: %+v", f)
		}
		got = append(got, row{f.Path, f.Scope})
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("instructions.list order:\n got %v\nwant %v", got, want)
	}
	if len(l.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", l.Diagnostics)
	}

	// The prompt carries the files in the same order, and the memory
	// index comes after the last of them.
	// (Claude Code's layout: the files at the start of the first user
	// message, the memory guidance in the system prompt.)
	submitAndWait(t, d, c, sid, "hi", "COMPLETED")
	req := lastRequest(t, d)
	sys := req.Messages[0].Text()
	if !strings.Contains(req.System, "You have a persistent file-based memory at") {
		t.Fatalf("no memory guidance:\n%s", req.System)
	}
	markers := []string{
		"MANAGED-MARKER", "U-INSTR-MARKER", "U-RULE-MARKER", "R-CLAUDE-MARKER", "R-DOTCLAUDE-MARKER",
		"R-SXH-MARKER", "R-CLAUDERULE-MARKER", "R-SXHRULE-MARKER", "R-LOCAL-MARKER", "R-SXHLOCAL-MARKER",
		"W-CLAUDE-MARKER", "W-SXH-MARKER", "W-RULE-MARKER",
	}
	if strings.Contains(sys, "R-AGENTS-MARKER") {
		t.Fatal("AGENTS.md loaded in a CLAUDE.md project")
	}
	at := -1
	for _, m := range markers {
		i := strings.Index(sys, m)
		if i < 0 || i < at {
			t.Fatalf("%s is missing or out of order (at %d, previous %d) in:\n%s", m, i, at, sys)
		}
		at = i
	}
	// instructions.loaded lists the same files in the same order.
	evs := replay(t, c, sid, "instructions.loaded")
	if len(evs) == 0 {
		t.Fatal("no instructions.loaded")
	}
	files, _ := evs[0].Payload["files"].([]any)
	if len(files) != len(want) {
		t.Fatalf("event files: %v", files)
	}
	for i, f := range files {
		if p := f.(map[string]any)["path"]; p != want[i].path {
			t.Fatalf("event file %d: %v, want %s", i, p, want[i].path)
		}
	}
}

func TestInstructionsBudgetExcludeAndOnDemandCap(t *testing.T) {
	big := strings.Repeat(strings.Repeat("w", 99)+"\n", 450) // 45,000 characters
	repo := gitRepo(t, map[string]string{
		"CLAUDE.md":            "KEEP-MARKER " + strings.Repeat("a", 2000) + "\n",
		".sxh/instructions.md": "OVER-BUDGET-MARKER " + strings.Repeat("b", 3000) + "\n",
		"CLAUDE.local.md":      "EXCLUDED-MARKER\n",
		".claude/rules/x.md":   "EXCLUDED-RULE-MARKER\n",
		"main.go":              "package main\n",
	})
	// A 5,000-token window gives a budget of 1,000 tokens = 4,000 bytes.
	d, _ := startWS(t, func(c *config.Config) {
		c.History.DefaultContextWindow = 5000
		c.Instructions.Exclude = []string{"CLAUDE.local.md", "**/.claude/rules/**"}
	})
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, repo, "controller")
	l, err := c.InstructionsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if l.BudgetBytes != 4000 || l.BudgetSource != "context_window" {
		t.Fatalf("budget: %d %q", l.BudgetBytes, l.BudgetSource)
	}
	codes := map[string]string{}
	for _, dg := range l.Diagnostics {
		codes[dg.Path] = dg.Code
	}
	wantCodes := map[string]string{
		filepath.Join(repo, ".sxh/instructions.md"): "budget_exceeded",
		filepath.Join(repo, "CLAUDE.local.md"):      "excluded",
		filepath.Join(repo, ".claude/rules/x.md"):   "excluded",
	}
	if !reflect.DeepEqual(codes, wantCodes) {
		t.Fatalf("diagnostics: %+v", l.Diagnostics)
	}
	if len(l.Files) != 1 || l.Files[0].Path != filepath.Join(repo, "CLAUDE.md") || l.TotalBytes > 4000 {
		t.Fatalf("files: %+v", l.Files)
	}
	submitAndWait(t, d, c, sid, "hi", "COMPLETED")
	sys := requestText(lastRequest(t, d))
	if !strings.Contains(sys, "KEEP-MARKER") || strings.Contains(sys, "OVER-BUDGET-MARKER") || strings.Contains(sys, "EXCLUDED") {
		t.Fatalf("system prompt:\n%s", sys)
	}

	// A configured byte budget overrides the window share, and an
	// activated on-demand file is cut at 40,000 characters with the note.
	repo2 := gitRepo(t, map[string]string{"sub/CLAUDE.md": "NESTED-HEAD-MARKER\n" + big + "NESTED-TAIL-MARKER\n", "sub/a.txt": "x"})
	d2, _ := startWS(t, func(c *config.Config) {
		c.History.DefaultContextWindow = 5000
		c.Instructions.MaxTotalBytes = 1 << 20
		c.Instructions.MaxFileBytes = 1 << 20
	})
	c2 := d2.Client(t)
	sid2 := newSession(t, c2, repo2, "admin")
	d2.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "r1", Name: "Read", Args: []byte(`{"path":"sub/a.txt"}`)}}},
		{Text: []string{"done"}},
	}})
	submitAndWait(t, d2, c2, sid2, "read it", "COMPLETED")
	l2, err := c2.InstructionsList(ctx, sid2)
	if err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(repo2, "sub/CLAUDE.md")
	if l2.BudgetBytes != 1<<20 || l2.BudgetSource != "config" {
		t.Fatalf("budget: %d %q", l2.BudgetBytes, l2.BudgetSource)
	}
	if len(l2.Files) != 1 || l2.Files[0].Path != nested || !l2.Files[0].Truncated || !l2.Files[0].OnDemand || l2.Files[0].Bytes > 40200 {
		t.Fatalf("files: %+v", l2.Files)
	}
	if len(l2.Diagnostics) != 1 || l2.Diagnostics[0].Code != "truncated" || !strings.Contains(l2.Diagnostics[0].Message, "40000 characters") {
		t.Fatalf("diagnostics: %+v", l2.Diagnostics)
	}
	sys2 := requestText(lastRequest(t, d2))
	if !strings.Contains(sys2, "NESTED-HEAD-MARKER") || strings.Contains(sys2, "NESTED-TAIL-MARKER") ||
		!strings.Contains(sys2, "[truncated: read the rest of "+nested+" with the file tools]") {
		t.Fatalf("on-demand cap: head=%v tail=%v", strings.Contains(sys2, "NESTED-HEAD-MARKER"), strings.Contains(sys2, "NESTED-TAIL-MARKER"))
	}
}
