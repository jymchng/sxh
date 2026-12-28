package extensions

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseFrontmatter(t *testing.T) {
	doc := "---\n" +
		"description: \"Review a PR\"\n" +
		"argument-hint: [pr-number] [focus]\n" +
		"allowed-tools: Read, Bash(git diff:*, git log:*), Grep\n" +
		"model: big-model\n" +
		"tags:\n  - a\n  - 'b c'\n" +
		"long: >\n  first line\n  second line\n" +
		"# a comment\n" +
		"disable-model-invocation: true\n" +
		"---\n" +
		"Body line 1\n---\nnot frontmatter\n"
	fm, body := ParseFrontmatter(doc)
	if fm.Get("description") != "Review a PR" || fm.Get("model") != "big-model" {
		t.Fatalf("scalars: %#v", fm)
	}
	// An inline list used as a hint keeps its text form.
	if got := fm.Get("argument-hint"); got != "[pr-number] [focus]" {
		t.Fatalf("argument-hint = %q", got)
	}
	want := []string{"Read", "Bash(git diff:*, git log:*)", "Grep"}
	if got := fm.List("allowed-tools"); !reflect.DeepEqual(got, want) {
		t.Fatalf("allowed-tools = %#v", got)
	}
	if got := fm.List("tags"); !reflect.DeepEqual(got, []string{"a", "b c"}) {
		t.Fatalf("tags = %#v", got)
	}
	if fm.Get("long") != "first line second line" {
		t.Fatalf("folded scalar = %q", fm.Get("long"))
	}
	if !fm.Bool("disable-model-invocation", false) || !fm.Bool("missing", true) {
		t.Fatal("Bool")
	}
	if body != "Body line 1\n---\nnot frontmatter\n" {
		t.Fatalf("body = %q", body)
	}

	for _, plain := range []string{"no frontmatter\n", "---\nunterminated: yes\n", ""} {
		fm, body := ParseFrontmatter(plain)
		if len(fm) != 0 || body != plain {
			t.Fatalf("plain %q -> %#v, %q", plain, fm, body)
		}
	}
	if fm, body := ParseFrontmatter("---\r\ndescription: crlf\r\n---\r\nbody\r\n"); fm.Get("description") != "crlf" || body != "body\n" {
		t.Fatalf("crlf: %#v %q", fm, body)
	}
}

