package instructions

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// MEM-02: @import tokens as Claude Code 2.1.339 reads them (bundle
// 2.1.337 tVr, oVr): the regex /(?:^|\s)@((?:[^\s\\]|\\ )+)/g, the
// "#fragment" cut, the start-character rule, nothing inside inline code.
func TestImportTokensAsClaudeCode(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{"@README.md", []string{"README.md"}},
		{"see @docs/a.md and @./b.md", []string{"docs/a.md", "./b.md"}},
		{"@~/notes.md @/abs/path.md", []string{"~/notes.md", "/abs/path.md"}},
		{"@docs/guide.md#setup", []string{"docs/guide.md"}},
		{"@#heading", nil},
		{"@my\\ file.md", []string{"my file.md"}},
		{"mail me@example.com", nil},
		{"`@README` is literal, @real.md is not", []string{"real.md"}},
		{"@/", nil},
		{"@@double @%odd @(paren) @*star", nil},
		{"@_under.md @-dash.md @.hidden @9lives.md", []string{"_under.md", "-dash.md", ".hidden", "9lives.md"}},
		// Trailing punctuation belongs to the token, as in Claude Code.
		{"read @notes.md.", []string{"notes.md."}},
		{"@back\\slash", []string{"back"}},
		{"@" + strings.Repeat("a", maxImportPath+1), nil},
	} {
		if got := importTokens(c.line); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %q, want %q", c.line, got, c.want)
		}
	}
}

