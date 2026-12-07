package procs

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"
)

// The completion notice of a background command, as Claude Code 2.1.336
// queues it (docs/cc-parity/midturn-queue.md §7 G3; bundle: the
// LocalShellTask settle path ogn -> gat -> mat for the summary, MKo and qi
// for the XML; live: ~/.claude/projects/<dir>/<session>.jsonl, the user
// row and the api-request-blob of the notice turn):
//
//	<task-notification>
//	<task-id>bj5voa26k</task-id>
//	<tool-use-id>toolu_…</tool-use-id>
//	<output-file>/tmp/…/tasks/bj5voa26k.output</output-file>
//	<status>completed</status>
//	<summary>Background command "sleep 25; echo BGDONE" completed (exit code 0)</summary>
//	</task-notification>
//
// A field without a value is left out (qi skips empty ones: a "!"
// command has no tool use). Status is completed or failed (a command
// stopped by a stop request never notifies here). The summary is mat:
//
//	completed: Background command "<desc>" completed (exit code N[: note])
//	failed:    Background command "<desc>" failed with exit code N
//
// where <desc> is the description the model gave the command (or the
// command of a "!" command) and the note is Claude Code's exit-code
// reading for commands such as grep or diff (exitSemantics). The summary
// is cut to 500 + 300 characters past 1000 (Tpe) and XML-escaped (mn).
// No output tail follows: the model reads the output file.
//
// The model receives it inside Claude Code's system notification frame
// (agent.TaskNotificationText); the conversation item keeps the bare XML.

// TaskNotificationOpen starts a background task's completion notice.
const TaskNotificationOpen = "<task-notification>"

// Task notification statuses.
const (
	TaskCompleted = "completed"
	TaskFailed    = "failed"
)

// TaskNotification is one background task's completion notice.
type TaskNotification struct {
	TaskID     string
	ToolUseID  string
	OutputFile string
	Status     string
	Summary    string
}

// XML renders the notice as Claude Code's qi does.
func (n TaskNotification) XML() string {
	var b strings.Builder
	b.WriteString(TaskNotificationOpen)
	for _, f := range [][2]string{
		{"task-id", n.TaskID}, {"tool-use-id", n.ToolUseID}, {"output-file", n.OutputFile},
		{"status", n.Status}, {"summary", n.Summary},
	} {
		if f[1] != "" {
			b.WriteString("\n<" + f[0] + ">" + f[1] + "</" + f[0] + ">")
		}
	}
	b.WriteString("\n</task-notification>")
	return b.String()
}

// exitNotification is the completion notice of a process that exited on
// its own.
func exitNotification(rec Process) TaskNotification {
	code := 0
	if rec.ExitCode != nil {
		code = *rec.ExitCode
	}
	desc := rec.Name
	if desc == "" {
		desc = rec.Command
	}
	status, note := TaskCompleted, ""
	if code != 0 {
		if n, ok := exitSemantics(rec.Command, code); ok {
			note = n
		} else {
			status = TaskFailed
		}
	}
	// Only a model's call has a tool use: the CallID of a "!" command is
	// its shell id, and process.start has none.
	toolUseID := ""
	if rec.StartedBy == StartedByAgent {
		toolUseID = rec.CallID
	}
	return TaskNotification{
		TaskID: rec.ID, ToolUseID: toolUseID, OutputFile: rec.LogPath, Status: status,
		Summary: xmlEscape(cutSummary(backgroundSummary(desc, status, code, note))),
	}
}

// backgroundSummary is Claude Code's mat for a shell task.
func backgroundSummary(desc, status string, code int, note string) string {
	if status == TaskFailed {
		return fmt.Sprintf("Background command %s failed with exit code %d", quoteDesc(desc), code)
	}
	if note != "" {
		return fmt.Sprintf("Background command %s completed (exit code %d: %s)", quoteDesc(desc), code, note)
	}
	return fmt.Sprintf("Background command %s completed (exit code %d)", quoteDesc(desc), code)
}

// quoteDesc puts the description in plain double quotes, as Claude
// Code's template does (no escaping inside).
func quoteDesc(s string) string { return `"` + s + `"` }

