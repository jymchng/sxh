package application

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/bundledskills"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/builtincmds"
	"github.com/sxh-io/sxh/internal/bundledskills"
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
	if near := closestCommand(name, named); near != "" {
		b.WriteString("The closest available command is /" + near + ". Ask the user before running it. ")
	}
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

// closestCommand is the command Claude Code 2.1.358 names as the closest
// to an unknown one (live, cases sk2, sk3 and sk15): the named command
// at the least edit distance, when that is at most 2 and capitals
// count (/psk and /pcmd find /pc, /has_upper /Has_Upper, /zz /zzz; /hel
// and /modle find none: the commands behind "and N more" are not
// looked at); the first in the list of two as near (/aab finds /a.b
// before /aaa).
func closestCommand(name string, named []string) string {
	best, bestD := "", 3
	for _, n := range named {
		if d := nameDistance(name, n); d < bestD {
			best, bestD = n, d
		}
	}
	return best
}

// nameDistance is the Levenshtein distance of two names.
func nameDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// noteName is a name the unknown-command note can hold.
var noteName = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)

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
	// The note names a skill as its frontmatter does, whatever the
	// listing shows: a name comes twice when two skills, or a skill and
	// a command, are written alike, and a skill whose written name is
	// not made of ASCII letters, digits and "._:-" is left out (Claude
	// Code 2.1.358, live, cases sk3 and sk15: `/dup, /dup`; none for
	// `x/y`, `ünï`, `with space`, `quoted"q`).
	written := s.skillWrittenNames(ctx, sess.ID)
	var named []string
	modelOnly := 0
	for _, n := range skillListingNames(s.SkillListing(ctx, sess.ID, sess.Config[ConfigProvider], sess.Config[ConfigModel])) {
		n, _ := listedAs(n)
		if !avail[n] {
			// A skill only the model can call is no command the note
			// names, and it counts among the others (live, case sk17:
			// "and 33 more" with such a skill, 32 without it).
			if modelOnlyCounts(n) {
				modelOnly++
			}
			continue
		}
		if w := written[n]; w != "" {
			n = w
		}
		if noteName.MatchString(n) {
			named = append(named, n)
		}
	}
	more := len(avail) + modelOnly - len(named)
	if read == nil {
		read = &mentionRead{}
	}
	read.lead = append([]string{reminder(UnknownCommandNote(u.Name, named, more))}, read.lead...)
	return read
}

// modelOnlyCounts reports whether a listed skill that is no command
// counts among the note's others. A skill of the user or of a plugin
// does (case sk17). Claude Code's own keybindings-help, which only the
// model can call, does not (2.1.358, live, probe ns of round 5 and
// parity run slash/unknown: 44 commands in the init, four of them not
// counted, 12 named, "and 28 more").
func modelOnlyCounts(name string) bool {
	_, bundled := bundledskills.Lookup(name)
	return !bundled
}
