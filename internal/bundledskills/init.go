package bundledskills

import (
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/instructions"
)

// InitName is the name of the /init skill.
const InitName = "init"

// initSkill is Claude Code 2.1.339's /init: a prompt command the model may
// invoke too, listed in the skills section as "init: Initialize a new
// CLAUDE.md file with codebase documentation". sxh writes AGENTS.md
// (owner decision, docs/differences-from-cc.md), so the description and
// the prompt name that file; the prompt is instructions.InitPrompt, the
// one sxh-daemon also serves for instructions.init_prompt. As in Claude
// Code the prompt does not change with the arguments.
//
// With CLAUDE_CODE_NEW_INIT (SXH_NEW_INIT) set to a true value it is
// Claude Code's interactive variant, "Initialize new CLAUDE.md file(s)
// and optional skills/hooks with codebase documentation": its prompt
// (captured from Claude Code 2.1.339, 2026-12-10) asks what to set up,
// explores, proposes and writes AGENTS.md, CLAUDE.local.md, skills and
// hooks (skills/init/prompt.md, with sxh's names).
func initSkill() Skill {
	if newInit() {
		return Skill{
			Name:            InitName,
			MenuDescription: "Initialize new AGENTS.md file(s) and optional skills/hooks with codebase documentation",
			Description:     "Initialize new AGENTS.md file(s) and optional skills/hooks with codebase documentation",
			Prompt:          func(Env) string { return text("init/prompt.md") },
		}
	}
	return Skill{
		Name:            InitName,
		MenuDescription: "Initialize a new AGENTS.md file with codebase documentation",
		Description:     "Initialize a new AGENTS.md file with codebase documentation",
		Prompt: func(Env) string {
			p, _ := instructions.InitPrompt("", nil)
			return p
		},
	}
}

// newInit reports CLAUDE_CODE_NEW_INIT (SXH_NEW_INIT) as Claude Code
// reads its boolean variables: 1, true, yes or on.
func newInit() bool {
	switch strings.ToLower(strings.TrimSpace(envx.Get("SXH_NEW_INIT"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
