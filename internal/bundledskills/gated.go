package bundledskills

import (
	"regexp"
	"strings"
)

// The bundled skills Claude Code ships switched off (owner decision
// OWN-033, 2026-12-13): commit, pr, explain-usage, setup-claude and
// eval-builder. sxh ships them off too, each behind the switch Claude
// Code 2.1.337 reads:
//
//   - commit and pr: the server flag tengu_cinder_relay, false without
//     the flag service (bundle `Ue()`). sxh has no flag service, so the
//     switch is SXH_ENABLE_GIT_SKILLS=1.
//   - explain-usage and setup-claude: CLAUDE_CODE_ENTRYPOINT set to
//     remote_cowork (bundle `wy() || ch()`), the same variable in sxh.
//   - eval-builder: the server flag tengu_melodic_tide, false without
//     the flag service (bundle `wBo()`), and not in a remote workspace.
//     In sxh the switch is SXH_ENABLE_EVAL_BUILDER=1.
//
// The module that lists the skills asks Gate for each (extensions
// module, bundled.go gateOn).
const (
	GateGit         = "git"
	GateCowork      = "cowork"
	GateEvalBuilder = "eval-builder"

	// EnvGitSkills and EnvEvalBuilder switch the flag-gated skills on.
	EnvGitSkills   = "SXH_ENABLE_GIT_SKILLS"
	EnvEvalBuilder = "SXH_ENABLE_EVAL_BUILDER"
	// EnvEntrypoint and EntrypointCowork switch the Cowork skills on.
	EnvEntrypoint    = "CLAUDE_CODE_ENTRYPOINT"
	EntrypointCowork = "remote_cowork"
)

// Gated lists the skills that are off unless their gate is on, in
// Claude Code's registration order.
func Gated() []Skill {
	return []Skill{commit(), pr(), explainUsage(), setupClaude(), evalBuilder()}
}

// GitFacts is the optional part of Facts the pr skill asks.
type GitFacts interface {
	// DefaultBranch is the repository's default branch ("" unknown).
	DefaultBranch() string
}

// shell runs the "!`command`" expansions of a template when the
// invocation can run them; otherwise the template is returned as it is.
func (e Env) shell(template string) string {
	if e.Shell == nil {
		return template
	}
	return e.Shell(template)
}

// guidance is the "User guidance for this <what>: …" paragraph (empty
// without arguments). It is put in after the shell expansions ran, so
// nothing the user typed runs as a command.
func guidance(args, what string) string {
	a := strings.Join(strings.Fields(args), " ")
	if a == "" {
		return ""
	}
	return "\nUser guidance for this " + what + ": " + a + "\n"
}

// The commands the git skills forbid while they run (Claude Code
// 2.1.337 `zyn`, `jyn`, `S_r`, `Gyn`, `Wyn`, `__r`, `y_r`).
var (
	gitAddForbidden    = []string{"git add --f*", "git add * --f*", "git add -f*", "git add * -f*", "git add --c*", "git add * --c*"}
	gitCommitForbidden = []string{"git commit *--fil*", "git commit -F*", "git commit * -F*", "git commit *--te*", "git commit -t*", "git commit * -t*", "git commit *--pathspec-fr*", "git commit *--no-veri*", "git commit *--no-g*", "git commit *--am*", "git commit *--allow-empty*", "git commit *--reu*", "git commit *--ree*"}
	gitOutputForbidden = []string{"git *--output*"}
	gitCheckoutForce   = []string{"git checkout *--f*", "git checkout -f*", "git checkout * -f*"}
	gitPushForbidden   = []string{"git push *--force*", "git push -f*", "git push * -f*", "git push *--de*", "git push -d*", "git push * -d*", "git push * :**", `git push *":**`, "git push *':**", "git push * +*", `git push *"+*`, "git push *'+*", "git push *--pu*", "git push -o*", "git push * -o*", "git push *--m*", "git push *--pru*", "git push *--no-veri*", "git push *--rece*", "git push *--e*"}
	ghCreateForbidden  = []string{"gh pr create *--repo*", "gh pr create -R*", "gh pr create * -R*", "gh pr create *--body-file*", "gh pr create -F*", "gh pr create * -F*", "gh pr create *--head*", "gh pr create -H*", "gh pr create * -H*", "gh pr create *--recover*"}
	ghCreateBase       = []string{"gh pr create *--base*", "gh pr create * -B*"}
)

func bash(patterns ...[]string) []string {
	var out []string
	for _, list := range patterns {
		for _, p := range list {
			out = append(out, "Bash("+p+")")
		}
	}
	return out
}

