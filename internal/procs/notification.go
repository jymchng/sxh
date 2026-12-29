package procs

import (
	"fmt"
	"regexp"
	"strings"
	"time"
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
// A sandboxed command whose sites were blocked ends its summary with
// "; the sandbox blocked 2 sites", and one that a closed path stopped
// has a <note> about it after the summary (Claude Code 2.1.354, live:
// docs/cc-parity/captures/cc-2.1.354/sandbox-ask).
//
// The model receives it inside Claude Code's system notification frame
// (agent.TaskNotificationText); the conversation item keeps the bare XML.

// TaskNotificationOpen starts a background task's completion notice.
const TaskNotificationOpen = "<task-notification>"

// Task notification statuses.
const (
	TaskCompleted = "completed"
	TaskFailed    = "failed"
	TaskKilled    = "killed"
)

// TaskNotification is one background task's notice.
type TaskNotification struct {
	TaskID    string
	ToolUseID string
	// TaskType is Claude Code's <task-type> ("remote_agent" for a remote
	// agent; "" for the others, which carry none).
	TaskType   string
	OutputFile string
	Status     string
	Summary    string
	// Body is what follows the summary, already XML: each element on
	// its own line, with its leading newline (eventElement).
	Body string
	// Trailing is text after the closing tag (Claude Code's na
	// "trailing": a check-in's explanation); an opening
	// <task-notification inside it is escaped.
	Trailing string
}

var nestedNotification = regexp.MustCompile(`(?i)<(task-notification\b)`)

// XML renders the notice as Claude Code's qi does.
func (n TaskNotification) XML() string {
	var b strings.Builder
	b.WriteString(TaskNotificationOpen)
	for _, f := range [][2]string{
		{"task-id", n.TaskID}, {"tool-use-id", n.ToolUseID}, {"task-type", n.TaskType}, {"output-file", n.OutputFile},
		{"status", n.Status}, {"summary", n.Summary},
	} {
		if f[1] != "" {
			b.WriteString("\n<" + f[0] + ">" + f[1] + "</" + f[0] + ">")
		}
	}
	b.WriteString(n.Body)
	b.WriteString("\n</task-notification>")
	b.WriteString(nestedNotification.ReplaceAllString(n.Trailing, "&lt;$1"))
	return b.String()
}

// The notices of a monitor, as Claude Code 2.1.337 queues them (bundle:
// dme and G for an event, Uhn and u5o for the end, Qci for the expiry;
// live: the queue-operation rows of a session with monitors;
// docs/cc-parity/background-wakeup.md §5).
//
// An event (one batch of stdout lines):
//
//	<task-notification>
//	<task-id>bzjpage19</task-id>
//	<summary>Monitor event: "tick watcher"</summary>
//	<event>tick-1</event>
//	</task-notification>
//
// The end of the watched command (the lines not yet delivered go in an
// <event> after the summary):
//
//	<task-notification>
//	<task-id>bdqtdbnsk</task-id>
//	<tool-use-id>call_…</tool-use-id>
//	<output-file>/tmp/…/tasks/bdqtdbnsk.output</output-file>
//	<status>failed</status>
//	<summary>Monitor "failing one" script failed (exit 3)</summary>
//	<event>boom</event>
//	</task-notification>
//
// The expiry is an event whose text is MonitorExpiredText; nothing
// follows it ("you get one notice at expiry").

// eventElement is Claude Code's G: the <event> of a monitor notice.
func eventElement(text string) string {
	return "\n<event>" + xmlEscape(text) + "</event>"
}

// MonitorEventNotification is the notice of one monitor event.
func MonitorEventNotification(taskID, description, event string) TaskNotification {
	return TaskNotification{
		TaskID:  xmlEscape(taskID),
		Summary: `Monitor event: "` + xmlEscape(description) + `"`,
		Body:    eventElement(event),
	}
}

// monitorSummary is Claude Code's Uhn: the summary of a monitor's end.
// producedOutput is whether the command wrote anything to stdout.
func monitorSummary(description, status string, exitCode *int, producedOutput bool) string {
	exit := ""
	if exitCode != nil {
		exit = fmt.Sprintf(" (exit %d)", *exitCode)
	}
	switch status {
	case TaskFailed:
		return fmt.Sprintf("Monitor %s script failed%s", quoteDesc(description), exit)
	case TaskKilled:
		return fmt.Sprintf("Monitor %s stopped", quoteDesc(description))
	}
	if exitCode != nil && !producedOutput {
		return fmt.Sprintf("Monitor %s ended without producing output%s", quoteDesc(description), exit)
	}
	return fmt.Sprintf("Monitor %s stream ended", quoteDesc(description))
}

// MonitorExpiredText is Claude Code's Qci: the event text of a monitor
// that reached its deadline after delivering events events. stderrFile
// is the output file of a command that wrote to stderr only ("" when it
// did not).
func MonitorExpiredText(after time.Duration, events int, stderrFile string) string {
	if events == 0 {
		hint := ""
		if stderrFile != "" {
			hint = "Its command wrote to stderr, which isn't delivered as events and may mean it failed: see `" + stderrFile + "`. "
		}
		return "[Monitor expired after " + DurationText(after) + " with no events delivered. " + hint +
			"Re-arm it if you still need the watch \u2014 and widen the filter if silence was unexpected.]"
	}
	unit := "events"
	if events == 1 {
		unit = "event"
	}
	return fmt.Sprintf("[Monitor expired after %s with %d %s delivered. Re-arm it if you still need the watch.]", DurationText(after), events, unit)
}

// userStopNotification is Claude Code's pno: the notice of a task the
// user stopped. It starts no turn: the model gets it with the user's
// next message.
func userStopNotification(taskID, toolUseID, outputFile, description string) TaskNotification {
	return TaskNotification{
		TaskID: xmlEscape(taskID), ToolUseID: xmlEscape(toolUseID), OutputFile: outputFile, Status: TaskKilled,
		Summary: xmlEscape(cutSummary("Task " + quoteDesc(description) + " was stopped by the user")),
	}
}

// ExitNote is what the notice of a process's end adds.
type ExitNote struct {
	// BlockedSites is how many sites the sandbox blocked.
	BlockedSites int
	// Note is a paragraph for the model.
	Note string
}

// exitNotification is the completion notice of a process that exited on
// its own.
func exitNotification(rec Process, extra ExitNote) TaskNotification {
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
	summary := backgroundSummary(desc, status, code, note) + BlockedSitesText(extra.BlockedSites)
	body := ""
	if extra.Note != "" {
		body = "\n<note>" + xmlEscape(extra.Note) + "</note>"
	}
	return TaskNotification{
		TaskID: rec.ID, ToolUseID: toolUseID, OutputFile: rec.LogPath, Status: status,
		Summary: xmlEscape(cutSummary(summary)), Body: body,
	}
}

// BlockedSitesText is what the summary of a command says about the sites
// the sandbox blocked ("" for none).
func BlockedSitesText(n int) string {
	switch {
	case n == 1:
		return "; the sandbox blocked 1 site"
	case n > 1:
		return fmt.Sprintf("; the sandbox blocked %d sites", n)
	}
	return ""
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
	if list := commandList(command); len(list) > 0 {
		return list[len(list)-1]
	}
	return ""
}

// commandList lists the commands of a command line, split as
// lastCommand describes.
func commandList(command string) []string {
	var list []string
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			list = append(list, t)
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
	return list
}

// CommandCount is how many commands a command line holds, split as
// lastCommand describes (`echo a; echo b` and `a | b` are two).
func CommandCount(command string) int { return len(commandList(command)) }

// silentCommands are the commands Claude Code expects no output from
// (2.1.358, live, parity run oddbash2: mv, cp, rm, mkdir, rmdir, chmod,
// touch, ln, cd, export, unset and wait give noOutputExpected true;
// chown and chgrp are its bundle's list of 2.1.337).
var silentCommands = map[string]bool{
	"mv": true, "cp": true, "rm": true, "mkdir": true, "rmdir": true, "chmod": true, "chown": true, "chgrp": true,
	"touch": true, "ln": true, "cd": true, "export": true, "unset": true, "wait": true,
}

// NoOutputExpected is Claude Code's noOutputExpected of a Bash result
// (2.1.358, live, parity runs oddbash2 and oddbg7): every command of the
// line is one that writes nothing when it works. The first word decides,
// as written: `touch a`, `touch a; rm a`, `mkdir d && cd d`,
// `touch a > log`, `touch a 2>/dev/null`, `rm -f a &` and
// `touch a # note` are such lines; `true`, `:`, `/bin/touch a`,
// `FOO=1 touch a`, `(touch a)`, `touch a | cat`, `mkdir -p d || true`
// and `echo x > f` are not.
func NoOutputExpected(command string) bool {
	list := commandList(command)
	for _, c := range list {
		words := strings.Fields(c)
		if len(words) == 0 || !silentCommands[words[0]] {
			return false
		}
	}
	return len(list) > 0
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

// DurationText is Claude Code's duration text with hideTrailingZeros
// (the bundle's Mn): whole seconds below a minute ("20s"), then days,
// hours, minutes and rounded seconds without trailing zero units ("5m",
// "1m 30s", "1h", "1h 5m", "1h 0m 5s", "2d 3h").
func DurationText(d time.Duration) string {
	ms := d.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	if ms < 60000 {
		if ms == 0 {
			return "0s"
		}
		return fmt.Sprintf("%ds", ms/1000)
	}
	days := ms / 86400000
	hours := ms % 86400000 / 3600000
	mins := ms % 3600000 / 60000
	secs := (ms%60000 + 500) / 1000
	if secs == 60 {
		secs, mins = 0, mins+1
	}
	if mins == 60 {
		mins, hours = 0, hours+1
	}
	if hours == 24 {
		hours, days = 0, days+1
	}
	switch {
	case days > 0:
		if hours == 0 && mins == 0 {
			return fmt.Sprintf("%dd", days)
		}
		if mins == 0 {
			return fmt.Sprintf("%dd %dh", days, hours)
		}
		return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
	case hours > 0:
		if mins == 0 && secs == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		if secs == 0 {
			return fmt.Sprintf("%dh %dm", hours, mins)
		}
		return fmt.Sprintf("%dh %dm %ds", hours, mins, secs)
	case mins > 0:
		if secs == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, secs)
	}
	return fmt.Sprintf("%ds", secs)
}

// AgentNoteText is Claude Code's <note> of a background subagent's
// notice: the same task-id notifies again when the agent is resumed.
const AgentNoteText = "A task-notification fires each time this agent stops with no live background children of its own. " +
	"The user can send it another message and resume it, so the same task-id may notify more than once."

// AgentWaitingNoteText is the <note> of the notice of an agent that
// stopped while background work it started still runs (Claude Code's
// enqueueAgentNotification, the Awe(task) branch).
const AgentWaitingNoteText = "This agent stopped with background work of its own still running. " +
	"It may resume on its own when that work completes or reports, and the same task-id notifies again if it does; the result below may be interim."

// AgentNotice is what the notice of a background subagent's stop says.
type AgentNotice struct {
	TaskID      string // the child session
	ToolUseID   string // the call that started (or last resumed) it
	Description string
	Status      string // TaskCompleted, TaskFailed or TaskKilled
	Error       string // why it failed
	// StoppedBy is who stopped a killed agent: "user", "parent" (the
	// parent's turn was stopped) or "" (unknown).
	StoppedBy      string
	Result         string // the agent's final text
	Note           string // a paragraph after the standing note
	Usage          *AgentUsage
	WorktreePath   string
	WorktreeBranch string
	// TurnLimit: the agent stopped at its turn limit (maxTurns) and its
	// result is partial (Claude Code 2.1.346's summary for it).
	TurnLimit uint64
	// Waiting: the agent's turn ended while background work it started
	// still runs (status completed; its result may be interim and a
	// later notice follows).
	Waiting bool
}

// AgentUsage is the <usage> of a subagent's notice.
type AgentUsage struct {
	TotalTokens, ToolUses, DurationMs int64
}

// AgentNotification is Claude Code 2.1.337's notice of a background
// subagent that stopped (the bundle's enqueueAgentNotification; live:
// the queue-operation rows of a session with a background Agent;
// docs/cc-parity/background-wakeup.md §4):
//
//	<task-notification>
//	<task-id>a07d36bf8e0ceaa93</task-id>
//	<tool-use-id>call_…</tool-use-id>
//	<status>completed</status>
//	<summary>Agent "Calculate 19 plus 23" finished</summary>
//	<note>A task-notification fires each time …</note>
//	<result>42</result>
//	<usage><subagent_tokens>12511</subagent_tokens><tool_uses>0</tool_uses><duration_ms>5709</duration_ms></usage>
//	</task-notification>
//
// Claude Code's <output-file> (the subagent's JSONL transcript) is left
// out: an sxh subagent is a session, read with its tools.
func AgentNotification(a AgentNotice) TaskNotification {
	var ending string
	switch a.Status {
	case TaskCompleted:
		ending = "finished"
		if a.TurnLimit > 0 {
			ending = fmt.Sprintf("stopped at its %d-turn limit (partial result; SendMessage to task-id to continue)", a.TurnLimit)
		}
		if a.Waiting {
			ending = "is waiting on its own background work"
		}
	case TaskFailed:
		e := a.Error
		if e == "" {
			e = "Unknown error"
		}
		ending = "failed: " + e
	default:
		switch a.StoppedBy {
		case "parent":
			ending = "was stopped by Claude"
		case "user":
			ending = "was stopped by user"
		default:
			ending = "was stopped"
		}
	}
	note := AgentNoteText
	if a.Status == TaskCompleted && a.Waiting {
		note = AgentWaitingNoteText
	}
	if a.Note != "" {
		note += "\n\n" + a.Note
	}
	body := "\n<note>" + xmlEscape(note) + "</note>"
	if a.Result != "" {
		body += "\n<result>" + xmlEscape(a.Result) + "</result>"
	}
	if u := a.Usage; u != nil {
		body += fmt.Sprintf("\n<usage><subagent_tokens>%d</subagent_tokens><tool_uses>%d</tool_uses><duration_ms>%d</duration_ms></usage>", u.TotalTokens, u.ToolUses, u.DurationMs)
	}
	if a.WorktreePath != "" {
		body += "\n<worktree><worktreePath>" + a.WorktreePath + "</worktreePath>"
		if a.WorktreeBranch != "" {
			body += "<worktreeBranch>" + xmlEscape(a.WorktreeBranch) + "</worktreeBranch>"
		}
		body += "</worktree>"
	}
	return TaskNotification{
		TaskID: xmlEscape(a.TaskID), ToolUseID: xmlEscape(a.ToolUseID), Status: a.Status,
		Summary: xmlEscape("Agent " + quoteDesc(a.Description) + " " + ending), Body: body,
	}
}

// Remote agent notice statuses besides completed and failed (Claude
// Code's remote task "blocked").
const TaskBlocked = "blocked"

// RemoteAgentNotice is the completion of an agent launched with
// isolation "remote".
type RemoteAgentNotice struct {
	TaskID, ToolUseID, OutputFile, Description string
	// Status is completed, failed, blocked or killed.
	Status string
	// Blocked is the reason of a blocked notice.
	Blocked string
	// Result is the agent's final report.
	Result string
	// Branch is the agent's branch on the git remote GitRemote, when it
	// was pushed; FetchNote says how to fetch it.
	Branch, GitRemote string
	// Error is what went wrong (failed).
	Error string
}

// RemoteAgentNotification is Claude Code 2.1.337's notice of a remote
// agent task (bundle: Kje, then na for the XML):
//
//	<task-notification>
//	<task-id>…</task-id>
//	<tool-use-id>…</tool-use-id>
//	<task-type>remote_agent</task-type>
//	<output-file>…</output-file>
//	<status>completed</status>
//	<summary>Remote task "<title>" completed successfully</summary>
//	</task-notification>
//
// ("failed", "is blocked: <reason>"). sxh adds, after the summary, the
// agent's report (<result>), its branch (<worktree><worktreeBranch>, the
// element of a kept worktree agent) and a <note> on fetching it, since
// the work comes back as a git branch and not as a cloud session's
// page; a stopped agent's summary reads "was stopped".
func RemoteAgentNotification(a RemoteAgentNotice) TaskNotification {
	title := `Remote task "` + a.Description + `" `
	var summary string
	switch a.Status {
	case TaskCompleted:
		summary = title + "completed successfully"
	case TaskBlocked:
		summary = title + "is blocked: " + a.Blocked
	case TaskKilled:
		summary = title + "was stopped"
	default:
		summary = title + "failed"
		if a.Error != "" {
			summary += ": " + a.Error
		}
	}
	body := ""
	if a.Result != "" {
		body += "\n<result>" + xmlEscape(a.Result) + "</result>"
	}
	if a.Branch != "" {
		body += "\n<worktree><worktreeBranch>" + xmlEscape(a.Branch) + "</worktreeBranch></worktree>"
		body += "\n<note>" + xmlEscape(RemoteFetchNote(a.GitRemote, a.Branch)) + "</note>"
	}
	return TaskNotification{
		TaskID: xmlEscape(a.TaskID), ToolUseID: xmlEscape(a.ToolUseID), TaskType: "remote_agent",
		OutputFile: a.OutputFile, Status: a.Status, Summary: xmlEscape(cutSummary(summary)), Body: body,
	}
}

// RemoteFetchNote tells the parent where a remote agent's work is.
func RemoteFetchNote(gitRemote, branch string) string {
	return "The agent's work is on branch " + branch + " of the git remote " + gitRemote +
		" (fetched as " + gitRemote + "/" + branch + "). Review it with `git log " + gitRemote + "/" + branch +
		"` or `git diff HEAD..." + gitRemote + "/" + branch + "`; fetch it again with `git fetch " + gitRemote + " " + branch + "`."
}
