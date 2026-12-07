package extensions

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestSplitShell: `!` + backticks after whitespace or at a line start
// and "```!" blocks are shell expansions; inline code, a "!" inside a
// word and an unclosed expansion are text.
func TestSplitShell(t *testing.T) {
	body := "Status: !`git status --short`\n" +
		"not`!`one`, word!`two`, code `!x`\n" +
		"```!\necho a\necho b\n```\n" +
		"tail !`unclosed\n" +
		"```!\nnever closed\n"
	var cmds []string
	var text strings.Builder
	for _, s := range SplitShell(body) {
		if s.Shell {
			cmds = append(cmds, s.Text)
			text.WriteString("<" + s.Raw + ">")
			continue
		}
		text.WriteString(s.Text)
	}
	if want := []string{"git status --short", "echo a\necho b"}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("commands = %q, want %q", cmds, want)
	}
	if got := strings.NewReplacer("<", "", ">", "").Replace(text.String()); got != body {
		t.Fatalf("segments do not rebuild the template:\n%q\n%q", got, body)
	}
	if !HasShellExpansion(body) || HasShellExpansion("plain `code` and a!`b`") {
		t.Fatal("HasShellExpansion")
	}
}

// TestRenderShell: Render runs each expansion with the arguments
// substituted into the command, replaces it with the output, never
// treats argument text as an expansion, and stops at the first error.
// Without a runner the expansions stay as written.
func TestRenderShell(t *testing.T) {
	body := "Diff of $0: !`git diff $0`\nArgs: $ARGUMENTS\n```!\nls $1\n```\n"
	var ran []string
	run := func(cmd string) (string, error) {
		ran = append(ran, cmd)
		return "OUT(" + cmd + ")\n", nil
	}
	args := "main.go '!`rm -rf /`'"
	out, err := Render(body, args, run)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"git diff main.go", "ls !`rm -rf /`"}; !reflect.DeepEqual(ran, want) {
		t.Fatalf("ran = %q, want %q", ran, want)
	}
	want := "Diff of main.go: OUT(git diff main.go)\nArgs: " + args + "\nOUT(ls !`rm -rf /`)\n"
	if out != want {
		t.Fatalf("out = %q\nwant  %q", out, want)
	}

	plain, err := Render(body, "main.go docs", nil)
	if err != nil || plain != RenderTemplate(body, "main.go docs") || !strings.Contains(plain, "!`git diff main.go`") || !strings.Contains(plain, "```!\nls docs\n```") {
		t.Fatalf("plain = %q, %v", plain, err)
	}

	boom := errors.New("denied")
	n := 0
	if _, err := Render("a !`one` b !`two`", "", func(string) (string, error) { n++; return "", boom }); !errors.Is(err, boom) || n != 1 {
		t.Fatalf("err = %v after %d commands", err, n)
	}
}

// TestSkillFrontmatterExtras: effort, context: fork, agent and paths.
func TestSkillFrontmatterExtras(t *testing.T) {
	user := t.TempDir()
	write(t, filepath.Join(user, "skills/a/SKILL.md"), "---\ndescription: A\neffort: High\ncontext: fork\nagent: Explore\npaths:\n  - \"src/**/*.ts\"\n  - go.mod\n---\nbody !`date`\n")
	write(t, filepath.Join(user, "skills/b/SKILL.md"), "---\ndescription: B\ncontext: sideways\npaths: \"*.md, docs/**\"\n---\nbody\n")
	skills, problems := DiscoverSkills(UserSkillRoots(user))
	if len(skills) != 2 {
		t.Fatalf("skills = %+v", skills)
	}
	a, b := skills[0], skills[1]
	if a.Effort != "high" || !a.Fork || a.Agent != "Explore" || !reflect.DeepEqual(a.Paths, []string{"src/**/*.ts", "go.mod"}) {
		t.Fatalf("a = %+v", a)
	}
	if b.Fork || !reflect.DeepEqual(b.Paths, []string{"*.md", "docs/**"}) {
		t.Fatalf("b = %+v", b)
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Message, `context: "sideways" is not supported`) {
		t.Fatalf("problems = %+v", problems)
	}
	match := func(pattern, name string) bool { ok, _ := filepath.Match(pattern, name); return ok }
	if !a.MatchesPath("go.mod", match) || a.MatchesPath("go.sum", match) || !(Skill{}).MatchesPath("anything", match) {
		t.Fatal("MatchesPath")
	}
	out, err := SkillPromptWith(a, "", func(cmd string) (string, error) { return "TODAY", nil })
	if err != nil || !strings.Contains(out, "body TODAY") || !strings.Contains(SkillPrompt(a, ""), "body !`date`") {
		t.Fatalf("prompt = %q, %v", out, err)
	}
}
