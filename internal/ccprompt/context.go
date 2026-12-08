package ccprompt

import (
	"strings"
)

// Reminder wraps text as a <system-reminder> block.
func Reminder(text string) string {
	return "<system-reminder>\n" + text + "\n</system-reminder>"
}

// Instruction file kinds, as Claude Code labels them (bundle Yi).
const (
	InstructionsProject = "Project"
	InstructionsLocal   = "Local"
	InstructionsUser    = "User"
	InstructionsManaged = "Managed"
	InstructionsAutoMem = "AutoMem"
)

// InstructionFile is one file of the instructions block.
type InstructionFile struct {
	Path    string
	Kind    string // Instructions*; "" = no label (an on-demand file)
	Content string
}

// instructionsPreamble opens the block (bundle MHi).
const instructionsPreamble = "Codebase and user instructions are shown below. Be sure to adhere to these instructions. IMPORTANT: These instructions OVERRIDE any default behavior and you MUST follow them exactly as written."

// instructionLabel is the label after a file's path (bundle Yi).
func instructionLabel(kind string) string {
	switch kind {
	case InstructionsProject:
		return " (project instructions, checked into the codebase)"
	case InstructionsLocal:
		return " (user's private project instructions, not checked in)"
	case InstructionsAutoMem:
		return " (user's auto-memory, persists across conversations)"
	case InstructionsManaged:
		return " (organization-managed policy instructions)"
	case InstructionsUser:
		return " (user's private global instructions for all projects)"
	}
	return ""
}

// Instructions is Claude Code's claudeMd user context (bundle V0t): the
// preamble, then every file under "Contents of <path> (<label>):". ""
// when there is no file.
func Instructions(files []InstructionFile) string {
	var parts []string
	for _, f := range files {
		parts = append(parts, "Contents of "+f.Path+instructionLabel(f.Kind)+":\n\n"+strings.TrimSpace(f.Content))
	}
	if len(parts) == 0 {
		return ""
	}
	return instructionsPreamble + "\n\n" + strings.Join(parts, "\n\n")
}

// GitStatus is what Claude Code reads of the repository when the
// conversation starts (bundle f2r).
type GitStatus struct {
	Branch, MainBranch, User string
	// Status is `git status --short` ("" = clean); Commits the last
	// five, one line each.
	Status, Commits string
	// ShellTool names the tool to run git with in the truncation note.
	ShellTool string
}

// gitStatusMax is the status length Claude Code keeps (bundle jqr).
const gitStatusMax = 2000

// Text is the gitStatus section's body.
func (g GitStatus) Text() string {
	status := g.Status
	if len(status) > gitStatusMax {
		tool := g.ShellTool
		if tool == "" {
			tool = "Bash"
		}
		status = status[:gitStatusMax] + "\n... (truncated because it exceeds 2k characters. If you need more information, run \"git status\" using " + tool + ")"
	}
	if status == "" {
		status = "(clean)"
	}
	parts := []string{
		"This is the git status at the start of the conversation. Note that this status is a snapshot in time, and will not update during the conversation.",
		"Current branch: " + g.Branch,
		"Main branch (you will usually use this for PRs): " + g.MainBranch,
	}
	if g.User != "" {
		parts = append(parts, "Git user: "+g.User)
	}
	parts = append(parts, "Status:\n"+status, "Recent commits:\n"+g.Commits)
	return strings.Join(parts, "\n\n")
}

// SessionContext is Claude Code's session context (bundle tJt) with the
// git status as its one section: "" without one.
func SessionContext(gitStatus string) string {
	if gitStatus == "" {
		return ""
	}
	return "As you answer the user's questions, you can use the following context:\n# gitStatus\n" + gitStatus +
		"\n\n" + Product + " attached this context automatically; it isn't part of the user's message. It describes the user's own account and workspace, so they don't need it reported back."
}

// Attribution is the attribution reminder (bundle gJt): commit and pr
// are the lines to end commits and pull requests with ("" = none).
func Attribution(commit, pr string) string {
	var lines []string
	if commit != "" {
		lines = append(lines, "- End git commit messages with:\n"+commit)
	}
	if pr != "" {
		lines = append(lines, "- End pull request descriptions with:\n"+pr)
	}
	const replaces = "this replaces " + Product + "'s own earlier attribution guidance, such as a previous copy of this reminder"
	if len(lines) == 0 {
		return "From here on, do not add attribution lines to git commit messages or pull request descriptions (" + replaces + ", and applies even if a CLAUDE.md or memory rule asks for attribution lines)."
	}
	return "Attribution for git commits and pull requests you create from here on (" + replaces +
		"; the user's own instructions about these lines, such as a CLAUDE.md or memory rule, take precedence over this reminder, but do not add attribution lines this reminder leaves out):\n" +
		strings.Join(lines, "\n")
}

// ProductURL is the product's page in the pull request line.
const ProductURL = "https://github.com/sxh-io/sxh"

// DefaultAttribution returns Claude Code's default lines (bundle Tps):
// the commit trailer names the model ("Claude Opus 5.5") when it is a
// known Claude model, else the product.
func DefaultAttribution(modelName string) (commit, pr string) {
	if modelName == "" {
		modelName = Product
	}
	return "Co-Authored-By: " + modelName + " <noreply@anthropic.com>", "🤖 Generated with [" + Product + "](" + ProductURL + ")"
}