// cutSummary is Claude Code's Tpe: past 1000 characters (UTF-16 units)
// the first 500 and the last 300 are kept around wqt's marker.
func cutSummary(s string) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= 1000 {
		return s
	}
	head, tail := u[:500], u[len(u)-300:]
	// Do not split a surrogate pair.
	if len(head) > 0 && utf16.IsSurrogate(rune(head[len(head)-1])) {
		head = head[:len(head)-1]
	}
	if len(tail) > 0 && utf16.IsSurrogate(rune(tail[0])) && tail[0] >= 0xDC00 {
		tail = tail[1:]
	}
	cut := len(u) - len(head) - len(tail)
	return string(utf16.Decode(head)) + fmt.Sprintf("\n\n... [%d characters truncated] ...\n\n", cut) + string(utf16.Decode(tail))
}

// xmlEscape is Claude Code's mn: &, < and > as entities.
func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// Claude Code's exit-code reading of a few commands (eCr/dat): exit code
// 1 of these is no failure, and the summary says what it means. The
// command looked at is the last of a list or pipeline, without leading
// variable assignments; "git diff" and "git grep" read like diff and
// grep.
var exitNotes = map[string]string{
	"grep": "No matches found", "rg": "No matches found", "egrep": "No matches found", "fgrep": "No matches found",
	"find": "Some directories were inaccessible",
	"diff": "Files differ",
	"test": "Condition is false", "[": "Condition is false",
}

var leadingAssign = regexp.MustCompile(`^(?:[A-Za-z_]\w*=[^\s"'` + "`" + `$\\()<>]*[ \t]+)+`)

// lastCommand returns the last command of a command line: what follows
// the last ;, newline, |, ||, && or & outside quotes. A redirection's &
// (2>&1, &>file) and a comment separate nothing: `grep x f 2>&1`,
// `grep 'a;b' f` and `grep x f # note` are one grep, as Claude Code
// reads them.
func lastCommand(command string) string {
	var last, cur strings.Builder
	flush := func() {
		if strings.TrimSpace(cur.String()) != "" {
			last.Reset()
			last.WriteString(cur.String())
		}
		cur.Reset()
	}
	var quote byte // ' or " while inside quotes
	wordStart := true
	for i := 0; i < len(command); i++ {
		c := command[i]
		if quote != 0 {
			cur.WriteByte(c)
			switch {
			case c == '\\' && quote == '"' && i+1 < len(command):
				i++
				cur.WriteByte(command[i])
			case c == quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '\\':
			cur.WriteByte(c)
			if i+1 < len(command) {
				i++
				cur.WriteByte(command[i])
			}
			wordStart = false
			continue
		case '\'', '"':
			quote = c
		case '#':
			if wordStart {
				// A comment runs to the end of the line.
				for i < len(command) && command[i] != '\n' {
					i++
				}
				i--
				continue
			}
		case ';', '\n':
			flush()
			wordStart = true
			continue
		case '|':
			if i+1 < len(command) && (command[i+1] == '|' || command[i+1] == '&') {
				i++
			}
			flush()
			wordStart = true
			continue
		case '&':
			prev := byte(0)
			if i > 0 {
				prev = command[i-1]
			}
			next := byte(0)
			if i+1 < len(command) {
				next = command[i+1]
			}
			if prev != '>' && prev != '<' && next != '>' {
				if next == '&' {
					i++
				}
				flush()
				wordStart = true
				continue
			}
		}
		cur.WriteByte(c)
		wordStart = c == ' ' || c == '\t'
	}
	flush()
	return strings.TrimSpace(last.String())
}

// ExitSemantics is Claude Code's reading of the exit code of a finished
// command: note is what an exit code that is no failure means ("No
// matches found" for exit code 1 of grep), and ok is false when the code
// is a failure, or 0.
func ExitSemantics(command string, code int) (note string, ok bool) {
	return exitSemantics(command, code)
}

// exitSemantics returns the note of an exit code that is no failure for
// the command (ok false: the code is a failure).
func exitSemantics(command string, code int) (string, bool) {
	if code != 1 {
		return "", false
	}
	last := leadingAssign.ReplaceAllString(lastCommand(command), "")
	words := strings.Fields(last)
	if len(words) == 0 {
		return "", false
	}
	name := words[0]
	if name == "git" {
		for i := 1; i < len(words); i++ {
			w := words[i]
			if strings.HasPrefix(w, "-") {
				if w == "-C" || w == "-c" {
					i++ // the option's argument
				}
				continue
			}
			switch w {
			case "grep":
				return "No matches found", true
			case "diff":
				return "Files differ", true
			}
			return "", false
		}
		return "", false
	}
	note, ok := exitNotes[name]
	return note, ok
}
