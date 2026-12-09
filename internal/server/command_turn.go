package server

import (
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// FeatureCommandInvocation advertises command turns: turn.submit
// {command: {name, args, prompt}} keeps "/name args" in the conversation
// and sends the command's prompt to the model after Claude Code's command
// tags, and commands.render {invocation: true} renders that prompt
// (docs/protocol/extensions.md "Running a command").
const FeatureCommandInvocation = "command_invocation"

// FeaturePromptClient advertises the client mark of prompts: the
// user_message of a turn.submit carries "client", the client id of the
// connection that sent it.
const FeaturePromptClient = "prompt_client"

// FeatureCommandAllowedTools advertises turn.submit {command:
// {allowed_tools}}: the command's allowedTools rules allow matching calls
// while its turn runs, in its subagents too (docs/protocol/extensions.md).
const FeatureCommandAllowedTools = "command_allowed_tools"

// FeatureBundledSkills advertises the bundled skills (/code-review,
// /simplify, /loop, ...), their aliases, menu lines and notices, and the
// ReportFindings tool (docs/protocol/extensions.md).
const FeatureBundledSkills = "bundled_skills"

func init() {
	RegisterFeatures(FeatureCommandInvocation, FeatureCommandAllowedTools, FeatureBundledSkills, FeaturePromptClient)
}

// commandParam is turn.submit's command.
type commandParam struct {
	Name   string `json:"name"`
	Args   string `json:"args"`
	Prompt string `json:"prompt"`
	// AllowedTools: rules in the settings syntax (feature
	// command_allowed_tools).
	AllowedTools []string `json:"allowed_tools"`
	Notice       string   `json:"notice"`
	// Stacked: the commands that followed this one at the start of the
	// message (feature command_stack).
	Stacked []application.StackedCommand `json:"stacked"`
}

// line is the command line used as the turn's input when the client
// sent none.
func (c *commandParam) line() string {
	return agent.CommandLine(strings.TrimPrefix(strings.TrimSpace(c.Name), "/"), c.Args)
}

func (c *commandParam) invocation() *application.CommandInvocation {
	if c == nil {
		return nil
	}
	return &application.CommandInvocation{Name: c.Name, Args: c.Args, Prompt: c.Prompt, AllowedTools: c.AllowedTools, Notice: c.Notice, Stacked: c.Stacked}
}