func TestDiscoverCommandsNamespacingAndPrecedence(t *testing.T) {
	ws, user := t.TempDir(), t.TempDir()
	write(t, filepath.Join(ws, ".sxh/commands/hello.md"), "---\ndescription: Say hello\nargument-hint: [who]\n---\nHello $ARGUMENTS\n")
	write(t, filepath.Join(ws, ".sxh/commands/git/commit.md"), "Commit with message $0\n")
	write(t, filepath.Join(ws, ".sxh/commands/a/b/deep.md"), "deep\n")
	write(t, filepath.Join(ws, ".sxh/commands/notes.txt"), "ignored\n")
	write(t, filepath.Join(ws, ".sxh/commands/bad name.md"), "ignored\n")
	write(t, filepath.Join(ws, ".sxh/commands/.hidden/x.md"), "ignored\n")
	write(t, filepath.Join(ws, ".claude/commands/hello.md"), "shadowed\n")
	write(t, filepath.Join(ws, ".claude/commands/compat.md"), "---\nallowed-tools: [Read, Grep]\nmodel: m1\n---\ncompat body\n")
	write(t, filepath.Join(user, "commands/mine.md"), "user body\n")
	write(t, filepath.Join(user, "commands/hello.md"), "user hello\n")

	roots := append(ProjectCommandRoots(ws), UserCommandRoots(user)...)
	cmds, problems := DiscoverCommands(roots)
	var names []string
	by := map[string]Command{}
	for _, c := range cmds {
		names = append(names, c.Name)
		by[c.Name] = c
	}
	if want := []string{"a:b:deep", "compat", "git:commit", "hello", "mine"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
	h := by["hello"]
	if h.Source != SourceSxh || h.Scope != ScopeProject || h.Description != "Say hello" || h.ArgumentHint != "[who]" {
		t.Fatalf("hello = %+v", h)
	}
	if !strings.HasSuffix(h.Path, filepath.Join(".sxh", "commands", "hello.md")) || h.Body != "Hello $ARGUMENTS\n" {
		t.Fatalf("hello path/body = %q %q", h.Path, h.Body)
	}
	if c := by["compat"]; c.Source != SourceClaude || c.Model != "m1" || !reflect.DeepEqual(c.AllowedTools, []string{"Read", "Grep"}) {
		t.Fatalf("compat = %+v", c)
	}
	if c := by["git:commit"]; c.Description != "Commit with message $0" {
		t.Fatalf("description fallback = %q", c.Description)
	}
	if c := by["mine"]; c.Scope != ScopeUser || c.Source != SourceUser {
		t.Fatalf("mine = %+v", c)
	}
	// Two shadowed hello files and one invalid name are reported.
	if len(problems) != 3 {
		t.Fatalf("problems = %+v", problems)
	}

	// A plugin root prefixes its namespace.
	plug := t.TempDir()
	write(t, filepath.Join(plug, "sub/run.md"), "x\n")
	cmds, _ = DiscoverCommands([]Root{{Dir: plug, Scope: ScopeUser, Source: "plugin:tools", Namespace: "tools"}})
	if len(cmds) != 1 || cmds[0].Name != "tools:sub:run" {
		t.Fatalf("plugin commands = %+v", cmds)
	}
	// Missing roots are fine.
	if cmds, problems := DiscoverCommands(ProjectCommandRoots(t.TempDir())); len(cmds) != 0 || len(problems) != 0 {
		t.Fatalf("empty workspace: %v %v", cmds, problems)
	}
}

func TestRenderTemplate(t *testing.T) {
	cases := []struct{ body, args, want string }{
		{"Hello $ARGUMENTS!", "big world", "Hello big world!"},
		// Positional arguments count from 0, as in Claude Code; one
		// without its argument stays as written.
		{"fix $0 in $1 ($2)", `issue-7 "src/a b.go"`, "fix issue-7 in src/a b.go ($2)"},
		{"$0 and all: $ARGUMENTS", "x y", "x and all: x y"},
		{"$ARGUMENTS[1] then $ARGUMENTS[0], not $ARGUMENTS[7]", "x y", "y then x, not $ARGUMENTS[7]"},
		{"First arg: $0 ; second: $1 ; all: $ARGUMENTS", "", "First arg: $0 ; second: $1 ; all: "},
		{"cost is $5 or $10 or $ or $1x", "a", "cost is $5 or $10 or $ or $1x\n\nARGUMENTS: a"},
		{"body\n", "foo bar", "body\n\n\nARGUMENTS: foo bar"},
		{"no placeholder", "extra words", "no placeholder\n\nARGUMENTS: extra words"},
		{"no placeholder\n", "", "no placeholder\n"},
		{"status: !`git status`", "", "status: !`git status`"},
		{"$ARGUMENTS", "", ""},
	}
	for _, c := range cases {
		if got := RenderTemplate(c.body, c.args); got != c.want {
			t.Errorf("RenderTemplate(%q, %q) = %q, want %q", c.body, c.args, got, c.want)
		}
	}
	if !HasShellExpansion("a !`ls` b") || HasShellExpansion("plain") {
		t.Fatal("HasShellExpansion")
	}
	if got := SplitArguments(`a 'b c' "d \"e\"" f\ g`); !reflect.DeepEqual(got, []string{"a", "b c", `d "e"`, "f g"}) {
		t.Fatalf("SplitArguments = %#v", got)
	}
}

func TestDiscoverSkillsAndIndex(t *testing.T) {
	ws, user := t.TempDir(), t.TempDir()
	write(t, filepath.Join(ws, ".sxh/skills/pdf/SKILL.md"), "---\nname: pdf-tools\ndescription: Work with PDF files\nallowed-tools: Read\n---\nUse scripts/extract.py on $ARGUMENTS\n")
	write(t, filepath.Join(ws, ".sxh/skills/pdf/scripts/extract.py"), "print()\n")
	write(t, filepath.Join(ws, ".claude/skills/review/SKILL.md"), "---\ndescription: Review code\ndisable-model-invocation: true\n---\nreview body\n")
	write(t, filepath.Join(ws, ".claude/skills/pdf/SKILL.md"), "---\nname: pdf-tools\ndescription: shadowed\n---\nx\n")
	write(t, filepath.Join(ws, ".sxh/skills/empty/README.md"), "no SKILL.md here\n")
	write(t, filepath.Join(user, "skills/notes/SKILL.md"), "---\ndescription: Take notes\nuser-invocable: false\n---\nnotes body\n")

	skills, problems := DiscoverSkills(append(ProjectSkillRoots(ws), UserSkillRoots(user)...))
	// The folder names the skill; the frontmatter's name is shown
	// beside it and finds it too (Claude Code 2.1.358, live).
	if len(skills) != 3 || skills[0].Name != "notes" || skills[1].Name != "pdf" || skills[2].Name != "review" {
		t.Fatalf("skills = %+v", skills)
	}
	pdf := skills[1]
	if pdf.DisplayName != "pdf-tools" || !reflect.DeepEqual(pdf.Aliases, []string{"pdf-tools"}) {
		t.Fatalf("pdf = %+v", pdf)
	}
	if pdf.Description != "Work with PDF files" || pdf.Scope != ScopeProject || pdf.Source != SourceSxh ||
		pdf.Dir != filepath.Join(ws, ".sxh/skills/pdf") || pdf.EstimatedTokens() == 0 || !pdf.UserInvocable {
		t.Fatalf("pdf = %+v", pdf)
	}
	if skills[0].UserInvocable || skills[0].Scope != ScopeUser || !skills[2].DisableModelInvocation {
		t.Fatalf("flags: %+v", skills)
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Message, "shadowed") {
		t.Fatalf("problems = %+v", problems)
	}

	idx := SkillIndex(skills, ListingOptions{})
	if !strings.Contains(idx, "- pdf (pdf-tools): Work with PDF files") || !strings.Contains(idx, "- notes: Take notes") {
		t.Fatalf("index = %q", idx)
	}
	if strings.Contains(idx, "review") {
		t.Fatal("a disable-model-invocation skill is in the model's index")
	}
	if strings.Contains(idx, "extract.py") {
		t.Fatal("the index must not carry skill bodies")
	}
	if SkillIndex(nil, ListingOptions{}) != "" {
		t.Fatal("empty index must be empty")
	}
	// Over budget no skill is dropped: they are listed by name.
	if small := SkillIndex(skills, ListingOptions{Budget: 30}); !strings.Contains(small, "- pdf (pdf-tools)\n") || !strings.Contains(small, "- notes") {
		t.Fatalf("bounded index = %q", small)
	}

	p := SkillPrompt(pdf, "report.pdf")
	if !strings.Contains(p, "Base directory for this skill: "+pdf.Dir) || !strings.Contains(p, "Use scripts/extract.py on report.pdf") {
		t.Fatalf("prompt = %q", p)
	}
}

// TestSkillListing: Claude Code 2.1.337's listing. Descriptions (with
// " - " and when_to_use) are cut at skillListingMaxDescChars with "…";
// within the budget every line is whole; over it, descriptions are kept
// in order while they fit and the other skills are listed by name only;
// overrides apply (name-only, user-invocable-only, off).
func TestSkillListing(t *testing.T) {
	sk := func(name, desc, when string) Skill {
		return Skill{Name: name, Description: desc, WhenToUse: when, UserInvocable: true}
	}
	a := sk("alpha", "Alpha does things.", "Use for A.")
	b := sk("beta", strings.Repeat("b", 40), "")
	c := sk("gamma", "Gamma.", "")

	got, over := SkillListing([]Skill{a, b, c}, ListingOptions{})
	want := "- alpha: Alpha does things. - Use for A.\n- beta: " + strings.Repeat("b", 40) + "\n- gamma: Gamma."
	if got != want || over {
		t.Fatalf("listing = %q (over %v)", got, over)
	}

	// A bundled skill's description keeps its line breaks (Claude Code
	// 2.1.339's claude-api); a file skill's is put on one line.
	ml := sk("multi", "One.\nTwo  three.", "")
	bundled := ml
	bundled.Scope, bundled.Source = ScopeBundled, SourceBundled
	if got, _ := SkillListing([]Skill{ml, bundled}, ListingOptions{}); got != "- multi: One. Two three.\n- multi: One.\nTwo  three." {
		t.Fatalf("line breaks = %q", got)
	}

	// Per-skill cap: max-1 characters and "…".
	got, _ = SkillListing([]Skill{b}, ListingOptions{MaxDescChars: 10})
	if got != "- beta: "+strings.Repeat("b", 9)+"…" {
		t.Fatalf("capped = %q", got)
	}

	// Budget: names cost 7+6+7 plus 2 newlines = 22, leaving 48; alpha's
	// description (+33) fits, beta's (+42) no longer does, gamma's (+8)
	// does.
	got, over = SkillListing([]Skill{a, b, c}, ListingOptions{Budget: 70})
	want = "- alpha: Alpha does things. - Use for A.\n- beta\n- gamma: Gamma."
	if got != want || !over {
		t.Fatalf("budgeted = %q (over %v)", got, over)
	}

	// Over budget the descriptions are kept by rank, not by position
	// (Claude Code 2.1.337 `W2e`): gamma and beta are used, alpha never
	// was, so beta's (+42) is kept first and gamma's does not fit.
	rank := map[string]float64{"beta": 3, "gamma": 1}
	got, over = SkillListing([]Skill{a, b, c}, ListingOptions{Budget: 70, Priority: func(s Skill) float64 { return rank[s.Name] }})
	want = "- alpha\n- beta: " + strings.Repeat("b", 40) + "\n- gamma"
	if got != want || !over {
		t.Fatalf("ranked = %q (over %v)", got, over)
	}
	// A bundled skill's line is never shortened, whatever the budget.
	bb := b
	bb.Scope, bb.Source = ScopeBundled, SourceBundled
	got, over = SkillListing([]Skill{a, bb, c}, ListingOptions{Budget: 60})
	want = "- alpha\n- beta: " + strings.Repeat("b", 40) + "\n- gamma"
	if got != want || !over {
		t.Fatalf("bundled kept = %q (over %v)", got, over)
	}
	// The usage score: runs times a weight that halves every 7 days,
	// never under 0.1.
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		n    int
		days float64
		want float64
	}{{0, 0, 0}, {4, 0, 4}, {4, 7, 2}, {4, 14, 1}, {10, 70, 1}} {
		if got := SkillUsageScore(c.n, now.Add(-time.Duration(c.days*24)*time.Hour), now); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("score(%d runs, %v days) = %v, want %v", c.n, c.days, got, c.want)
		}
	}

	// Overrides.
	a2, b2, c2 := a, b, c
	a2.ApplyOverride(OverrideNameOnly)
	b2.ApplyOverride(OverrideUserInvocableOnly)
	c2.ApplyOverride(OverrideOff)
	if !b2.UserInvocable || c2.UserInvocable || !c2.DisableModelInvocation || a2.Override != OverrideNameOnly {
		t.Fatalf("overrides: %+v %+v %+v", a2, b2, c2)
	}
	got, _ = SkillListing([]Skill{a2, b2, c2, sk("delta", "D.", "")}, ListingOptions{})
	if got != "- alpha\n- delta: D." {
		t.Fatalf("with overrides = %q", got)
	}

	// Budget from the window: 200000 tokens * 4 * 1% = 8000 characters.
	if n := SkillListingBudget(0, 0); n != 8000 {
		t.Fatalf("default budget = %d", n)
	}
	if n := SkillListingBudget(1000000, 0.02); n != 80000 {
		t.Fatalf("budget = %d", n)
	}
}

