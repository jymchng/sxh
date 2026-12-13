package linear

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Lines of slash commands in linear mode (OWN-048, cmd/sxh/linear_cmds.go).

// Notice prints a line of this client only: Claude Code's notice rows
// ("Unknown command: /foo").
func (p *Printer) Notice(text string) { p.line("notice:", text) }

// Output prints what a command answered without recording it in the
// conversation (a list, a report): the first line labelled, the rest
// indented.
func (p *Printer) Output(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	p.block("output:", text)
}

// Error prints a command's failure.
func (p *Printer) Error(text string) { p.line("error:", text) }

// localCommand is the content of a local_command item: a slash command
// that ran in a client and its output, kept in the conversation
// (session.record_local_command).
type localCommand struct {
	Command string  `json:"command"`
	Args    string  `json:"args"`
	Stdout  *string `json:"stdout"`
	Stderr  *string `json:"stderr"`
	Notice  string  `json:"notice"`
}

// localCommandItem prints a recorded command: the line as typed, then
// its output (Claude Code's "❯ /export notes" "⎿ Conversation exported
// to …").
func (p *Printer) localCommandItem(it *state.Item) {
	var c localCommand
	if json.Unmarshal(it.Content, &c) != nil || c.Command == "" {
		return
	}
	p.line("you:", strings.TrimSpace("/"+c.Command+" "+c.Args))
	if c.Notice != "" {
		p.block("notice:", c.Notice)
	}
	switch {
	case c.Stderr != nil && strings.TrimSpace(*c.Stderr) != "":
		p.block("error:", *c.Stderr)
	case c.Stdout != nil && strings.TrimSpace(*c.Stdout) != "":
		p.block("output:", *c.Stdout)
	}
}

// CommandRow is one command of the "/" list.
type CommandRow struct {
	Name, Args, Description string
	// Note says how the command works in linear mode when it differs
	// ("not available in linear mode").
	Note string
}

// Commands prints the "/" list (and /help) as plain text: one command
// per line, its arguments and what it does.
func (p *Printer) Commands(title string, groups [][]CommandRow, heads []string) {
	p.line("commands:", title)
	for i, g := range groups {
		if len(g) == 0 {
			continue
		}
		if i < len(heads) && heads[i] != "" {
			p.line("", heads[i])
		}
		for _, r := range g {
			s := "/" + r.Name
			if r.Args != "" {
				s += " " + r.Args
			}
			if r.Description != "" {
				s += " - " + firstLine(r.Description)
			}
			if r.Note != "" {
				s += " (" + r.Note + ")"
			}
			p.line("", "  "+s)
		}
	}
}

// Clipboard puts text on the clipboard through the terminal (OSC 52), as
// the terminal UI does; into a pipe or a file nothing is written.
func (p *Printer) Clipboard(text string) {
	if text == "" || !isTerminal(p.w) {
		return
	}
	fmt.Fprint(p.w, "\x1b]52;c;"+base64.StdEncoding.EncodeToString([]byte(text))+"\a")
}
