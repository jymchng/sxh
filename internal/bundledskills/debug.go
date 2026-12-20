package bundledskills

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// /debug as Claude Code 2.1.337 (bundle: ln, Bi, dn, an): turns on the
// session's debug log and hands the model its end, the daemon's state
// and the settings paths.

// debugTailLines is Claude Code's be: the lines of the log shown.
const debugTailLines = 20

func debug() Skill {
	return Skill{
		Name:                   "debug",
		MenuDescription:        "Turn on debug logging and investigate problems",
		Description:            "Enable debug logging for this session and help diagnose issues",
		AllowedTools:           []string{"Read", "Grep", "Glob"},
		ArgumentHint:           "[issue description]",
		DisableModelInvocation: true,
		Prompt:                 debugPrompt,
		// Claude Code's onUserTypedArgs: "∷ Logging to ~/.claude/debug/<id>.txt"
		// under the typed command (2.1.341, live).
		TypedArgsHint: debugNotice,
	}
}

// debugNotice names the session's debug log, the home directory as "~".
func debugNotice(e Env) string {
	sf, ok := e.Facts.(SessionFacts)
	if !ok || e.Facts == nil || sf.SessionID() == "" {
		return ""
	}
	p := filepath.Join(e.Facts.UserDir(), "debug", sf.SessionID()+".txt")
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, p); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			p = "~/" + rel
		}
	}
	return "Logging to " + p
}

func debugPrompt(e Env) string {
	var d DebugLog
	if e.Facts != nil {
		d = e.Facts.Debug()
	}
	var b strings.Builder
	b.WriteString("# Debug Skill\n\nHelp the user debug an issue they're encountering in this current sxh session.\n")
	if !d.WasOn {
		b.WriteString("\n## Debug Logging Just Enabled\n\nDebug logging was OFF for this session until now. Nothing prior to this /debug invocation was captured.\n\nTell the user that debug logging is now active at `" + d.Path + "`, ask them to reproduce the issue, then re-read the log. If they can't reproduce, they can also restart with `sxh --debug` to capture logs from startup.\n")
	}
	b.WriteString("\n## Session Debug Log\n\nThe debug log for the current session is at: `" + d.Path + "`\n\n")
	b.WriteString(logTail(d.Log))
	b.WriteString("\n\nFor additional context, grep for [ERROR] and [WARN] lines across the full file. For what a local MCP server printed, grep for \"Server stderr:\" and read those lines.\n\n")
	b.WriteString(daemonSection(d))
	issue := e.Args
	if issue == "" {
		issue = "The user did not describe a specific issue. Read the debug log and summarize any errors, warnings, or notable issues."
	}
	b.WriteString("\n\n## Issue Description\n\n" + issue + "\n\n## Settings\n\nRemember that settings are in:\n")
	b.WriteString("* user - " + d.UserSettings + "\n* project - " + d.ProjectSettings + "\n* local - " + d.LocalSettings + "\n")
	b.WriteString("\n## Instructions\n\n1. Review the user's issue description\n2. The last " + strconv.Itoa(debugTailLines) + " lines show the debug file format. Look for [ERROR] and [WARN] entries, stack traces, and failure patterns across the file\n3. Consider launching the claude-code-guide subagent to understand the relevant sxh features\n4. Explain what you found in plain language\n5. Suggest concrete fixes or next steps\n")
	return b.String()
}

// logTail is Claude Code's dn/an.
func logTail(t FileTail) string {
	switch {
	case t.Missing:
		return "No log file exists yet."
	case t.Err != nil:
		return fmt.Sprintf("Failed to read last %d lines: %v", debugTailLines, t.Err)
	}
	lines := strings.Split(t.Content, "\n")
	if len(lines) > debugTailLines {
		lines = lines[len(lines)-debugTailLines:]
	}
	return "Log size: " + formatBytes(t.Size) + "\n\n### Last " + strconv.Itoa(debugTailLines) + " lines\n\n" + fence(strings.Join(lines, "\n"), "")
}

func fence(s, lang string) string { return "```" + lang + "\n" + s + "\n```" }

// daemonSection is Claude Code's Bi.
func daemonSection(d DebugLog) string {
	lock, status := stateFile(d.DaemonLock), stateFile(d.DaemonStatus)
	if lock == nil && status == nil {
		return "## Daemon\n\nNo daemon lock or status file found — the background daemon does not appear to be running. If the issue involves background sessions or `sxh agents`, the daemon log (if any) is at `" + d.DaemonLogPath + "`."
	}
	or := func(p *string) string {
		if p == nil {
			return "(missing)"
		}
		return *p
	}
	return "## Daemon\n\nThe background daemon manages `& <prompt>` jobs and `sxh agents`. If the issue involves background sessions, look here.\n\n### daemon.lock\n" + fence(or(lock), "json") +
		"\n\n### daemon.status.json\n" + fence(or(status), "json") +
		"\n\n### Daemon log (`" + d.DaemonLogPath + "`)\n" + logTail(d.DaemonLog) +
		"\n\nOther daemon state on disk (Read if relevant — roster contains user prompts and env vars):\n- `" + d.RosterPath + "` — live worker roster\n- `" + d.JobsDir + "/<short>/state.json` — per-job state"
}

// stateFile is Claude Code's rn: nil when missing.
func stateFile(t FileTail) *string {
	if t.Missing {
		return nil
	}
	s := t.Content
	if t.Err != nil {
		s = "(read error: " + t.Err.Error() + ")"
	}
	return &s
}

// formatBytes is Claude Code's Sn.
func formatBytes(n int64) string {
	kb := float64(n) / 1024
	if kb < 1 {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	one := func(f float64) string {
		return strings.TrimSuffix(strconv.FormatFloat(f, 'f', 1, 64), ".0")
	}
	if v, _ := strconv.ParseFloat(strconv.FormatFloat(kb, 'f', 1, 64), 64); v < 1024 {
		return one(kb) + "KB"
	}
	mb := kb / 1024
	if v, _ := strconv.ParseFloat(strconv.FormatFloat(mb, 'f', 1, 64), 64); v < 1024 {
		return one(mb) + "MB"
	}
	return one(mb/1024) + "GB"
}