// TestNoShellRender: with disableSkillShellExecution every expansion,
// inline or fenced, becomes Claude Code's placeholder.
func TestNoShellRender(t *testing.T) {
	out, err := Render("Status: !`git status`\n```!\nls\n```\nend $ARGUMENTS", "x", NoShell)
	if err != nil {
		t.Fatal(err)
	}
	want := "Status: " + ShellDisabledPlaceholder + "\n" + ShellDisabledPlaceholder + "\nend x"
	if out != want {
		t.Fatalf("render = %q, want %q", out, want)
	}
}

// TestRenderNamedArgumentsAndVariables: Claude Code 2.1.339's
// substitutions, as captured from `claude -p "/sub one 'two words' three"`
// and `/sub one` against a recording endpoint.
func TestRenderNamedArgumentsAndVariables(t *testing.T) {
	names := []string{"first", "second"}
	vars := map[string]string{"CLAUDE_SESSION_ID": "sid", "CLAUDE_SKILL_DIR": "/s", "CLAUDE_EFFORT": "medium", "CLAUDE_PROJECT_DIR": "/p"}
	cases := []struct{ body, args, want string }{
		{`A=$ARGUMENTS B=$0 C=$1 D=$2 E=$ARGUMENTS[1] F=$first G=$second H=\$0 I=\$ARGUMENTS J=\$first K=$firstx L=$third`, "one",
			`A=one B=one C=$1 D=$2 E=$ARGUMENTS[1] F=one G= H=$0 I=$ARGUMENTS J=$first K=$firstx L=$third`},
		{`S=${CLAUDE_SESSION_ID} DIR=${CLAUDE_SKILL_DIR} EFF=${CLAUDE_EFFORT} PD=${CLAUDE_PROJECT_DIR} PR=${CLAUDE_PLUGIN_ROOT} PDAT=${CLAUDE_PLUGIN_DATA} X=${CLAUDE_OTHER} sd=$CLAUDE_SKILL_DIR $0`, "one",
			`S=sid DIR=/s EFF=medium PD=/p PR=${CLAUDE_PLUGIN_ROOT} PDAT=${CLAUDE_PLUGIN_DATA} X=${CLAUDE_OTHER} sd=$CLAUDE_SKILL_DIR one`},
		{`a=\$third b=\$9 c=\\$0 d=\${CLAUDE_SESSION_ID} e=\$ f=$first[0] g=$first.x h=\$ARGUMENTS[0] i=$second j="$1" k=$ARGUMENTSx l=$10 m=\$firstx`, "one 'two words' three",
			`a=\$third b=$9 c=\\one d=\sid e=\$ f=$first[0] g=one.x h=$ARGUMENTS[0] i=two words j="two words" k=one 'two words' threex l=$10 m=\$firstx`},
		{`a=\$third b=\$9 c=\\$0 d=\${CLAUDE_SESSION_ID} e=\$ f=$first[0] g=$first.x h=\$ARGUMENTS[0] i=$second j="$1" k=$ARGUMENTSx l=$10 m=\$firstx`, "",
			`a=\$third b=$9 c=\\$0 d=\sid e=\$ f=$first[0] g=.x h=$ARGUMENTS[0] i= j="$1" k=x l=$10 m=\$firstx`},
	}
	for _, c := range cases {
		got, err := RenderWith(c.body, c.args, RenderOptions{Names: names, Vars: vars})
		if err != nil || got != c.want {
			t.Errorf("RenderWith(%q, %q)\n got %q\nwant %q (%v)", c.body, c.args, got, c.want, err)
		}
	}
	fm, _ := ParseFrontmatter("---\narguments: first second 3\n---\n")
	if got := ArgumentNames(fm); !reflect.DeepEqual(got, names) {
		t.Fatalf("ArgumentNames(string) = %#v", got)
	}
	fm, _ = ParseFrontmatter("---\narguments: [first, second]\n---\n")
	if got := ArgumentNames(fm); !reflect.DeepEqual(got, names) {
		t.Fatalf("ArgumentNames(list) = %#v", got)
	}
}

