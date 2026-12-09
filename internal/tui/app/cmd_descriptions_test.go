package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// ccCommands are Claude Code 2.1.337's "/" menu rows for the built-in
// commands sxh has (third-party shape, live capture 2026-12-08):
// description, argument hint, aliases. Substitutions: "Claude" (the
// assistant) → "the model", "Claude sessions" → "sxh sessions", "Claude
// Code plugins" → "sxh plugins", CLAUDE.md → AGENTS.md for /init.
var ccCommands = map[string][3]string{
	"add-dir":        {"Add a working directory", "<path>", ""},
	"background":     {"Send this session to the background and free the terminal", "[prompt]", "bg"},
	"branch":         {"Create a branch of the current conversation at this point", "[name]", ""},
	"btw":            {"Ask a side question without interrupting the model", "[question]", ""},
	"cd":             {"Move this session to a new working directory", "<path>", ""},
	"clear":          {"Start a new session with empty context; loops carry over, and the old one stays in /resume", "[name]", "reset new"},
	"color":          {"Set the prompt bar color for this session", "[red|blue|green|yellow|purple|orange|pink|cyan|default]", ""},
	"compact":        {"Free up context by summarizing the conversation so far", "<optional custom summarization instructions>", ""},
	"config":         {"Open settings", "[key=value]", "settings"},
	"context":        {"Show what fills the context", "[all]", ""},
	"copy":           {"Copy the last response to clipboard (/copy 2 for the one before)", "", ""},
	"diff":           {"Toggle the diff panel showing uncommitted changes", "", ""},
	"effort":         {"Set the model's effort level", "[low|medium|high|xhigh|max|auto]", ""},
	"exit":           {"Exit the CLI", "", "quit"},
	"export":         {"Export this session to a file or clipboard", "[filename]", ""},
	"focus":          {"Toggle focus view: just your prompt, summary, and response", "", ""},
	"fork":           {"Copy this conversation into a new background session and keep working here", "[prompt]", ""},
	"goal":           {"Set a goal the model checks before stopping", "[<condition> | clear]", ""},
	"help":           {"Show help and available commands", "[command]", ""},
	"hooks":          {"View hook configurations for tool events", "", ""},
	"init":           {"Initialize a new AGENTS.md file with codebase documentation", "", ""},
	"keybindings":    {"Open your keyboard shortcuts file", "", ""},
	"list-agents":    {"List subagents, teammates, and other sxh sessions you can message", "", "peers"},
	"mcp":            {"Manage MCP servers", "[reconnect|enable|disable (<server>|all)]", ""},
	"memory":         {"Edit AGENTS.md files and memory settings", "", ""},
	"model":          {"Switch model (currently gpt-6-luna)", "[model]", ""},
	"output-style":   {"List output styles or switch to one", "[style]", ""},
	"permissions":    {"Manage allow and deny tool permission rules", "", "allowed-tools"},
	"plan":           {"Turn on plan mode or view the plan", "[open|<description>]", ""},
	"plugin":         {"Manage sxh plugins", "", "plugins marketplace"},
	"release-notes":  {"View release notes", "", ""},
	"reload-plugins": {"Activate pending plugin changes in the current session", "[--force]", ""},
	"reload-skills":  {"Pick up skills added or changed on disk during this session", "", ""},
	"rename":         {"Rename the current conversation", "[name]", "name"},
	"resume":         {"Resume a previous session", "[session ID or search term]", "continue"},
	"rewind":         {"Restore earlier code, conversation, or both", "", "checkpoint undo"},
	"skills":         {"List available skills", "", ""},
	"status":         {"Show version, account, model, MCP servers, and setup warnings", "", ""},
	"statusline":     {"Set up the status line", "", ""},
	"tasks":          {"View and manage this session's background work", "", "bashes"},
	"theme":          {"Change the theme", "", ""},
	"usage":          {"Show session cost, plan usage, and activity stats", "", "cost stats"},
}

func TestCommandDescriptionsCC(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	state.SetModelCatalog(f.m.s, []state.ModelInfo{{Provider: "gw", Model: "gpt-6-luna"}}, "gw", "gpt-6-luna")
	got := map[string]commands.Entry{}
	for _, e := range f.m.commandEntries() {
		got[e.Name] = e
	}
	for name, want := range ccCommands {
		e, ok := got[name]
		if !ok {
			t.Errorf("/%s missing", name)
			continue
		}
		if e.Description != want[0] {
			t.Errorf("/%s description %q, want %q", name, e.Description, want[0])
		}
		if e.ArgHint != want[1] {
			t.Errorf("/%s hint %q, want %q", name, e.ArgHint, want[1])
		}
		if a := strings.Join(e.Aliases, " "); a != want[2] {
			t.Errorf("/%s aliases %q, want %q", name, a, want[2])
		}
	}
	for _, n := range []string{"init", "statusline"} {
		if !got[n].Prompt {
			t.Errorf("/%s is a prompt command in Claude Code", n)
		}
	}
	// The menu lists them in Claude Code's command table order.
	es := f.m.commandEntries()
	commands.MenuOrder(es)
	i := slices.IndexFunc(es, func(e commands.Entry) bool { return e.Name == "add-dir" })
	j := slices.IndexFunc(es, func(e commands.Entry) bool { return e.Name == "clear" })
	if i < 0 || j < 0 || i > j {
		t.Fatalf("order add-dir %d clear %d", i, j)
	}
}
