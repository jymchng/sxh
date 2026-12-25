package application

import (
	"context"
	"encoding/json"
	"slices"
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
// A queued command turn waits for the running turn to end, and when it
// starts no queued prompt joins it (Claude Code runs a queued slash
// command alone). One submitted with delivery "mid_turn" is the
// exception: a custom command or skill sent now (Ctrl+X Ctrl+S; feature
// send_now_held). Claude Code 2.1.341 delivers such a command into the
// running turn at its next tool round, as the command line and its
// prompt (midturn.go, foldedCommand).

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
	// Stacked are the commands that followed the first one at the start
	// of the message ("/a /b text", feature command_stack): each one's
	// command tags and prompt follow the first command's in the model's
	// message. Args is then the trailing text, which every command got;
	// the turn's input keeps the line as typed.
	Stacked []StackedCommand
}

// StackedCommand is one more command of a command turn.
type StackedCommand struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
}

// CommandTrustFunc returns the allowed-tools rules that the commands
// and skills named names (the turn's command and those stacked after
// it) keep under the managed setting allowManagedPermissionRulesOnly in
// a session: the rules of the ones the daemon knows by that name and
// that come from the managed folder, sxh itself (bundled and built-in
// commands) or a managed or official plugin (Claude Code 2.1.337
// frontmatterToolGrantWithheldReason). It answers the same whether the
// setting is on or not.
type CommandTrustFunc func(ctx context.Context, sessionID string, names []string) []string

// CommandHeldFunc returns the allowed-tools rules that the commands and
// skills named names may not bring into a session's command turn
// whatever the setting above: under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG
// those that only the person's own commands and skills of these names
// declare. The turn does not get them, also when a client sends them.
type CommandHeldFunc func(ctx context.Context, sessionID string, names []string) []string

// SetCommandHeld installs the source of those rules.
func (s *Services) SetCommandHeld(f CommandHeldFunc) {
	s.describerMu.Lock()
	s.commandHeld = f
	s.describerMu.Unlock()
}

// commandNames are the names of a command turn's commands.
func commandNames(c *CommandInvocation) []string {
	names := []string{strings.TrimPrefix(strings.TrimSpace(c.Name), "/")}
	for _, sc := range c.Stacked {
		names = append(names, strings.TrimPrefix(strings.TrimSpace(sc.Name), "/"))
	}
	return names
}

// withoutHeldTools takes the rules a command turn may not have
// (CommandHeldFunc) out of its allowed_tools lines.
func (s *Services) withoutHeldTools(ctx context.Context, sessionID string, c *CommandInvocation, rules string) string {
	if c == nil || rules == "" {
		return rules
	}
	s.describerMu.Lock()
	f := s.commandHeld
	s.describerMu.Unlock()
	if f == nil {
		return rules
	}
	held := f(ctx, sessionID, commandNames(c))
	if len(held) == 0 {
		return rules
	}
	var out []string
	for _, r := range strings.Split(rules, "\n") {
		if !slices.Contains(held, r) {
			out = append(out, r)
		}
	}
	return strings.Join(out, "\n")
}

// SetCommandTrust installs the source of those rules. Without one no
// command's rules hold under the setting.
func (s *Services) SetCommandTrust(f CommandTrustFunc) {
	s.describerMu.Lock()
	s.commandTrust = f
	s.describerMu.Unlock()
}

