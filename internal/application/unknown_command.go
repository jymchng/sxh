package application

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/builtincmds"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
)

// The unknown slash command note (feature unknown_command). Claude Code
// 2.1.351 in print mode sends a prompt that starts with a slash command
// it has no command for ("/no-such-command") to the model with a
// <system-reminder> before it (live probe 2026-12-18, parity
// slash/unknown):
//
//	The user's message starts with the slash command /no-such-command,
//	but no command with that name is available in this session, so it
//	did not run. Slash commands available in this session: /dataviz, …,
//	/security-review, and 28 more. Treat the message as a plain request …
//
// The named commands are the skills of the session's skill listing that
// the user can run, in the listing's order; "and N more" counts the
// other commands the session lists (its init slash_commands without the
// hidden /agents, /heapdump, /__remote-workflow and /workflow-launch-exec:
// probed with and without the bundled skills). With no command at all
// (--disable-slash-commands) the list is "No slash commands are
// available in this session." The client knows its own commands, so
// turn.submit carries the name and the client's list (unknown_command);
// the daemon adds the listing's order.

// FeatureUnknownCommand advertises turn.submit unknown_command.
const FeatureUnknownCommand = "unknown_command"

// MetaUnknownCommand is the turn metadata holding the unknown command
// (JSON UnknownCommand).
const MetaUnknownCommand = "unknown_command"

// UnknownCommand is turn.submit's unknown_command: the slash command the
// prompt starts with, which the client has no command for, and the
// commands the client lists for the session (without the leading "/").
type UnknownCommand struct {
	Name      string   `json:"name"`
	Available []string `json:"available"`
}

// Limits of an unknown_command parameter.
const (
	maxUnknownCommandName = 256
	maxUnknownCommandList = 4096
)

// Valid reports whether the parameter can be used.
func (u *UnknownCommand) Valid() bool {
	if u == nil || u.Name == "" || len(u.Name) > maxUnknownCommandName || len(u.Available) > maxUnknownCommandList {
		return false
	}
	return !strings.ContainsAny(u.Name, " \t\n<>")
}

// offeredElsewhere are commands that exist but wait for a switch, an
// account or another kind of session: the note does not call them
// missing (2.1.354, live, xslash).
var offeredElsewhere = map[string]bool{
	"commit": true, "design": true, "design-sync": true, "eval-builder": true,
	"explain-usage": true, "pr": true, "setup-claude": true, "skill-doctor": true,
}

// UnknownCommandNote is Claude Code 2.1.354's note for an unknown slash
// command: named are the commands it names, more the number of the
// others.
func UnknownCommandNote(name string, named []string, more int) string {
	var b strings.Builder
	absent := "installed in this session. The user can add it as an organization plugin or a project skill. Do not give installation steps you are not sure of. "
	if offeredElsewhere[name] || builtincmds.Is(name) && name != "remember" {
		absent = "available in this session. "
	}
	b.WriteString(ccprompt.UnknownCommandHead + name +
		", but no command with that name is available in this session, so it did not run. ")
	switch {
	case len(named) == 0 && more == 0:
		b.WriteString("No slash commands are available in this session. ")
	default:
		b.WriteString("Slash commands available in this session: ")
		for i, n := range named {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString("/" + n)
		}
		if more > 0 {
			if len(named) > 0 {
				b.WriteString(", and ")
			}
			b.WriteString(strconv.Itoa(more) + " more")
		}
		b.WriteString(". ")
	}
	b.WriteString("Treat the message as a plain request and do the task with the tools you have. " +
		"If the task needs that command, tell the user it is not " + absent +
		"Do not say the command ran.")
	return b.String()
}

// skillListingNames are the skills of a skill listing ("- name:
// description" lines), in its order.
func skillListingNames(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		rest, ok := strings.CutPrefix(line, "- ")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, ": ")
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// listedAs splits a listing entry "<name> (<display name>)" into the
// skill's name and the name it is shown under (the name itself when the
// entry has no display name).
func listedAs(entry string) (name, shown string) {
	if folder, rest, ok := strings.Cut(entry, " ("); ok && strings.HasSuffix(rest, ")") {
		return folder, strings.TrimSuffix(rest, ")")
	}
	return entry, entry
}

// unknownCommandAttachment opens the prompt's user message with the
// unknown command note (Claude Code 2.1.351: the note, then the prompt,
// in one message; the note's block ends without a newline).
func (s *Services) unknownCommandAttachment(ctx context.Context, sess *session.Session, tr *turn.Turn, read *mentionRead) *mentionRead {
	raw := tr.Metadata[MetaUnknownCommand]
	if sess == nil || raw == "" {
		return read
	}
	var u UnknownCommand
	if json.Unmarshal([]byte(raw), &u) != nil || !u.Valid() {
		return read
	}
	avail := map[string]bool{}
	for _, n := range u.Available {
		avail[n] = true
	}
	var named []string
	for _, n := range skillListingNames(s.SkillListing(ctx, sess.ID, sess.Config[ConfigProvider], sess.Config[ConfigModel])) {
		// "- <name> (<display name>): …": the note names the skill by
		// its display name (Claude Code 2.1.358, live).
		n, shown := listedAs(n)
		if avail[n] {
			named = append(named, shown)
		}
	}
	more := len(avail) - len(named)
	if read == nil {
		read = &mentionRead{}
	}
	read.lead = append([]string{reminder(UnknownCommandNote(u.Name, named, more))}, read.lead...)
	return read
}
