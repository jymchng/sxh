package instructions

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestResolverFullOrder covers MEM-01: every source in Claude Code
// 2.1.335's order (claude-code-memory.md §7.1): managed file and rules,
// user files and rules, then every directory from the top of the
// filesystem down to the workspace (not stopping at the repository root):
// CLAUDE.md, .claude/CLAUDE.md, sxh's files, .claude/rules, .sxh/rules,
// CLAUDE.local.md, .sxh/instructions.local.md. Rules come in directory
// order, subfolders at their place.
func TestResolverFullOrder(t *testing.T) {
	tr := newTree(t)
	managed := filepath.Join(tr.base, "etc", "sxh", "instructions.md")
	write(t, managed, "managed")
	write(t, filepath.Join(tr.base, "etc", "sxh", "rules", "m.md"), "managed rule")
	write(t, filepath.Join(tr.base, "CLAUDE.md"), "above the repository")
	write(t, filepath.Join(tr.base, ".claude", "rules", "above.md"), "above the repository rule")
	// user
	write(t, filepath.Join(tr.userDir, "instructions.md"), "user instructions")
	write(t, filepath.Join(tr.userDir, "AGENTS.md"), "user agents")
	write(t, filepath.Join(tr.userDir, "rules", "a.md"), "user rule a")
	write(t, filepath.Join(tr.userDir, "rules", "deep", "er", "b.md"), "user rule b")
	write(t, filepath.Join(tr.userDir, "rules", "notes.txt"), "not a rule")
	write(t, filepath.Join(tr.userDir, "rules", "upper.MD"), "not a rule either: .md is case-sensitive")
	// repository root
	write(t, filepath.Join(tr.repo, "AGENTS.md"), "repo agents")
	write(t, filepath.Join(tr.repo, "CLAUDE.md"), "repo claude")
	write(t, filepath.Join(tr.repo, ".claude", "CLAUDE.md"), "repo dot claude")
	write(t, filepath.Join(tr.repo, ".sxh", "instructions.md"), "repo sxh instructions")
	write(t, filepath.Join(tr.repo, ".sxh", "rules", "style.md"), "repo sxh rule")
	write(t, filepath.Join(tr.repo, ".sxh", "rules", "lang", "go", "errors.md"), "repo nested sxh rule")
	write(t, filepath.Join(tr.repo, ".claude", "rules", "review.md"), "repo claude rule")
	write(t, filepath.Join(tr.repo, ".claude", "rules", "team", "x", "y.md"), "repo nested claude rule")
	write(t, filepath.Join(tr.repo, ".claude", "rules", "zz.md"), "repo claude rule zz")
	write(t, filepath.Join(tr.repo, ".claude", "rules", "aa.md"), "repo claude rule aa")
	write(t, filepath.Join(tr.repo, "CLAUDE.local.md"), "repo local")
	write(t, filepath.Join(tr.repo, ".sxh", "instructions.local.md"), "repo sxh local")
	// workspace root
	write(t, filepath.Join(tr.ws, "CLAUDE.md"), "ws claude")
	write(t, filepath.Join(tr.ws, ".claude", "CLAUDE.md"), "ws dot claude")
	write(t, filepath.Join(tr.ws, ".sxh", "instructions.md"), "ws sxh instructions")
	write(t, filepath.Join(tr.ws, ".claude", "rules", "ws.md"), "ws claude rule")
	write(t, filepath.Join(tr.ws, ".sxh", "instructions.local.md"), "ws sxh local")

	o := tr.opts()
	o.ManagedFile = managed
	b := Discover(o)
	type entry struct {
		path  string
		scope Scope
	}
	var want []entry
	add := func(scope Scope, paths ...string) {
		for _, p := range paths {
			want = append(want, entry{p, scope})
		}
	}
	add(ScopeManaged, managed, filepath.Join(tr.base, "etc", "sxh", "rules", "m.md"))
	add(ScopeUser, filepath.Join(tr.userDir, "instructions.md"), filepath.Join(tr.userDir, "AGENTS.md"))
	add(ScopeUserRule, dirOrder(t, filepath.Join(tr.userDir, "rules"))...)
	add(ScopeAncestor, filepath.Join(tr.base, "CLAUDE.md"))
	add(ScopeRule, filepath.Join(tr.base, ".claude", "rules", "above.md"))
	add(ScopeAncestor, filepath.Join(tr.repo, "CLAUDE.md"), filepath.Join(tr.repo, ".claude", "CLAUDE.md"),
		filepath.Join(tr.repo, ".sxh", "instructions.md"))
	add(ScopeRule, dirOrder(t, filepath.Join(tr.repo, ".claude", "rules"))...)
	add(ScopeRule, dirOrder(t, filepath.Join(tr.repo, ".sxh", "rules"))...)
	add(ScopeLocal, filepath.Join(tr.repo, "CLAUDE.local.md"), filepath.Join(tr.repo, ".sxh", "instructions.local.md"))
	// cc-plugin-agents-md: a directory's AGENTS.md goes before the first
	// file of a deeper directory.
	add(ScopeAncestor, filepath.Join(tr.repo, "AGENTS.md"))
	add(ScopeProject, filepath.Join(tr.ws, "CLAUDE.md"), filepath.Join(tr.ws, ".claude", "CLAUDE.md"), filepath.Join(tr.ws, ".sxh", "instructions.md"))
	add(ScopeRule, filepath.Join(tr.ws, ".claude", "rules", "ws.md"))
	add(ScopeLocal, filepath.Join(tr.ws, ".sxh", "instructions.local.md"))
	if n := len(dirOrder(t, filepath.Join(tr.repo, ".claude", "rules"))); n != 4 {
		t.Fatalf("claude rules found by the oracle: %d", n)
	}

	var wantPaths []string
	for _, w := range want {
		wantPaths = append(wantPaths, w.path)
	}
	got := loaded(b)
	// Directories above the temporary tree belong to the machine; only
	// the tree is compared.
	var inTree []File
	for _, f := range b.Files {
		if strings.HasPrefix(f.Path, tr.base+string(filepath.Separator)) {
			inTree = append(inTree, f)
		}
	}
	got = loaded(Bundle{Files: inTree})
	if !reflect.DeepEqual(got, wantPaths) {
		t.Fatalf("order:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(wantPaths, "\n     "))
	}
	for i, f := range inTree {
		if f.Scope != want[i].scope {
			t.Errorf("%s: scope %s, want %s", f.Path, f.Scope, want[i].scope)
		}
	}
	if len(b.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", b.Diagnostics)
	}
	// Deterministic: a second resolution gives the same list.
	if again := loaded(Discover(o)); !reflect.DeepEqual(again, loaded(b)) {
		t.Fatalf("second resolution differs: %v", again)
	}
	// The rendered section keeps the order and labels the managed file.
	text := b.Render()
	if !strings.Contains(text, `source="instructions from the administrator of this machine"`) ||
		strings.Index(text, "managed") > strings.Index(text, "user instructions") ||
		strings.Index(text, "repo local") > strings.Index(text, "ws claude") ||
		strings.Index(text, "repo claude rule") > strings.Index(text, "repo local") {
		t.Fatalf("render:\n%s", text)
	}
}

// dirOrder is the oracle for Claude Code's rules order: the .md files
// under dir in the directory's own order (getdents, as Bun's readdir),
// a subfolder walked at its place.
func dirOrder(t *testing.T, dir string) []string {
	t.Helper()
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		info, err := os.Stat(p)
		switch {
		case err != nil:
		case info.IsDir():
			out = append(out, dirOrder(t, p)...)
		case strings.HasSuffix(n, ".md"):
			out = append(out, p)
		}
	}
	return out
}