// TestSkillLocations: Claude Code's skill locations and reserved names:
// the project folders from the workspace up to the repository root, the
// managed folder, nested folders; a "synced" folder, a folder with a
// plugin manifest, "anthropic-skills" and names with hidden characters
// or angle brackets are not skills.
func TestSkillLocations(t *testing.T) {
	repo := t.TempDir()
	ws := filepath.Join(repo, "apps", "web")
	write(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(repo, ".claude/skills/top/SKILL.md"), "---\ndescription: top\n---\nx\n")
	write(t, filepath.Join(repo, ".claude/skills/both/SKILL.md"), "---\ndescription: from the root\n---\nx\n")
	write(t, filepath.Join(repo, "apps/.claude/skills/mid/SKILL.md"), "---\ndescription: mid\n---\nx\n")
	write(t, filepath.Join(ws, ".claude/skills/both/SKILL.md"), "---\ndescription: from the workspace\n---\nx\n")
	write(t, filepath.Join(ws, ".claude/skills/synced/SKILL.md"), "---\ndescription: synced\n---\nx\n")
	write(t, filepath.Join(ws, ".claude/skills/plug/SKILL.md"), "---\ndescription: plug\n---\nx\n")
	write(t, filepath.Join(ws, ".claude/skills/plug/.claude-plugin/plugin.json"), `{"name":"plug"}`)
	write(t, filepath.Join(ws, ".claude/skills/res/SKILL.md"), "---\nname: anthropic-skills\ndescription: reserved\n---\nx\n")
	write(t, filepath.Join(ws, ".claude/skills/hid/SKILL.md"), "---\nname: \"a‮b\"\ndescription: bidi\n---\nx\n")
	write(t, filepath.Join(ws, ".claude/skills/ang/SKILL.md"), "---\nname: a<b>\ndescription: angle\n---\nx\n")
	write(t, filepath.Join(ws, "pkg/deep/.claude/skills/nested/SKILL.md"), "---\ndescription: nested\n---\nx\n")
	write(t, filepath.Join(ws, "pkg/deep/src/a.go"), "package a\n")

	if got, want := ProjectDirsUp(ws), []string{ws, filepath.Join(repo, "apps"), repo}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ProjectDirsUp = %v, want %v", got, want)
	}
	// Outside a repository: up to the home folder, never it (Claude
	// Code's getProjectDirsUpToHome).
	home := t.TempDir()
	t.Setenv("HOME", home)
	outside := filepath.Join(home, "a", "b")
	if got, want := ProjectDirsUp(outside), []string{outside, filepath.Join(home, "a")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ProjectDirsUp outside a repository = %v, want %v", got, want)
	}
	if got := ProjectDirsUp(home); len(got) != 0 {
		t.Fatalf("ProjectDirsUp of the home folder = %v", got)
	}
	// An automount root is passed over (Claude Code's H2).
	t.Setenv("CLAUDE_CODE_AUTOMOUNT_ROOTS", filepath.Join(home, "a"))
	if got, want := ProjectDirsUp(outside), []string{outside}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ProjectDirsUp past an automount root = %v, want %v", got, want)
	}
	roots := ProjectSkillRoots(ws)
	skills, problems := DiscoverSkills(roots)
	var names []string
	for _, s := range skills {
		names = append(names, s.Name+"="+s.Description)
	}
	if want := []string{"both=from the workspace", "mid=mid", "top=top"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("skills = %v, want %v (problems %v)", names, want, problems)
	}
	if len(problems) != 4 { // the shadowed "both" and the three refused names
		t.Fatalf("problems = %+v", problems)
	}
	if got := SkillsDirPlugins(roots); len(got) != 1 || got[0] != filepath.Join(ws, ".claude/skills/plug") {
		t.Fatalf("SkillsDirPlugins = %v", got)
	}
	if got := NestedSkillDirs(ws, filepath.Join(ws, "pkg/deep/src/a.go")); len(got) != 1 || got[0] != filepath.Join(ws, "pkg/deep") {
		t.Fatalf("NestedSkillDirs = %v", got)
	}
	if got := NestedSkillDirs(ws, filepath.Join(ws, "main.go")); len(got) != 0 {
		t.Fatalf("NestedSkillDirs of a workspace file = %v", got)
	}
	m := ManagedSkillRoots("/etc/sxh/managed-settings.json")
	if len(m) != 1 || m[0].Dir != "/etc/sxh/.claude/skills" || m[0].Scope != ScopeManaged {
		t.Fatalf("ManagedSkillRoots = %+v", m)
	}
}