// trustedCommandTools returns those of a command turn's allowed_tools
// (the lines of rules) that the daemon found in the allowed-tools of a
// trusted command of that name: turn.MetaCommandTrustedTools. The
// client names the rules of a command turn, so a rule holds under the
// setting only when the daemon finds it itself.
func (s *Services) trustedCommandTools(ctx context.Context, sessionID string, c *CommandInvocation, rules string) []string {
	if c == nil || rules == "" {
		return nil
	}
	s.describerMu.Lock()
	f := s.commandTrust
	s.describerMu.Unlock()
	if f == nil {
		return nil
	}
	known := f(ctx, sessionID, commandNames(c))
	if len(known) == 0 {
		return nil
	}
	var out []string
	for _, r := range strings.Split(rules, "\n") {
		if slices.Contains(known, r) && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// maxCommandStack is Claude Code's limit of stacked commands.
const maxCommandStack = 5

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
	if len(c.Stacked) > maxCommandStack {
		return nil, invalidParams("command.stacked has more than %d commands", maxCommandStack)
	}
	if len(c.Stacked) > 0 {
		stacked, total := make([]StackedCommand, 0, len(c.Stacked)), len(c.Prompt)
		for _, sc := range c.Stacked {
			n := strings.TrimPrefix(strings.TrimSpace(sc.Name), "/")
			total += len(sc.Prompt)
			switch {
			case n == "" || len(n) > maxCommandName || strings.IndexFunc(n, unicode.IsSpace) >= 0 || strings.ContainsAny(n, "<>"):
				return nil, invalidParams("command.stacked: name must be a command name without spaces or angle brackets")
			case strings.TrimSpace(sc.Prompt) == "":
				return nil, invalidParams("command.stacked: /%s has no prompt", n)
			case total > maxCommandPrompt:
				return nil, invalidParams("command.stacked: the prompts exceed %d bytes", maxCommandPrompt)
			}
			stacked = append(stacked, StackedCommand{Name: n, Prompt: sc.Prompt})
		}
		raw, _ := json.Marshal(stacked)
		meta[turn.MetaCommandStacked] = string(raw)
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
func commandItemsFor(tr *turn.Turn) (user, prompt *conversation.Item, more []*conversation.Item, err error) {
	return commandItemsIn(tr, tr.ID, nil)
}

// commandItemsIn builds the items of command turn tr as items of turn
// turnID (tr's own, or the running turn that takes it mid-turn), with
// extra fields in the user_message content.
func commandItemsIn(tr *turn.Turn, turnID string, extra map[string]any) (user, prompt *conversation.Item, more []*conversation.Item, err error) {
	name, args, _ := tr.Command()
	text := tr.Input
	if strings.TrimSpace(text) == "" {
		text = agent.CommandLine(name, args)
	}
	content := map[string]any{"text": text, "slash_command": agent.CommandRef{Name: name, Args: args}}
	for k, v := range extra {
		content[k] = v
	}
	if by := tr.Metadata[MetaSubmittedBy]; by != "" {
		content["client"] = by
	}
	if n := tr.Metadata[turn.MetaCommandNotice]; n != "" {
		content["notice"] = n
	}
	if images := takeInputImages(tr); len(images) > 0 {
		content["images"] = images
	}
	raw, _ := json.Marshal(content)
	if user, err = conversation.New(tr.SessionID, turnID, conversation.UserMessage, raw); err != nil {
		return nil, nil, nil, err
	}
	if body := tr.Metadata[turn.MetaCommandPrompt]; body != "" {
		if prompt, err = conversation.NewContext(tr.SessionID, turnID, body, agent.ContextSourceCommand); err != nil {
			return nil, nil, nil, err
		}
	}
	// The stacked commands: each one's command tags, then its prompt
	// (Claude Code's stackedExpansion messages, same arguments).
	var stacked []StackedCommand
	if s := tr.Metadata[turn.MetaCommandStacked]; s != "" {
		_ = json.Unmarshal([]byte(s), &stacked)
	}
	for _, sc := range stacked {
		tags, err := conversation.NewContext(tr.SessionID, turnID, agent.CommandText(sc.Name, args), agent.ContextSourceCommandStacked)
		if err != nil {
			return nil, nil, nil, err
		}
		body, err := conversation.NewContext(tr.SessionID, turnID, sc.Prompt, agent.ContextSourceCommand)
		if err != nil {
			return nil, nil, nil, err
		}
		more = append(more, tags, body)
	}
	delete(tr.Metadata, turn.MetaCommandPrompt)
	delete(tr.Metadata, turn.MetaCommandStacked)
	return user, prompt, more, nil
}