// MEM-02: an imported file whose extension is not a text one is skipped
// ("Skipping non-text file in @include: <path>"), by Claude Code's
// extension list.
func TestNonTextImportSkipped(t *testing.T) {
	ws := t.TempDir()
	mustWrite := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(ws, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("AGENTS.md", "root\n@logo.png\n@notes.txt\n@Makefile\n@data.PDF\n")
	mustWrite("logo.png", "not really a picture")
	mustWrite("notes.txt", "notes body")
	mustWrite("Makefile", "all:")
	mustWrite("data.PDF", "pdf")
	b := Discover(Options{WorkspaceRoot: ws})
	var got []string
	for _, f := range b.Files {
		got = append(got, filepath.Base(f.Path))
	}
	if strings.Join(got, " ") != "AGENTS.md notes.txt Makefile" {
		t.Fatalf("loaded %v", got)
	}
	var skipped []string
	for _, d := range b.Diagnostics {
		if d.Code == DiagUnreadable && strings.HasPrefix(d.Message, "Skipping non-text file in @include: ") {
			skipped = append(skipped, filepath.Base(d.Path))
		}
	}
	if strings.Join(skipped, " ") != "logo.png data.PDF" {
		t.Fatalf("skipped %v (%+v)", skipped, b.Diagnostics)
	}
}

// MEM-05: a rule's `paths:` is expanded within Claude Code's budget of
// 1,000 patterns and 4 MiB; a pattern over the budget is used
// unexpanded.
func TestRuleGlobBudget(t *testing.T) {
	if got := expandRuleGlobs([]string{"src/**/*.{ts,tsx}, docs/{a,b}/{x,y}.md", "plain/*.go"}); !reflect.DeepEqual(got,
		[]string{"src/**/*.ts", "src/**/*.tsx", "docs/a/x.md", "docs/a/y.md", "docs/b/x.md", "docs/b/y.md", "plain/*.go"}) {
		t.Fatalf("expansion: %q", got)
	}
	if got := expandRuleGlobs([]string{"a{}b", "c{d", "e{f}g"}); !reflect.DeepEqual(got, []string{"a{}b", "c{d", "efg"}) {
		t.Fatalf("edge braces: %q", got)
	}
	// 10 x 10 x 10 = 1,000 patterns fit; one more alternative does not.
	ten := "{0,1,2,3,4,5,6,7,8,9}"
	if got := expandRuleGlobs([]string{ten + ten + ten}); len(got) != 1000 || got[0] != "000" || got[999] != "999" {
		t.Fatalf("1000 patterns: %d", len(got))
	}
	over := ten + ten + "{0,1,2,3,4,5,6,7,8,9,x}"
	if got := expandRuleGlobs([]string{over}); !reflect.DeepEqual(got, []string{over}) {
		t.Fatalf("over the budget: %d patterns", len(got))
	}
	// The budget is the rule's: a second pattern only gets what is left.
	if got := expandRuleGlobs([]string{ten + ten + ten, "{a,b}"}); len(got) != 1001 || got[1000] != "{a,b}" {
		t.Fatalf("shared budget: %d %q", len(got), got[len(got)-1])
	}
}

// MEM-05: the cap of an on-demand file follows the context window:
// 40,000 characters at 200K; at 1M 200,000 on Opus 4.6 and Sonnet 4.6
// and 150,000 on later models.
func TestOnDemandCapByWindow(t *testing.T) {
	for _, c := range []struct {
		window int64
		model  string
		want   int
	}{
		{200_000, "claude-opus-4-8", 40000},
		{0, "claude-opus-4-8", 40000},
		{1_000_000, "claude-opus-4-6", 200000},
		{1_000_000, "claude-sonnet-4-6", 200000},
		{1_000_000, "claude-opus-4-8", 150000},
	} {
		if got := OnDemandCap(c.window, c.model); got != c.want {
			t.Errorf("%d %s: %d, want %d", c.window, c.model, got, c.want)
		}
	}
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(ws, "sub", "AGENTS.md")
	if err := os.WriteFile(nested, []byte(strings.Repeat("line of text\n", 5000)), 0o644); err != nil { // 65,000 characters
		t.Fatal(err)
	}
	for _, c := range []struct {
		cap  int
		want bool
	}{{0, true}, {150000, false}} {
		b := Discover(Options{WorkspaceRoot: ws, Activated: []string{nested}, OnDemandMaxChars: c.cap, MaxFileBytes: 1 << 20, MaxTotalBytes: 4 << 20})
		if len(b.Files) != 1 || b.Files[0].Truncated != c.want {
			t.Fatalf("cap %d: %s", c.cap, fmt.Sprint(len(b.Files)))
		}
	}
}

// CONF: CLAUDE_CODE_DISABLE_CLAUDE_MDS and --bare load no instruction
// file (Options.Disabled); --bare with explicitly requested directories
// loads only those and the managed file (Options.OnlyExplicit).
func TestInstructionControls(t *testing.T) {
	root := t.TempDir()
	ws, user, extra, managed := filepath.Join(root, "ws"), filepath.Join(root, "user"), filepath.Join(root, "extra"), filepath.Join(root, "managed")
	for dir, body := range map[string]string{ws: "project", user: "user", extra: "extra", managed: "managed"} {
		if err := os.MkdirAll(filepath.Join(dir, ".sxh", "rules"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, ".sxh", "rules", "go.md"), []byte("---\npaths: \"*.go\"\n---\ngo rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := Options{WorkspaceRoot: ws, UserDir: user, ManagedFile: filepath.Join(managed, "AGENTS.md"), InstructionDirs: []string{extra}}
	contents := func(o Options) string {
		var out []string
		for _, f := range Discover(o).Files {
			out = append(out, f.Content)
		}
		return strings.Join(out, " ")
	}
	if got := contents(opts); got != "managed user project extra" {
		t.Fatalf("default: %q", got)
	}
	off := opts
	off.Disabled = true
	if got := contents(off); got != "" {
		t.Fatalf("disabled: %q", got)
	}
	if got := OnDemandFor(off, "main.go"); len(got) != 0 {
		t.Fatalf("disabled on-demand: %v", got)
	}
	if got := OnDemandFor(opts, "main.go"); len(got) != 1 {
		t.Fatalf("on-demand: %v", got)
	}
	bare := opts
	bare.OnlyExplicit = true
	if got := contents(bare); got != "managed extra" {
		t.Fatalf("only explicit: %q", got)
	}
}