// SKILL: Claude Code 2.1.340 does not load a project or plugin skill or
// command whose frontmatter is over 64 KB, and names the file; a
// user-level one still loads, and so does a large body.
func TestFrontmatterOverLimit(t *testing.T) {
	ws, user := t.TempDir(), t.TempDir()
	big := "---\ndescription: big\nnote: " + strings.Repeat("x", 64<<10) + "\n---\nbody\n"
	write(t, filepath.Join(ws, ".sxh/skills/big/SKILL.md"), big)
	write(t, filepath.Join(ws, ".sxh/skills/bigbody/SKILL.md"), "---\ndescription: ok\n---\n"+strings.Repeat("y", 70<<10)+"\n")
	write(t, filepath.Join(user, "skills/mine/SKILL.md"), big)
	skills, problems := DiscoverSkills(append(ProjectSkillRoots(ws), UserSkillRoots(user)...))
	var names []string
	for _, s := range skills {
		names = append(names, s.Name)
	}
	if strings.Join(names, ",") != "bigbody,mine" {
		t.Fatalf("skills = %v", names)
	}
	if len(problems) != 1 || problems[0].Message != "its frontmatter is over 64 KB or has too many YAML aliases" ||
		problems[0].Path != filepath.Join(ws, ".sxh/skills/big/SKILL.md") {
		t.Fatalf("problems = %+v", problems)
	}
	write(t, filepath.Join(ws, ".sxh/commands/big.md"), big)
	cmds, problems := DiscoverCommands(ProjectCommandRoots(ws))
	if len(cmds) != 0 || len(problems) != 1 || problems[0].Message != "its frontmatter is over 64 KB or has too many YAML aliases" {
		t.Fatalf("commands = %+v, problems = %+v", cmds, problems)
	}
}

