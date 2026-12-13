package bundledskills

import (
	"strings"
	"testing"
)

type branchFacts struct {
	Facts
	branch string
}

func (b branchFacts) DefaultBranch() string { return b.branch }

// OWN-033: the five skills Claude Code ships switched off are known,
// each with its gate, and their prompts are Claude Code's with "Claude"
// read as "sxh".
func TestGatedSkills(t *testing.T) {
	want := map[string]string{"commit": GateGit, "pr": GateGit, "explain-usage": GateCowork, "setup-claude": GateCowork, "eval-builder": GateEvalBuilder}
	got := Gated()
	if len(got) != len(want) {
		t.Fatalf("gated skills = %d, want %d", len(got), len(want))
	}
	for _, s := range got {
		if want[s.Name] == "" || s.Gate != want[s.Name] {
			t.Errorf("%s: gate %q, want %q", s.Name, s.Gate, want[s.Name])
		}
		if s.Description == "" || s.MenuDescription == "" {
			t.Errorf("%s: no description", s.Name)
		}
		if l, ok := Lookup(s.Name); !ok || l.Gate != s.Gate {
			t.Errorf("Lookup(%s) = %v %v", s.Name, l.Name, ok)
		}
		p := s.Prompt(Env{})
		// explain-usage names the configuration folder as a shell would.
		p = strings.ReplaceAll(p, "${SXH_CONFIG_DIR:-$HOME/.sxh}", "")
		for _, left := range []string{"${", "{{", "Claude Code", "\\u20", ".claude/"} {
			if strings.Contains(p, left) {
				t.Errorf("%s: prompt holds %q", s.Name, left)
			}
		}
	}
	for _, s := range All() {
		if s.Gate == "" && want[s.Name] != "" {
			t.Errorf("%s is listed without a gate", s.Name)
		}
	}
	if s, ok := Lookup("setup-cowork"); !ok || s.Name != "setup-claude" {
		t.Errorf("alias setup-cowork = %v %v", s.Name, ok)
	}
}

func TestCommitSkillPrompt(t *testing.T) {
	s, _ := Lookup("commit")
	ran := 0
	p := s.Prompt(Env{Args: "  keep it\nshort ", Shell: func(tpl string) string {
		ran++
		if strings.Contains(tpl, "keep it") {
			t.Error("the user's guidance went through the shell expansion")
		}
		return strings.ReplaceAll(tpl, "!`git status`", "On branch topic")
	}})
	if ran != 1 {
		t.Fatalf("shell ran %d times", ran)
	}
	for _, w := range []string{
		"## Context\n\n- Current git status: On branch topic\n- Current git diff (staged and unstaged changes): !`git diff HEAD --`\n- Current branch: !`git branch --show-current`\n- Recent commits: !`git log --oneline -10`\n\nUser guidance for this commit: keep it short\n\n## Git Safety Protocol\n",
		"- Do not commit files that likely contain secrets (.env, credentials.json, .sxh/settings.local.json, etc).",
		"ALWAYS pass the commit message inline via a HEREDOC, never from a file or template (`-F`, `--file` and `-t` are refused while this skill runs):\n```\ngit commit -m \"$(cat <<'EOF'\nCommit message here.\nEOF\n)\"\n```\n",
		"and do not use any non-git tools for this task.",
	} {
		if !strings.Contains(p, w) {
			t.Errorf("commit prompt lacks %q", w)
		}
	}
	if p := s.Prompt(Env{}); !strings.Contains(p, "- Recent commits: !`git log --oneline -10`\n\n## Git Safety Protocol") {
		t.Errorf("commit prompt without guidance:\n%.400s", p)
	}
	if strings.Contains(p, "Co-Authored-By") || strings.Contains(p, "Generated with") {
		t.Error("the commit prompt holds an attribution line (sxh adds none)")
	}
	if got := strings.Join(s.AllowedTools, "|"); got != "Bash(git add *)|Bash(git status)|Bash(git status *)|Bash(git commit -m *)" {
		t.Errorf("allowed = %s", got)
	}
	for _, w := range []string{"Bash(git add -f*)", "Bash(git commit *--am*)", "Bash(git commit *--no-veri*)", "Bash(git commit -F*)"} {
		if !contains(s.DisallowedTools, w) {
			t.Errorf("commit does not forbid %s", w)
		}
	}
}

