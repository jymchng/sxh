package application

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Command turns (feature command_invocation). The user ran a custom
// command, a skill or an MCP prompt as "/name args": the client renders
// it (commands.render {invocation: true}) and submits the turn with
// turn.submit {input: "/name args", command: {name, args, prompt}}.
//
// As in Claude Code 2.1.337 (docs/cc-parity/skill-invocation.md) the
// conversation keeps the command line, not the prompt: the turn's
// user_message item is {text: "/name args", slash_command: {name,
// args}} and
// the prompt follows as a context item {text, source: "command"}, which
// clients do not show. The model gets one user message of two text
// blocks, the command tags and the prompt (agent.CommandText,
// agent.HistoryToMessagesWith).
//
// A queued command turn waits for the running turn to end: it is never
// delivered mid-turn, and when it starts no queued prompt joins it
// (Claude Code runs a queued slash command alone).

// Limits of a command turn.
const (
	maxCommandName   = 256
	maxCommandArgs   = 64 << 10
	maxCommandPrompt = 4 << 20
	maxCommandRules  = 64
	maxCommandRule   = 1024
)

// CommandInvocation is the command of a turn submission.
type CommandInvocation struct {
	// Name is the command name, with or without the leading "/".
	Name string
	// Args is the argument string as typed.
	Args string
	// Prompt is the command's expanded prompt, sent to the model after
	// the command tags and hidden from the transcript.
	Prompt string
	// AllowedTools are the command's allowedTools rules in the settings
	// syntax ("Read(~/**)"): calls they match are allowed while the
	// turn runs, in its subagents too (Claude Code 2.1.337's command
	// permissions).
	AllowedTools []string
	// Notice is shown under the command line and never sent to the
	// model (commands.render's notice).
	Notice string
}

// commandMeta validates c and returns the turn metadata of its turn.
func commandMeta(c *CommandInvocation) (map[string]string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
	switch {
	case name == "":
		return nil, invalidParams("command.name is required")
	case len(name) > maxCommandName:
		return nil, invalidParams("command.name exceeds %d bytes", maxCommandName)
	case strings.IndexFunc(name, unicode.IsSpace) >= 0 || strings.ContainsAny(name, "<>"):
		return nil, invalidParams("command.name must be a command name without spaces or angle brackets")
	case len(c.Args) > maxCommandArgs:
		return nil, invalidParams("command.args exceeds %d bytes", maxCommandArgs)
	case strings.TrimSpace(c.Prompt) == "":
		return nil, invalidParams("command.prompt is required")
	case len(c.Prompt) > maxCommandPrompt:
		return nil, invalidParams("command.prompt exceeds %d bytes", maxCommandPrompt)
	case len(c.Notice) > maxCommandArgs:
		return nil, invalidParams("command.notice exceeds %d bytes", maxCommandArgs)
	}
	if len(c.AllowedTools) > maxCommandRules {
		return nil, invalidParams("command.allowed_tools has more than %d rules", maxCommandRules)
	}
	var rules []string
	for _, r := range c.AllowedTools {
		r = strings.TrimSpace(r)
		switch {
		case r == "":
			return nil, invalidParams("command.allowed_tools has an empty rule")
		case len(r) > maxCommandRule || strings.ContainsAny(r, "\r\n"):
			return nil, invalidParams("command.allowed_tools rule %q is not one line of at most %d bytes", r, maxCommandRule)
		}
		if _, err := permissions.ParseRule(r, permissions.Allow, permissions.RuleContext{WorkspaceRoot: "/", Home: "/"}); err != nil {
			return nil, invalidParams("command.allowed_tools: %v", err)
		}
		rules = append(rules, r)
	}
	meta := map[string]string{turn.MetaCommandName: name, turn.MetaCommandPrompt: c.Prompt}
	if len(rules) > 0 {
		meta[turn.MetaCommandAllowedTools] = strings.Join(rules, "\n")
	}
	if args := strings.TrimSpace(c.Args); args != "" {
		meta[turn.MetaCommandArgs] = args
	}
	if n := strings.TrimSpace(c.Notice); n != "" {
		meta[turn.MetaCommandNotice] = n
	}
	return meta, nil
}

// isCommandTurn reports whether a turn runs a command.
func isCommandTurn(t *turn.Turn) bool {
	_, _, ok := t.Command()
	return ok
}

// commandItemsFor builds the items a starting command turn contributes:
// the user_message with the command line and the context item with the
// command's prompt. The prompt leaves the turn's metadata: from here on
// the context item holds it.
func commandItemsFor(tr *turn.Turn) (user, prompt *conversation.Item, err error) {
	name, args, _ := tr.Command()
	text := tr.Input
	if strings.TrimSpace(text) == "" {
		text = agent.CommandLine(name, args)
	}
	content := map[string]any{"text": text, "slash_command": agent.CommandRef{Name: name, Args: args}}
	if n := tr.Metadata[turn.MetaCommandNotice]; n != "" {
		content["notice"] = n
	}
	if images := takeInputImages(tr); len(images) > 0 {
		content["images"] = images
	}
	raw, _ := json.Marshal(content)
	if user, err = conversation.New(tr.SessionID, tr.ID, conversation.UserMessage, raw); err != nil {
		return nil, nil, err
	}
	if body := tr.Metadata[turn.MetaCommandPrompt]; body != "" {
		if prompt, err = conversation.NewContext(tr.SessionID, tr.ID, body, agent.ContextSourceCommand); err != nil {
			return nil, nil, err
		}
	}
	delete(tr.Metadata, turn.MetaCommandPrompt)
	return user, prompt, nil
}
