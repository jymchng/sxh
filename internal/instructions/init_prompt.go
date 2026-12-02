package instructions

import (
	"path/filepath"
	"strings"
)

// InitPrompt returns the "/init" prompt: a turn input asking the model to
// inspect the repository and write (or improve) the project instruction
// file. existing lists the instruction files already present (absolute
// paths); the target is AGENTS.md or CLAUDE.md in the workspace root when
// one exists, else a new AGENTS.md.
func InitPrompt(workspaceRoot string, existing []string) (prompt, target string) {
	target = "AGENTS.md"
	var present []string
	for _, p := range existing {
		rel, err := filepath.Rel(workspaceRoot, p)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		present = append(present, filepath.ToSlash(rel))
	}
	exists := false
	for _, rel := range present {
		if rel == "AGENTS.md" || rel == "CLAUDE.md" {
			target, exists = rel, true
			break
		}
	}
	var b strings.Builder
	b.WriteString("Please analyze this codebase and ")
	if exists {
		b.WriteString("improve the existing instruction file `" + target + "`")
	} else {
		b.WriteString("create an `" + target + "` file")
	}
	b.WriteString(", which is given to future coding-agent sessions working in this repository.\n\n")
	b.WriteString("What to add:\n")
	b.WriteString("1. Commands that are commonly used here: how to build, lint and run the tests, including how to run a single test.\n")
	b.WriteString("2. The high-level architecture and structure, so that a future session becomes productive quickly. Focus on the big picture that takes reading several files to understand.\n")
	b.WriteString("3. Conventions that are not obvious from the code: naming, error handling, commit and review rules, things that must not be done.\n\n")
	b.WriteString("Usage notes:\n")
	if len(present) > 0 {
		b.WriteString("- Instruction files already exist (" + strings.Join(present, ", ") + "). Read them first. Suggest improvements as edits; do not overwrite content that is still correct.\n")
	}
	b.WriteString("- If a README, a CONTRIBUTING file or editor rule files (.cursor/rules, .cursorrules, .github/copilot-instructions.md) exist, read them and carry over the important parts.\n")
	b.WriteString("- Verify commands against the repository (Makefile, package manifests, CI configuration) instead of guessing them.\n")
	b.WriteString("- Do not repeat yourself and do not include generic development practices or obvious instructions such as \"write tests\" or \"provide helpful error messages\".\n")
	b.WriteString("- Do not list every file or component that can be discovered easily, and do not invent sections such as \"Tips\" or \"Support\" unless the repository's own files contain them.\n")
	b.WriteString("- Keep it concise: the file is loaded into the context of every session.\n")
	b.WriteString("- Start the file with a level-one heading naming the project, followed by one sentence saying that the file guides coding agents working in this repository.\n")
	return b.String(), target
}