func TestPRSkillPrompt(t *testing.T) {
	s, _ := Lookup("pr")
	p := s.Prompt(Env{Args: "draft"})
	for _, w := range []string{
		"- Commits since origin/main: !`git log --oneline origin/main..HEAD`\n- Full diff vs origin/main: !`git diff origin/main...HEAD`\n\nUser guidance for this PR: draft\n\n## Git Safety Protocol",
		"(every commit since main, not just the latest)",
		"   - GitHub notifies the owner of any `@name` written in a PR, issue, or comment.",
		"gh pr create --title \"the pr title\" --body \"$(cat <<'EOF'\n## Summary\n<1-3 bullet points>\n\n## Test plan\n[Bulleted markdown checklist of TODOs for testing the pull request...]\nEOF\n)\"",
		"3. Return the PR URL when you're done, so the user can see it.",
	} {
		if !strings.Contains(p, w) {
			t.Errorf("pr prompt lacks %q", w)
		}
	}
	if p := s.Prompt(Env{Facts: branchFacts{branch: "release/2.x"}}); !strings.Contains(p, "origin/release/2.x...HEAD") {
		t.Error("the default branch is not used")
	}
	// A name that could carry a command is not put into the git lines.
	if p := s.Prompt(Env{Facts: branchFacts{branch: "x`; rm -rf ~ #"}}); !strings.Contains(p, "origin/main...HEAD") || strings.Contains(p, "rm -rf") {
		t.Error("an unsafe branch name reached the prompt")
	}
	for _, w := range []string{"Bash(git push *--force*)", "Bash(gh pr create *--body-file*)", "Bash(gh pr create *--base*)"} {
		if !contains(s.DisallowedTools, w) {
			t.Errorf("pr does not forbid %s", w)
		}
	}
}

func TestCoworkAndEvalSkillPrompts(t *testing.T) {
	s, _ := Lookup("explain-usage")
	if p := s.Prompt(Env{Args: " last hour "}); !strings.HasPrefix(p, "Show me where this session's tokens went.\n\nThe transcript is a *.jsonl file at `${SXH_CONFIG_DIR:-$HOME/.sxh}/projects/*/`.") ||
		!strings.Contains(p, "sxh's instructions (the system prompt and tool list that get re-read each turn)") || !strings.HasSuffix(p, "\n\n## User Request\n\nlast hour") {
		t.Errorf("explain-usage:\n%.300s", p)
	}
	s, _ = Lookup("setup-claude")
	if p := s.Prompt(Env{}); !strings.HasPrefix(p, "# Guided setup\n\nHelp the user get sxh set up for their work. Six steps — role, plugins, connectors, try a skill, writing voice, wrap.") ||
		!strings.Contains(p, "- Product management\n- Engineering\n") || !strings.Contains(p, "- Healthcare\n\nIn the plain-text case, end your turn after asking.") || strings.Contains(p, "## User Request") {
		t.Errorf("setup-claude:\n%.300s", p)
	}
	s, _ = Lookup("eval-builder")
	if p := s.Prompt(Env{Args: "how good is it?"}); !strings.HasPrefix(p, "# Code review eval\n\nWith the user you build an eval set:") ||
		!strings.Contains(p, "```sh\nsxh code-review eval show --json\n```") || !strings.Contains(p, "If the set isn't in `.sxh/code-review/eval/`") ||
		!strings.HasSuffix(p, "## User Request\n\nhow good is it?") || !s.ClosedToRepositories {
		t.Errorf("eval-builder:\n%.300s", p)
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
