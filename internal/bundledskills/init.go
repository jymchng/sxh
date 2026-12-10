package bundledskills

import "github.com/sxh-io/sxh/internal/instructions"

// InitName is the name of the /init skill.
const InitName = "init"

// initSkill is Claude Code 2.1.339's /init: a prompt command the model may
// invoke too, listed in the skills section as "init: Initialize a new
// CLAUDE.md file with codebase documentation" (the CLAUDE_CODE_NEW_INIT
// variant, "Initialize new CLAUDE.md file(s) and optional skills/hooks
// with codebase documentation", is off by default). sxh writes AGENTS.md
// (owner decision, docs/differences-from-cc.md), so the description and
// the prompt name that file; the prompt is instructions.InitPrompt, the
// one sxh-daemon also serves for instructions.init_prompt. As in Claude
// Code the prompt does not change with the arguments.
func initSkill() Skill {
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