func commit() Skill {
	return Skill{
		Name:            "commit",
		Gate:            GateGit,
		MenuDescription: "Create a git commit",
		Description:     "Create a git commit. Use whenever you are about to create a commit, whether the user asked for one or it is a step in your current task — it gathers git context and applies the required commit workflow (message style, staging rules, attribution).",
		ArgumentHint:    "[guidance]",
		// Claude Code allows its "certified" git add, git status and git
		// commit forms; sxh's rules name the same commands.
		AllowedTools:    bash([]string{"git add *", "git status", "git status *", "git commit -m *"}),
		DisallowedTools: bash(gitAddForbidden, gitCommitForbidden),
		Shell:           true,
		Prompt: func(e Env) string {
			return strings.Replace(e.shell(text("commit/prompt.md")), "{{GUIDANCE}}", guidance(e.Args, "commit"), 1)
		},
	}
}

// branchName is Claude Code's check of the default branch's name
// before it goes into the pr skill's git commands.
var branchName = regexp.MustCompile(`^[A-Za-z0-9._/+][A-Za-z0-9._/+-]*$`)

func pr() Skill {
	return Skill{
		Name:            "pr",
		Gate:            GateGit,
		MenuDescription: "Create a pull request",
		Description:     "Create a GitHub pull request. Use whenever you are about to open a PR, whether the user asked for one or it is a step in your current task — it gathers branch context and applies the required PR workflow (gh CLI, title/body format, attribution).",
		ArgumentHint:    "[guidance]",
		AllowedTools: bash([]string{"git status", "git status *", "git log --oneline *", "git diff origin/*", "git branch --show-current",
			"git checkout -b *", "gh pr create --title * --body *", "gh pr view *", "git push origin *", "git push -u origin *"}),
		DisallowedTools: bash(gitOutputForbidden, gitCheckoutForce, gitPushForbidden, ghCreateForbidden, ghCreateBase),
		Shell:           true,
		Prompt: func(e Env) string {
			branch := "main"
			if g, ok := e.Facts.(GitFacts); ok {
				if b := g.DefaultBranch(); branchName.MatchString(b) {
					branch = b
				}
			}
			body := e.shell(strings.ReplaceAll(text("pr/prompt.md"), "{{BRANCH}}", branch))
			return strings.Replace(body, "{{GUIDANCE}}", guidance(e.Args, "PR"), 1)
		},
	}
}

func explainUsage() Skill {
	return Skill{
		Name:            "explain-usage",
		Gate:            GateCowork,
		MenuDescription: "See where this session’s tokens went, in plain words",
		Description:     "Explain where this session's tokens went, with one simple chart in plain language. Use when: explain usage, explain my usage, where did my tokens go, token usage breakdown, what used the most tokens.",
		Prompt: func(e Env) string {
			return withRequest(strings.TrimRight(text("explain-usage/prompt.md"), "\n"), strings.TrimSpace(e.Args))
		},
	}
}

func setupClaude() Skill {
	return Skill{
		Name:            "setup-claude",
		Gate:            GateCowork,
		Aliases:         []string{"setup-cowork"},
		MenuDescription: "Guided setup — pick a role, install a plugin, try a skill, connect tools",
		Description:     setupClaudeDescription,
		Prompt: func(e Env) string {
			return withRequest(strings.TrimLeft(text("setup-claude/prompt.md"), " \t\r\n"), strings.TrimSpace(e.Args))
		},
	}
}

const setupClaudeDescription = "Guided setup — pick a role, install a matching plugin, try a skill, connect tools. Use when: set up claude, setup claude, set up cowork, setup cowork, get started with claude, claude onboarding."

// evalBuilder is /eval-builder. Its description and menu text are
// Claude Code 2.1.337's (the code-review eval only: sxh has no Claude
// Approvals classifiers, which 2.1.346 adds to both); the prompt is
// 2.1.346's SKILL.md. Claude Code's "## Which `claude` to run" section,
// added when the session's program is not the `claude` on the PATH, is
// not added.
func evalBuilder() Skill {
	return Skill{
		Name:            "eval-builder",
		Gate:            GateEvalBuilder,
		MenuDescription: "Test code review on this repo's past bugs, and tune REVIEW.md",
		Description:     "Test code review on this repo's own past bugs. Builds an eval set from incidents, reverts, and fix PRs. Runs /code-review on it, explains what was missed, and tunes REVIEW.md. Use when the user asks how well code review works on their code, or asks about a code review eval set, run, or result.",
		ArgumentHint:    "[question about the eval]",
		// Claude Code's isNameClosedToRepositories: a project skill
		// cannot take the name while the skill is on.
		ClosedToRepositories: true,
		Prompt: func(e Env) string {
			return withRequest(strings.TrimRight(text("eval-builder/prompt.md"), "\n"), strings.TrimSpace(e.Args))
		},
	}
}
