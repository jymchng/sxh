package plugineval

import (
	"fmt"
	"os"
	"path/filepath"
)

// WriteTemplate writes a blank case: prompt.md and graders/criteria.md.
func WriteTemplate(dir, name string) error {
	if err := os.MkdirAll(filepath.Join(dir, "graders"), 0o755); err != nil {
		return err
	}
	prompt := fmt.Sprintf(`---
name: %s
description: What this case checks (for people; the model never sees it)
max_turns: %d
allowed_tools: [Read, Glob, Grep, Skill]
---

Write here the user prompt to test, as a user of the plugin would type it.
`, name, DefaultMaxTurns)
	criteria := `---
type: llm
---

Describe what a good answer does. A judge model votes PASS or FAIL on this
rubric three times; the grader passes on two PASS votes.
`
	if err := os.WriteFile(filepath.Join(dir, "prompt.md"), []byte(prompt), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "graders", "criteria.md"), []byte(criteria), 0o644)
}

// InterviewPrompt is the first prompt of the authoring interview: the
// model asks the user about the plugin, proposes cases and graders,
// tries them and writes the files under evalDir.
func InterviewPrompt(evalDir string) string {
	return fmt.Sprintf(`Help me write an eval suite for the plugin in this folder, for `+"`sxh plugin eval`"+`.

1. Read the plugin (.claude-plugin/plugin.json, its skills, commands, agents, hooks and MCP servers) and ask me, one question at a time, what it is for, which prompts a user would send it, and what a good result looks like.
2. Propose a few cases and their graders, and wait for my answer.
3. Write each case under %[1]s/<case>/: prompt.md (frontmatter: name, description, tags, runs, max_turns, timeout_seconds, allowed_tools, disallowed_tools, append_system_prompt, env with EVAL_* keys only; the body is the prompt) and graders/<name>.md (frontmatter: type — regex, tool_used, tool_order, file_exists, llm or baseline — with its options and an optional weight and arm; the body is the pattern of a regex grader or the rubric of an llm grader). Use case.yaml (schema_version: "1.1", name, context.scaffold_script, context.add_dirs) only for fixtures. Mocks of MCP tools go in %[1]s/mocks/<server>/<tool>.md.
4. Ask me before trying them, then run `+"`sxh plugin eval --runs 1`"+` and fix what fails for reasons of the suite, not of the plugin.`, evalDir)
}
