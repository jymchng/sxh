package instructions

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestResolverFullOrder covers MEM-01: every source, in the documented
// order, with recursive rules and the walk stopping at the repository
// root.
func TestResolverFullOrder(t *testing.T) {
	tr := newTree(t)
	managed := filepath.Join(tr.base, "etc", "sxh", "instructions.md")
	write(t, managed, "managed")
	write(t, filepath.Join(tr.base, "CLAUDE.md"), "above the repository: never loaded")
	write(t, filepath.Join(tr.base, ".claude", "rules", "above.md"), "above the repository: never loaded")
	// user
	write(t, filepath.Join(tr.userDir, "instructions.md"), "user instructions")
	write(t, filepath.Join(tr.userDir, "AGENTS.md"), "user agents")
	write(t, filepath.Join(tr.userDir, "rules", "a.md"), "user rule a")
	write(t, filepath.Join(tr.userDir, "rules", "deep", "er", "b.md"), "user rule b")
	write(t, filepath.Join(tr.userDir, "rules", "notes.txt"), "not a rule")
	// repository root
	write(t, filepath.Join(tr.repo, "AGENTS.md"), "repo agents")
	write(t, filepath.Join(tr.repo, "CLAUDE.md"), "repo claude")
	write(t, filepath.Join(tr.repo, ".claude", "CLAUDE.md"), "repo dot claude")
	write(t, filepath.Join(tr.repo, ".sxh", "instructions.md"), "repo sxh instructions")
	write(t, filepath.Join(tr.repo, ".sxh", "rules", "style.md"), "repo sxh rule")
	write(t, filepath.Join(tr.repo, ".sxh", "rules", "lang", "go", "errors.md"), "repo nested sxh rule")
	write(t, filepath.Join(tr.repo, ".claude", "rules", "review.md"), "repo claude rule")
	write(t, filepath.Join(tr.repo, ".claude", "rules", "team", "x", "y.md"), "repo nested claude rule")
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
	want := []struct {
		path  string
		scope Scope
	}{
		{managed, ScopeManaged},
		{filepath.Join(tr.userDir, "instructions.md"), ScopeUser},
		{filepath.Join(tr.userDir, "AGENTS.md"), ScopeUser},
		{filepath.Join(tr.userDir, "rules", "a.md"), ScopeUserRule},
		{filepath.Join(tr.userDir, "rules", "deep", "er", "b.md"), ScopeUserRule},
		{filepath.Join(tr.repo, "AGENTS.md"), ScopeAncestor},
		{filepath.Join(tr.repo, "CLAUDE.md"), ScopeAncestor},
		{filepath.Join(tr.repo, ".claude", "CLAUDE.md"), ScopeAncestor},
		{filepath.Join(tr.repo, ".sxh", "instructions.md"), ScopeAncestor},
		{filepath.Join(tr.repo, ".sxh", "rules", "lang", "go", "errors.md"), ScopeRule},
		{filepath.Join(tr.repo, ".sxh", "rules", "style.md"), ScopeRule},
		{filepath.Join(tr.repo, ".claude", "rules", "review.md"), ScopeRule},
		{filepath.Join(tr.repo, ".claude", "rules", "team", "x", "y.md"), ScopeRule},
		{filepath.Join(tr.repo, "CLAUDE.local.md"), ScopeLocal},
		{filepath.Join(tr.repo, ".sxh", "instructions.local.md"), ScopeLocal},
		{filepath.Join(tr.ws, "CLAUDE.md"), ScopeProject},
		{filepath.Join(tr.ws, ".claude", "CLAUDE.md"), ScopeProject},
		{filepath.Join(tr.ws, ".sxh", "instructions.md"), ScopeProject},
		{filepath.Join(tr.ws, ".claude", "rules", "ws.md"), ScopeRule},
		{filepath.Join(tr.ws, ".sxh", "instructions.local.md"), ScopeLocal},
	}
	var wantPaths []string
	for _, w := range want {
		wantPaths = append(wantPaths, w.path)
	}
	if got := loaded(b); !reflect.DeepEqual(got, wantPaths) {
		t.Fatalf("order:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(wantPaths, "\n     "))
	}
	for i, f := range b.Files {
		if f.Scope != want[i].scope {
			t.Errorf("%s: scope %s, want %s", f.Path, f.Scope, want[i].scope)
		}
	}
	if len(b.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", b.Diagnostics)
	}
	// Deterministic: a second resolution gives the same list.
	if again := loaded(Discover(o)); !reflect.DeepEqual(again, wantPaths) {
		t.Fatalf("second resolution differs: %v", again)
	}
	// The rendered section keeps the order and labels the managed file.
	text := b.Render()
	if !strings.Contains(text, `source="instructions from the administrator of this machine"`) ||
		strings.Index(text, "managed") > strings.Index(text, "user instructions") ||
		strings.Index(text, "repo local") > strings.Index(text, "ws claude") {
		t.Fatalf("render:\n%s", text)
	}
	// Without a managed file and user directory nothing outside the
	// repository is read.
	for _, f := range Discover(Options{WorkspaceRoot: tr.ws}).Files {
		if !strings.HasPrefix(f.Path, tr.repo+string(filepath.Separator)) {
			t.Fatalf("read outside the repository: %s", f.Path)
		}
	}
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
		"\n@loop-a.md @"+filepath.Join(tr.base, "outside.md")+" @docs/missing.md @d1.md\n")
	write(t, filepath.Join(tr.repo, "loop-a.md"), "a @loop-b.md")
	write(t, filepath.Join(tr.repo, "loop-b.md"), "b @loop-a.md")
	for i := 1; i <= 6; i++ {
		write(t, filepath.Join(tr.repo, "d"+string(rune('0'+i))+".md"), "d @d"+string(rune('0'+i+1))+".md")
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
