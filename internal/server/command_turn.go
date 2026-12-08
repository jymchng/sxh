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

// FeatureBundledSkills advertises the bundled /code-review and
// /simplify skills, their aliases, menu lines and notices, and the
// ReportFindings tool (docs/protocol/extensions.md).
const FeatureBundledSkills = "bundled_skills"

func init() { RegisterFeatures(FeatureCommandInvocation, FeatureBundledSkills) }

// commandParam is turn.submit's command.
type commandParam struct {
	Name   string `json:"name"`
	Args   string `json:"args"`
	Prompt string `json:"prompt"`
	Notice string `json:"notice"`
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
	return &application.CommandInvocation{Name: c.Name, Args: c.Args, Prompt: c.Prompt, Notice: c.Notice}
}
