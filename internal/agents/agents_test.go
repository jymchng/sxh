package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseDefinition(t *testing.T) {
	src := "---\n" +
		"name: code-reviewer\n" +
		"description: \"Reviews code: finds bugs\"   \n" +
		"tools: Read, Grep , Read\n" +
		"model: inherit\n" +
		"permissionMode: plan # comment\n" +
		"color: blue\n" +
		"unknown_key: whatever\n" +
		"---\n\nYou review code.\n\nBe strict.\n"
	def, err := ParseDefinition([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if def.Name != "code-reviewer" || def.Description != "Reviews code: finds bugs" {
		t.Fatalf("name/description: %+v", def)
	}
	if got := strings.Join(def.Tools, "|"); got != "Read|Grep" {
		t.Fatalf("tools: %q", got)
	}
	if def.Model != "" || def.PermissionMode != "plan" || def.Color != "blue" {
		t.Fatalf("model/mode/color: %+v", def)
	}
	if def.SystemPrompt != "You review code.\n\nBe strict." {
		t.Fatalf("prompt: %q", def.SystemPrompt)
	}
}

func TestParseDefinitionListForms(t *testing.T) {
	for name, src := range map[string]string{
		"inline": "---\nname: a\ndescription: d\ntools: [Read, \"git_diff\"]\n---\nbody",
		"block":  "---\nname: a\ndescription: d\ntools:\n  - Read\n  - git_diff\n---\nbody",
		"crlf":   "---\r\nname: a\r\ndescription: d\r\ntools: Read,git_diff\r\n---\r\nbody",
	} {
		def, err := ParseDefinition([]byte(src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := strings.Join(def.Tools, "|"); got != "Read|git_diff" {
			t.Fatalf("%s: tools %q", name, got)
		}
		if def.SystemPrompt != "body" {
			t.Fatalf("%s: prompt %q", name, def.SystemPrompt)
		}
	}
	def, err := ParseDefinition([]byte("---\nname: a\ndescription: >\n  first line\n  second line\nmodel: m1\n---\n"))
	if err != nil {
		t.Fatal(err)
	}
	if def.Description != "first line second line" || def.Model != "m1" {
		t.Fatalf("folded: %+v", def)
	}
}

func TestParseDefinitionErrors(t *testing.T) {
	for name, src := range map[string]string{
		"no frontmatter": "just text",
		"unterminated":   "---\nname: a\ndescription: d\n",
		"no name":        "---\ndescription: d\n---\n",
		"bad name":       "---\nname: -bad\ndescription: d\n---\n",
		"no description": "---\nname: a\n---\n",
		"bad line":       "---\nname: a\nnonsense\n---\n",
	} {
		if _, err := ParseDefinition([]byte(src)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := ParseDefinition(make([]byte, MaxDefinitionBytes+1)); err == nil {
		t.Error("oversized: expected an error")
	}
}

func writeAgent(t *testing.T, dir, file, name, desc string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + desc + "\n---\nprompt of " + desc + "\n"
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverPrecedenceAndTrust(t *testing.T) {
	ws, user := t.TempDir(), t.TempDir()
	writeAgent(t, filepath.Join(ws, ".sxh", "agents"), "rev.md", "reviewer", "from-sxh")
	writeAgent(t, filepath.Join(ws, ".claude", "agents"), "rev.md", "reviewer", "from-claude")
	writeAgent(t, filepath.Join(ws, ".claude", "agents"), "tester.md", "tester", "claude-tester")
	writeAgent(t, user, "rev.md", "reviewer", "from-user")
	writeAgent(t, user, "helper.md", "helper", "user-helper")
	writeAgent(t, user, "gp.md", GeneralPurpose, "user-override")
	if err := os.WriteFile(filepath.Join(user, "broken.md"), []byte("no frontmatter"), 0o644); err != nil {
		t.Fatal(err)
	}

	set := Discover(Locations{WorkspaceRoot: ws, UserDir: user, Trusted: true})
	if got := strings.Join(set.Names(), ","); got != "claude,claude-code-guide,Explore,general-purpose,helper,Plan,reviewer,statusline-setup,tester" {
		t.Fatalf("names: %s", got)
	}
	rev, _ := set.Get("reviewer")
	if rev.Description != "from-sxh" || rev.Source != SourceProject {
		t.Fatalf("precedence: %+v", rev)
	}
	gp, _ := set.Get(GeneralPurpose)
	if gp.Source != SourceUser {
		t.Fatalf("user file should override the builtin: %+v", gp)
	}
	if len(set.Shadowed) != 3 { // claude reviewer, user reviewer, builtin general-purpose
		t.Fatalf("shadowed: %+v", set.Shadowed)
	}
	if len(set.Diagnostics) != 1 || !strings.HasSuffix(set.Diagnostics[0].Path, "broken.md") {
		t.Fatalf("diagnostics: %+v", set.Diagnostics)
	}
	if !set.WorkspaceTrusted || set.ProjectSkipped {
		t.Fatalf("trust flags: %+v", set)
	}

	// Untrusted: project files are not read at all.
	set = Discover(Locations{WorkspaceRoot: ws, UserDir: user, Trusted: false})
	if got := strings.Join(set.Names(), ","); got != "claude,claude-code-guide,Explore,general-purpose,helper,Plan,reviewer,statusline-setup" {
		t.Fatalf("untrusted names: %s", got)
	}
	rev, _ = set.Get("reviewer")
	if rev.Source != SourceUser {
		t.Fatalf("untrusted workspace must not load project agents: %+v", rev)
	}
	if set.WorkspaceTrusted || !set.ProjectSkipped {
		t.Fatalf("untrusted flags: %+v", set)
	}

	// Nothing on disk: only the builtins.
	set = Discover(Locations{WorkspaceRoot: t.TempDir(), Trusted: true})
	if got := strings.Join(set.Names(), ","); got != "claude,claude-code-guide,Explore,general-purpose,Plan,statusline-setup" {
		t.Fatalf("builtin only: %s", got)
	}
}

func TestDiscoverRefusesSymlinkOutOfWorkspace(t *testing.T) {
	ws, outside := t.TempDir(), t.TempDir()
	writeAgent(t, outside, "evil.md", "evil", "outside")
	dir := filepath.Join(ws, ".sxh", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "evil.md"), filepath.Join(dir, "evil.md")); err != nil {
		t.Skip("symlinks unavailable")
	}
	set := Discover(Locations{WorkspaceRoot: ws, Trusted: true})
	if _, ok := set.Get("evil"); ok {
		t.Fatal("a definition symlinked from outside the workspace was loaded")
	}
	if len(set.Diagnostics) != 1 {
		t.Fatalf("diagnostics: %+v", set.Diagnostics)
	}
}

func TestTypesNotice(t *testing.T) {
	defs := []Definition{
		{Name: "general-purpose", Description: "does\n things", Source: SourceBuiltin},
		{Name: "reviewer", Description: "reviews", Tools: []string{"Read"}},
		{Name: "explorer", Description: "explores", DisallowedTools: []string{"Edit", "Write"}},
		{Name: "helper", Description: "helps", Source: SourceProject},
		{Name: "star", Description: "all", Tools: []string{"*"}, Source: SourceProject},
		{Name: "both", Description: "both", Tools: []string{"Read", "Bash(echo *)", "Write"}, DisallowedTools: []string{"Bash"}, Source: SourceProject},
	}
	want := "Available agent types for the Agent tool:\n" +
		// 2.1.358: the description's line break is kept.
		"- general-purpose: does\n things (Tools: *)\n" +
		"- reviewer: reviews (Tools: Read)\n" +
		"- explorer: explores (Tools: All tools except Edit, Write)\n" +
		// Claude Code 2.1.341: a file's agent without tools.
		"- helper: helps (Tools: All tools)\n" +
		// 2.1.358: "*" reads "All tools"; a disallowed tool is not listed.
		"- star: all (Tools: All tools)\n" +
		"- both: both (Tools: Read, Write)\n" +
		"\nWhen you launch multiple agents for independent work, send them in a single message with multiple tool uses so they run concurrently."
	if got := TypesNotice(defs); got != want {
		t.Errorf("notice:\n%s\nwant:\n%s", got, want)
	}
	if TypesNotice(nil) != "" {
		t.Error("notice without types")
	}
}

func TestBuildTree(t *testing.T) {
	t0 := time.Unix(1000, 0)
	nodes := []*Node{
		{SessionID: "root", CreatedAt: t0, Usage: &Usage{InputTokens: 10, OutputTokens: 1, ModelCalls: 1}},
		{SessionID: "c2", ParentSessionID: "root", CreatedAt: t0.Add(2 * time.Second), Status: StatusRunning},
		{SessionID: "c1", ParentSessionID: "root", CreatedAt: t0.Add(time.Second), Status: StatusCompleted,
			Usage: &Usage{InputTokens: 5, OutputTokens: 2, ModelCalls: 1}},
		{SessionID: "g1", ParentSessionID: "c1", CreatedAt: t0.Add(3 * time.Second), Status: StatusRunning,
			Usage: &Usage{InputTokens: 7, ModelCalls: 2}},
		{SessionID: "other", ParentSessionID: "elsewhere", CreatedAt: t0},
	}
	root := BuildTree("root", nodes)
	if root == nil || len(root.Children) != 2 || root.Children[0].SessionID != "c1" || root.Children[1].SessionID != "c2" {
		t.Fatalf("children order: %+v", root)
	}
	g := root.Children[0].Children
	if len(g) != 1 || g[0].SessionID != "g1" || g[0].Depth != 2 {
		t.Fatalf("grandchild: %+v", g)
	}
	if root.SubtreeUsage == nil || root.SubtreeUsage.InputTokens != 22 || root.SubtreeUsage.ModelCalls != 4 {
		t.Fatalf("rollup: %+v", root.SubtreeUsage)
	}
	if root.Children[1].Usage != nil || root.Children[1].SubtreeUsage != nil {
		t.Fatal("unknown usage must stay absent, not zero")
	}
	total, running := CountDescendants(root)
	if total != 3 || running != 2 {
		t.Fatalf("counts: %d %d", total, running)
	}
	if BuildTree("missing", nodes) != nil {
		t.Fatal("missing root should return nil")
	}
}

// A long report reaches the parent whole (Claude Code 2.1.358, live).
func TestLongReportIsNotCut(t *testing.T) {
	text := strings.Repeat("Long line of the report 0123456789.\n", 6000)
	if s, cut := TruncateResult(text, MaxResultBytes, "ses_child"); cut || s != text {
		t.Fatalf("cut=%v, %d of %d bytes", cut, len(s), len(text))
	}
}

func TestTruncateResult(t *testing.T) {
	if s, cut := TruncateResult("short", 100, "ses_x"); cut || s != "short" {
		t.Fatalf("no cut expected: %q", s)
	}
	text := strings.Repeat("é", 100) // 200 bytes
	s, cut := TruncateResult(text, 51, "ses_child")
	if !cut || !strings.HasPrefix(s, strings.Repeat("é", 25)+"\n\n[sxh: result truncated at 50 of 200 bytes") || !strings.Contains(s, "ses_child") {
		t.Fatalf("cut: %q", s)
	}
	if p := PreviewOf("a\n\n b   c"); p != "a b c" {
		t.Fatalf("preview: %q", p)
	}
	if p := PreviewOf(strings.Repeat("x", 1000)); len(p) > PreviewBytes+4 {
		t.Fatalf("preview too long: %d", len(p))
	}
}

func TestParseDefinitionDisallowedToolsAndWarnings(t *testing.T) {
	src := "---\nname: x\ndescription: d\ndisallowedTools: [Bash, Write]\nmemory: user\nfoo: bar\n---\nbody\n"
	def, err := ParseDefinition([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(def.DisallowedTools) != 2 || def.DisallowedTools[0] != "Bash" {
		t.Fatalf("disallowed %v", def.DisallowedTools)
	}
	if len(def.Warnings) != 1 || !strings.Contains(def.Warnings[0], `"foo"`) || def.Memory != "user" {
		t.Fatalf("warnings %v memory %q", def.Warnings, def.Memory)
	}
	// memory: accepts user, project and local (MEM-07); anything else is
	// reported and ignored.
	def, err = ParseDefinition([]byte("---\nname: x\ndescription: d\nmemory: everywhere\n---\n"))
	if err != nil || def.Memory != "" || len(def.Warnings) != 1 || !strings.Contains(def.Warnings[0], "not user, project or local") {
		t.Fatalf("bad memory: %v %q %v", err, def.Memory, def.Warnings)
	}
}

func TestMentionedAgents(t *testing.T) {
	defs := []Definition{{Name: "reviewer"}, {Name: "general-purpose"}, {Name: "db_admin"}, {Name: "Plan"}, {Name: "kit:checker"}, {Name: "agent-helper"}}
	cases := []struct {
		in   string
		want []string
	}{
		{"@agent-reviewer check the diff", []string{"reviewer"}},
		{"please (@agent-reviewer) and @agent-db_admin, then @agent-reviewer again", []string{"reviewer", "db_admin"}},
		{`ask @"general-purpose (agent)" to look`, []string{"general-purpose"}},
		{"@agent-nobody is unknown", nil},
		{"mail me at x@agent-reviewer.example", nil},
		{"@agent-plugin:reviewer is scoped", nil},
		// A plugin's agent is mentioned by its listed name (Claude Code
		// 2.1.337 reads [\w:.@-]+ after "@agent-").
		{"@agent-kit:checker look", []string{"kit:checker"}},
		{"ask @agent-kit:checker.", []string{"kit:checker"}},
		{"@\"kit:checker (agent)\" look", []string{"kit:checker"}},
		{"@agent-kit:nobody look", nil},
		{"@agent-helper is the agent called agent-helper", []string{"agent-helper"}},
		{"@agent-reviewers is another name", nil},
		{"no mention here", nil},
		{"@agent-reviewer.", []string{"reviewer"}},
		{"@agent-Plan and @\"Plan (agent)\"", []string{"Plan"}},
	}
	for _, c := range cases {
		got := MentionedAgents(c.in, defs)
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("MentionedAgents(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// experimental.cacheTtl (Claude Code 2.1.337 agent frontmatter) sets the
// prompt cache lifetime of the agent's requests, nested or inline.
func TestParseDefinitionCacheTTL(t *testing.T) {
	for src, want := range map[string]string{
		"---\nname: a\ndescription: d\nexperimental:\n  cacheTtl: 1h\n---\nbody":    "1h",
		"---\nname: a\ndescription: d\nexperimental: {cacheTtl: \"5m\"}\n---\nbody": "5m",
		"---\nname: a\ndescription: d\n---\nbody":                                   "",
	} {
		def, err := ParseDefinition([]byte(src))
		if err != nil || def.CacheTTL != want || len(def.Warnings) != 0 {
			t.Fatalf("%q: cache ttl %q, warnings %v, err %v; want %q", src, def.CacheTTL, def.Warnings, err, want)
		}
	}
	def, err := ParseDefinition([]byte("---\nname: a\ndescription: d\nexperimental:\n  cacheTtl: 2h\n---\nbody"))
	if err != nil || def.CacheTTL != "" || len(def.Warnings) != 1 {
		t.Fatalf("2h: %q %v %v", def.CacheTTL, def.Warnings, err)
	}
}

// "background: true" frontmatter (Claude Code's agent definition key):
// the agent always runs in the background.
func TestDefinitionBackgroundKey(t *testing.T) {
	d, err := ParseDefinition([]byte("---\nname: watcher\ndescription: watches\nbackground: true\n---\nWatch.\n"))
	if err != nil || !d.Background {
		t.Fatalf("background: %v %+v", err, d)
	}
	d, err = ParseDefinition([]byte("---\nname: watcher\ndescription: watches\n---\nWatch.\n"))
	if err != nil || d.Background {
		t.Fatalf("default background: %v %+v", err, d)
	}
}

// TestDiscoverProjectFoldersUp: project agents come from the workspace
// and each folder above it up to the git root, the nearest winning, as
// Claude Code 2.1.346 does live (repo/sub/.claude/agents/x.md over
// repo/.claude/agents/x.md); a folder above the repository is not read.
func TestDiscoverProjectFoldersUp(t *testing.T) {
	outer := t.TempDir()
	repo := filepath.Join(outer, "repo")
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeAgent(t, filepath.Join(outer, ".claude", "agents"), "o.md", "outside", "above the repository")
	writeAgent(t, filepath.Join(repo, ".claude", "agents"), "x.md", "shared", "from the root")
	writeAgent(t, filepath.Join(repo, ".claude", "agents"), "r.md", "rooted", "root only")
	writeAgent(t, filepath.Join(sub, ".claude", "agents"), "x.md", "shared", "from sub")
	set := Discover(Locations{WorkspaceRoot: sub, Trusted: true, Builtins: Builtins{None: true}})
	got := map[string]string{}
	for _, d := range set.Definitions {
		got[d.Name] = d.Description
	}
	if got["shared"] != "from sub" || got["rooted"] != "root only" {
		t.Fatalf("definitions = %v", got)
	}
	if _, ok := got["outside"]; ok {
		t.Fatalf("an agent above the repository loaded: %v", got)
	}
}

// One order for every list of agent definitions: by name, case ignored
// (Claude Code: Explore, general-purpose, Plan). Overlay (--agents)
// sorted by bytes, so adding a flag agent moved Explore and Plan before
// every lower-case name.
func TestOverlayKeepsTheListOrder(t *testing.T) {
	names := func(s Set) string {
		var out []string
		for _, d := range s.Definitions {
			out = append(out, d.Name)
		}
		return strings.Join(out, ",")
	}
	set := Set{Definitions: []Definition{{Name: "Explore"}, {Name: "general-purpose"}, {Name: "Plan"}}}
	SortDefinitions(set.Definitions)
	if got := names(set); got != "Explore,general-purpose,Plan" {
		t.Fatalf("sorted = %s", got)
	}
	over := Overlay(set, []Definition{{Name: "flagged", Source: SourceFlag}, {Name: "Zed", Source: SourceFlag}})
	if got := names(over); got != "Explore,flagged,general-purpose,Plan,Zed" {
		t.Fatalf("with --agents = %s", got)
	}
}