// TestNestedWorktreeSkipsMainRepositoryProjectFiles: in a git worktree
// nested inside its main repository (as .claude/worktrees/<name>), the
// main repository's CLAUDE.md and rules are not loaded, its
// CLAUDE.local.md is (Claude Code's X7t check).
func TestNestedWorktreeSkipsMainRepositoryProjectFiles(t *testing.T) {
	tr := newTree(t)
	wt := filepath.Join(tr.repo, ".claude", "worktrees", "w1")
	write(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(tr.repo, ".git", "worktrees", "w1")+"\n")
	write(t, filepath.Join(tr.repo, "CLAUDE.md"), "main repo claude")
	write(t, filepath.Join(tr.repo, ".claude", "rules", "r.md"), "main repo rule")
	write(t, filepath.Join(tr.repo, "CLAUDE.local.md"), "main repo local")
	write(t, filepath.Join(wt, "CLAUDE.md"), "worktree claude")
	write(t, filepath.Join(wt, ".claude", "rules", "r.md"), "worktree rule")
	b := Discover(Options{WorkspaceRoot: wt})
	want := []string{filepath.Join(tr.repo, "CLAUDE.local.md"), filepath.Join(wt, "CLAUDE.md"), filepath.Join(wt, ".claude", "rules", "r.md")}
	var got []string
	for _, p := range loaded(b) {
		if strings.HasPrefix(p, tr.base) {
			got = append(got, p)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	// A worktree outside the main repository reads every parent.
	wt2 := filepath.Join(tr.base, "w2")
	write(t, filepath.Join(wt2, ".git"), "gitdir: "+filepath.Join(tr.repo, ".git", "worktrees", "w2")+"\n")
	write(t, filepath.Join(tr.base, "CLAUDE.md"), "base")
	got = nil
	for _, p := range loaded(Discover(Options{WorkspaceRoot: wt2})) {
		if strings.HasPrefix(p, tr.base) {
			got = append(got, p)
		}
	}
	if !reflect.DeepEqual(got, []string{filepath.Join(tr.base, "CLAUDE.md")}) {
		t.Fatalf("sibling worktree: %v", got)
	}
}

// TestOnDemandOrderForOneTouch covers Claude Code's on-demand order
// (claude-code-memory.md §7.4): managed and user `paths:` rules; then each
// directory between the workspace and the file, shallowest first, with
// its files (CLAUDE.local.md before the rules), unscoped rules and
// matching `paths:` rules; then the chain's matching `paths:` rules, top
// down.
func TestOnDemandOrderForOneTouch(t *testing.T) {
	tr := newTree(t)
	managed := filepath.Join(tr.base, "etc", "sxh", "instructions.md")
	write(t, managed, "managed")
	mRule := filepath.Join(tr.base, "etc", "sxh", "rules", "m.md")
	write(t, mRule, "---\npaths: \"**/*.go\"\n---\nmanaged go")
	uRule := filepath.Join(tr.userDir, "rules", "u.md")
	write(t, uRule, "---\npaths: [\"src/**\"]\n---\nuser src")
	repoRule := filepath.Join(tr.repo, ".claude", "rules", "repo.md")
	write(t, repoRule, "---\npaths: \"**/*.go\"\n---\nrepo go")
	wsRule := filepath.Join(tr.ws, ".claude", "rules", "ws.md")
	write(t, wsRule, "---\npaths: src\n---\nws src")
	src := filepath.Join(tr.ws, "src")
	srcClaude := filepath.Join(src, "CLAUDE.md")
	srcLocal := filepath.Join(src, "CLAUDE.local.md")
	srcRule := filepath.Join(src, ".claude", "rules", "always.md")
	srcScoped := filepath.Join(src, ".claude", "rules", "lib.md")
	srcOther := filepath.Join(src, ".claude", "rules", "other.md")
	write(t, srcClaude, "src claude")
	write(t, srcLocal, "src local")
	write(t, srcRule, "src always")
	write(t, srcScoped, "---\npaths: lib/**\n---\nsrc lib")
	write(t, srcOther, "---\npaths: \"*.py\"\n---\nsrc py")
	libAgents := filepath.Join(src, "lib", "AGENTS.md")
	write(t, libAgents, "lib agents")
	everywhere := filepath.Join(tr.ws, ".claude", "rules", "all.md")
	write(t, everywhere, "---\npaths: \"**\"\n---\neverywhere")

	o := tr.opts()
	o.ManagedFile = managed
	b := Discover(o)
	if !contains(loaded(b), everywhere) {
		t.Fatalf("a rule whose globs are all ** applies everywhere: %v", loaded(b))
	}
	got := OnDemandFor(o, "src/lib/x.go")
	want := []string{mRule, uRule, srcClaude, srcLocal, srcRule, srcScoped, libAgents, repoRule, wsRule}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("touch:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
	o.Activated = got
	b = Discover(o)
	var tail []string
	for _, f := range b.Files[len(b.Files)-len(want):] {
		tail = append(tail, f.Path)
	}
	if !reflect.DeepEqual(tail, want) {
		t.Fatalf("activated files load in activation order: %v", tail)
	}
	for _, f := range b.Files {
		if f.Path == srcScoped && (f.Content != "src lib" || f.Scope != ScopeRule || !f.OnDemand) {
			t.Fatalf("nested rule: %+v", f)
		}
		if f.Path == mRule && (f.Content != "managed go" || f.Scope != ScopeManaged) {
			t.Fatalf("managed rule: %+v", f)
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// TestClaudeUserRules: ~/.claude/rules is read with ~/.claude/CLAUDE.md,
// only when the Claude user directory is enabled.
func TestClaudeUserRules(t *testing.T) {
	tr := newTree(t)
	write(t, filepath.Join(tr.claudeDir, "CLAUDE.md"), "claude user")
	write(t, filepath.Join(tr.claudeDir, "rules", "sub", "r.md"), "claude user rule")
	if got := loaded(Discover(tr.opts())); len(got) != 0 {
		t.Fatalf("read without read_claude_user: %v", got)
	}
	o := tr.opts()
	o.ClaudeUserDir = tr.claudeDir
	want := []string{filepath.Join(tr.claudeDir, "CLAUDE.md"), filepath.Join(tr.claudeDir, "rules", "sub", "r.md")}
	if got := loaded(Discover(o)); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// TestPathScopedRulesInEveryRuleFolder: `paths:` rules of .claude/rules,
// nested rule folders and the user's rules are on demand.
func TestPathScopedRulesInEveryRuleFolder(t *testing.T) {
	tr := newTree(t)
	claudeRule := filepath.Join(tr.ws, ".claude", "rules", "lang", "go.md")
	userRule := filepath.Join(tr.userDir, "rules", "py.md")
	write(t, claudeRule, "---\npaths: \"**/*.go\"\n---\ngo rule")
	write(t, userRule, "---\npaths: \"**/*.py\"\n---\npy rule")
	nested := filepath.Join(tr.ws, "sub", ".claude", "CLAUDE.md")
	nestedLocal := filepath.Join(tr.ws, "sub", ".sxh", "instructions.local.md")
	write(t, nested, "nested dot claude")
	write(t, nestedLocal, "nested sxh local")

	o := tr.opts()
	b := Discover(o)
	if len(b.Files) != 0 || len(b.Available) != 2 {
		t.Fatalf("loaded %v available %+v", loaded(b), b.Available)
	}
	if got := OnDemandFor(o, "main.go"); !reflect.DeepEqual(got, []string{claudeRule}) {
		t.Fatalf("go touch: %v", got)
	}
	if got := OnDemandFor(o, "tools/x.py"); !reflect.DeepEqual(got, []string{userRule}) {
		t.Fatalf("py touch: %v", got)
	}
	got := OnDemandFor(o, "sub/file.txt")
	if !reflect.DeepEqual(got, []string{nested, nestedLocal}) {
		t.Fatalf("nested touch: %v", got)
	}
	o.Activated = []string{claudeRule, userRule, nested, nestedLocal}
	b = Discover(o)
	if !reflect.DeepEqual(loaded(b), o.Activated) || len(b.Available) != 0 {
		t.Fatalf("activated: %v", loaded(b))
	}
	if b.Files[0].Scope != ScopeRule || b.Files[1].Scope != ScopeUserRule || b.Files[2].Scope != ScopeNested || !b.Files[1].OnDemand {
		t.Fatalf("scopes: %+v", b.Files)
	}
	if b.Files[1].Content != "py rule" {
		t.Fatalf("frontmatter kept: %q", b.Files[1].Content)
	}
}

// TestBudgetFromContextWindow covers MEM-05: the bundle cap is 20% of the
// model's context window unless configured.
func TestBudgetFromContextWindow(t *testing.T) {
	for _, tc := range []struct {
		opts   Options
		bytes  int
		source string
	}{
		{Options{ContextWindow: 200000}, 160000, "context_window"}, // 40,000 tokens
		{Options{ContextWindow: 1000000}, 800000, "context_window"},
		{Options{ContextWindow: 200000, MaxTotalBytes: 5000}, 5000, "config"},
		{Options{}, DefaultMaxTotalBytes, "default"},
	} {
		if n, src := Budget(tc.opts); n != tc.bytes || src != tc.source {
			t.Errorf("%+v: %d %s", tc.opts, n, src)
		}
	}
	tr := newTree(t)
	write(t, filepath.Join(tr.repo, "AGENTS.md"), strings.Repeat("a", 500))
	write(t, filepath.Join(tr.ws, "AGENTS.md"), strings.Repeat("b", 500))
	o := tr.opts()
	o.ContextWindow = 1000 // 200 tokens = 800 bytes
	b := Discover(o)
	if b.BudgetBytes != 800 || b.BudgetSource != "context_window" {
		t.Fatalf("budget %d %s", b.BudgetBytes, b.BudgetSource)
	}
	if len(b.Files) != 1 || codes(b)[filepath.Join(tr.ws, "AGENTS.md")] != DiagBudgetExceeded {
		t.Fatalf("loaded %v, diagnostics %+v", loaded(b), b.Diagnostics)
	}
	o.ContextWindow = 2000
	if b = Discover(o); len(b.Files) != 2 || len(b.Diagnostics) != 0 {
		t.Fatalf("larger window: %v %+v", loaded(b), b.Diagnostics)
	}
}

// TestOnDemandFilesAreCappedInCharacters covers the 40,000 character cap
// of on-demand files and its "read the rest" note. Always-loaded files
// keep the byte cap only.
func TestOnDemandFilesAreCappedInCharacters(t *testing.T) {
	tr := newTree(t)
	line := strings.Repeat("é", 99) + "\n" // 100 characters, 199 bytes
	big := strings.Repeat(line, 500)       // 50,000 characters
	rule := filepath.Join(tr.ws, ".sxh", "rules", "go.md")
	nested := filepath.Join(tr.ws, "sub", "CLAUDE.md")
	write(t, rule, "---\npaths: \"*.go\"\n---\n"+big)
	write(t, nested, big)
	write(t, filepath.Join(tr.ws, "sub", "AGENTS.md"), "small nested")
	write(t, filepath.Join(tr.ws, "CLAUDE.md"), big)
	o := tr.opts()
	o.MaxFileBytes = 1 << 20
	o.MaxTotalBytes = 8 << 20
	o.Activated = []string{rule, nested, filepath.Join(tr.ws, "sub", "AGENTS.md")}
	b := Discover(o)
	if len(b.Files) != 4 {
		t.Fatalf("loaded %v", loaded(b))
	}
	root := b.Files[0]
	if root.Truncated || strings.Contains(root.Content, "[truncated") {
		t.Fatal("an always-loaded file was cut at the on-demand cap")
	}
	for _, f := range b.Files[1:3] {
		note := "\n\n[truncated: read the rest of " + f.Path + " with the file tools]"
		if !f.Truncated || !strings.HasSuffix(f.Content, note) {
			t.Fatalf("%s: truncated=%v, tail %q", f.Path, f.Truncated, f.Content[len(f.Content)-80:])
		}
		body := strings.TrimSuffix(f.Content, note)
		if n := len([]rune(body)); n > OnDemandMaxChars || n < OnDemandMaxChars-200 {
			t.Fatalf("%s: %d characters kept", f.Path, n)
		}
		if !strings.HasSuffix(body, "é") {
			t.Fatalf("%s: cut inside a line", f.Path)
		}
		if codes(b)[f.Path] != DiagTruncated {
			t.Fatalf("diagnostics: %+v", b.Diagnostics)
		}
	}
	if b.Files[3].Truncated {
		t.Fatal("a small on-demand file was cut")
	}
	for _, d := range b.Diagnostics {
		if !strings.Contains(d.Message, "40000 characters") {
			t.Fatalf("message: %s", d.Message)
		}
	}
}

// TestExclude covers instructions.exclude: globs on absolute paths, the
// `excluded` diagnostic, imports, and the managed file's exemption.
func TestExclude(t *testing.T) {
	tr := newTree(t)
	managed := filepath.Join(tr.base, "etc", "instructions.md")
	write(t, managed, "managed")
	write(t, filepath.Join(tr.userDir, "AGENTS.md"), "user")
	write(t, filepath.Join(tr.repo, "CLAUDE.md"), "repo claude @docs/extra.md")
	write(t, filepath.Join(tr.repo, "docs", "extra.md"), "extra")
	write(t, filepath.Join(tr.repo, "CLAUDE.local.md"), "repo local")
	write(t, filepath.Join(tr.repo, "pkg", "AGENTS.md"), "pkg agents")
	write(t, filepath.Join(tr.ws, "AGENTS.md"), "ws agents")
	write(t, filepath.Join(tr.ws, ".claude", "rules", "team", "a.md"), "team rule")
	write(t, filepath.Join(tr.ws, ".claude", "rules", "b.md"), "---\npaths: \"*.go\"\n---\nscoped rule")

	o := tr.opts()
	o.ManagedFile = managed
	o.Exclude = []string{
		"CLAUDE.local.md",                          // base name anywhere
		filepath.Join(tr.repo, "pkg", "AGENTS.md"), // one absolute path
		"**/.claude/rules/**",                      // a whole folder
		"**/docs/*.md",                             // an imported file
		"**/instructions.md", "**/missing/**/*.md", // the managed file cannot be excluded
	}
	b := Discover(o)
	want := []string{managed, filepath.Join(tr.userDir, "AGENTS.md"), filepath.Join(tr.repo, "CLAUDE.md"), filepath.Join(tr.ws, "AGENTS.md")}
	if got := loaded(b); !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded %v", got)
	}
	c := codes(b)
	for _, p := range []string{
		filepath.Join(tr.repo, "CLAUDE.local.md"), filepath.Join(tr.repo, "pkg", "AGENTS.md"),
		filepath.Join(tr.ws, ".claude", "rules", "team", "a.md"), filepath.Join(tr.repo, "docs", "extra.md"),
	} {
		if c[p] != DiagExcluded {
			t.Errorf("%s: %q, want excluded (%+v)", p, c[p], b.Diagnostics)
		}
	}
	if len(b.Diagnostics) != 4 {
		t.Fatalf("diagnostics: %+v", b.Diagnostics)
	}
	for _, d := range b.Diagnostics {
		if !strings.Contains(d.Message, "instructions.exclude") {
			t.Fatalf("message: %s", d.Message)
		}
		if d.Path == filepath.Join(tr.repo, "docs", "extra.md") && d.ImportedBy != filepath.Join(tr.repo, "CLAUDE.md") {
			t.Fatalf("importer: %+v", d)
		}
	}
	// An excluded path-scoped rule is neither offered nor activated.
	if len(b.Available) != 1 {
		t.Fatalf("available: %+v", b.Available)
	}
	o.Activated = []string{filepath.Join(tr.ws, ".claude", "rules", "b.md")}
	b = Discover(o)
	if len(b.Files) != 4 || codes(b)[o.Activated[0]] != DiagExcluded {
		t.Fatalf("activated excluded rule: %v %+v", loaded(b), b.Diagnostics)
	}
}

// TestEveryDiagnosticCode produces each warning of MEM-05 from files on
// disk, so the list a client shows is complete.
func TestEveryDiagnosticCode(t *testing.T) {
	tr := newTree(t)
	write(t, filepath.Join(tr.base, "outside.md"), "outside")
	write(t, filepath.Join(tr.repo, "AGENTS.md"), strings.Repeat("line\n", 200)+
		"\n@pkg/app/loop-a.md @"+filepath.Join(tr.base, "outside.md")+" @pkg/app/missing.md @pkg/app/d1.md\n")
	write(t, filepath.Join(tr.ws, "loop-a.md"), "a @loop-b.md")
	write(t, filepath.Join(tr.ws, "loop-b.md"), "b @loop-a.md")
	for i := 1; i <= 6; i++ {
		write(t, filepath.Join(tr.ws, "d"+string(rune('0'+i))+".md"), "d @d"+string(rune('0'+i+1))+".md")
	}
	write(t, filepath.Join(tr.repo, "CLAUDE.md"), "bin\x00ary")
	write(t, filepath.Join(tr.repo, "CLAUDE.local.md"), "excluded")
	if err := os.WriteFile(filepath.Join(tr.repo, "pkg", "AGENTS.md"), make([]byte, hardFileLimit+1), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(tr.ws, "AGENTS.md"), strings.Repeat("z", 5000))
	o := tr.opts()
	o.MaxFileBytes = 1200
	o.MaxTotalBytes = 1400
	o.Exclude = []string{"CLAUDE.local.md"}
	b := Discover(o)
	seen := map[string]bool{}
	for _, d := range b.Diagnostics {
		seen[d.Code] = true
		if d.Path == "" || d.Message == "" {
			t.Errorf("incomplete diagnostic: %+v", d)
		}
	}
	for _, code := range DiagnosticCodes() {
		if !seen[code] {
			t.Errorf("no %s diagnostic in %+v", code, b.Diagnostics)
		}
	}
}