// The frontmatter "compatibility" key is read (one line, at most 500
// characters); metadata and license have no effect, as in Claude Code.
func TestSkillCompatibilityKey(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "vpn", "SKILL.md"), "---\nname: vpn\ndescription: Wiki.\ncompatibility: Needs the corporate VPN\n  and wikictl.\nlicense: MIT\nmetadata:\n  owner: docs\n---\nbody\n")
	write(t, filepath.Join(dir, "long", "SKILL.md"), "---\nname: long\ndescription: Long.\ncompatibility: "+strings.Repeat("x", 600)+"\n---\nbody\n")
	skills, probs := DiscoverSkills([]Root{{Dir: dir, Scope: ScopeUser, Source: "user"}})
	if len(skills) != 2 || len(probs) != 0 {
		t.Fatalf("skills = %d, problems = %v", len(skills), probs)
	}
	by := map[string]Skill{}
	for _, s := range skills {
		by[s.Name] = s
	}
	if got := by["vpn"].Compatibility; got != "Needs the corporate VPN and wikictl." {
		t.Fatalf("compatibility = %q", got)
	}
	if got := by["long"].Compatibility; len(got) != MaxCompatibilityChars {
		t.Fatalf("long compatibility has %d characters", len(got))
	}
}

// TestWorktreeFallbackDirs: in a linked git worktree whose root has no
// .claude/skills of its own, the main checkout's is read after the
// worktree's folders (Claude Code 2.1.337 O9r, seen live in 2.1.346:
// "Loading skills from: … project=[<main>/.claude/skills]"); a folder
// of its own, or a plain repository, has no fallback.
func TestWorktreeFallbackDirs(t *testing.T) {
	main := t.TempDir()
	wt := filepath.Join(t.TempDir(), "wt")
	gitDir := filepath.Join(main, ".git", "worktrees", "wt")
	write(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(gitDir, "commondir"), "../..\n")
	write(t, filepath.Join(gitDir, "gitdir"), filepath.Join(wt, ".git")+"\n")
	write(t, filepath.Join(wt, ".git"), "gitdir: "+gitDir+"\n")
	write(t, filepath.Join(main, ".claude/skills/m/SKILL.md"), "---\ndescription: main\n---\nx\n")
	sub := filepath.Join(wt, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := MainCheckout(wt); got != main {
		t.Fatalf("MainCheckout = %q, want %q", got, main)
	}
	if got := MainCheckout(main); got != "" {
		t.Fatalf("MainCheckout of the main checkout = %q", got)
	}
	dirs := func(ws, kind string, fallback bool) []string {
		var out []string
		for _, d := range ProjectKindDirs(ws, kind, fallback) {
			out = append(out, d.Dir)
		}
		return out
	}
	want := []string{
		filepath.Join(sub, ".sxh/skills"), filepath.Join(sub, ".claude/skills"),
		filepath.Join(wt, ".sxh/skills"), filepath.Join(wt, ".claude/skills"),
		filepath.Join(main, ".sxh/skills"), filepath.Join(main, ".claude/skills"),
	}
	if got := dirs(sub, "skills", true); !reflect.DeepEqual(got, want) {
		t.Fatalf("ProjectKindDirs = %v, want %v", got, want)
	}
	if got := dirs(sub, "skills", false); !reflect.DeepEqual(got, want[:4]) {
		t.Fatalf("ProjectKindDirs without the fallback = %v", got)
	}
	skills, _ := DiscoverSkills(ProjectSkillRoots(sub))
	if len(skills) != 1 || skills[0].Name != "m" {
		t.Fatalf("skills in the worktree = %+v", skills)
	}
	// The worktree's own .claude/skills (even empty) ends the fallback
	// for .claude; .sxh keeps its own.
	if err := os.MkdirAll(filepath.Join(wt, ".claude/skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := dirs(sub, "skills", true); !reflect.DeepEqual(got, want[:5]) {
		t.Fatalf("ProjectKindDirs with the worktree's own folder = %v", got)
	}
	// Commands and agents fall back the same way.
	if got := dirs(sub, "commands", true); len(got) != 6 || got[5] != filepath.Join(main, ".claude/commands") {
		t.Fatalf("command folders = %v", got)
	}
}

// TestSkillNames358: Claude Code 2.1.358 (live, capture
// cc-2.1.358/extensions-runtime, cases sk1 to sk3) names a skill by its
// folder; the frontmatter's name is listed beside it when it can be
// shown and is not taken, and a description that is a list is not one.
func TestSkillNames358(t *testing.T) {
	ws := t.TempDir()
	for folder, fm := range map[string]string{
		"d01": "name: Has_Upper\ndescription: one", "d02": "name: x/y\ndescription: two", "d03": "name: a:b.c-d\ndescription: three",
		"d04": "name: with space\ndescription: four", "d05": "name: dup\ndescription: five", "d06": "name: dup\ndescription: six",
		"d07": "name: same\ndescription: seven", "same": "name: same\ndescription: eight", "d09": "name: ünï\ndescription: nine",
		"d10": "name: 'q\"q'\ndescription: ten", "With Space": "description: eleven", "lst": "description:\n  - a\n  - b",
	} {
		write(t, filepath.Join(ws, ".claude/skills", folder, "SKILL.md"), "---\n"+fm+"\n---\nBody of "+folder+"\n")
	}
	skills, problems := DiscoverSkills(ProjectSkillRoots(ws))
	if len(skills) != 12 || len(problems) != 1 || !strings.Contains(problems[0].Message, "no description") {
		t.Fatalf("%d skills, problems %+v", len(skills), problems)
	}
	by := map[string]Skill{}
	for _, s := range skills {
		by[s.Name] = s
	}
	if s := by["With Space"]; s.UserInvocable || s.Description != "eleven" {
		t.Errorf("a folder with a space is the model's only: %+v", s)
	}
	if s := by["d04"]; s.DisplayName != "" || !reflect.DeepEqual(s.Aliases, []string{"with space"}) {
		t.Errorf("d04 = %+v", s)
	}
	if s := by["lst"]; s.Description != "Body of lst" {
		t.Errorf("lst description = %q", s.Description)
	}
	// (The module puts them in Claude Code's order: listingOrder.)
	want := "- With Space: eleven\n- d01 (Has_Upper): one\n- d02: two\n- d03 (a:b.c-d): three\n- d04: four\n- d05 (dup): five\n- d06: six\n- d07: seven\n- d09 (ünï): nine\n- d10: ten\n- lst: Body of lst\n- same: eight"
	if got, _ := SkillListing(skills, ListingOptions{}); got != want {
		t.Errorf("listing:\n%s\nwant\n%s", got, want)
	}
}
