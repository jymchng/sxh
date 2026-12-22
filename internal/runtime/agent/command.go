package agent

import (
	"context"
	"errors"
	"strings"
)

// A command turn runs a custom command, a skill or an MCP prompt the
// user typed as "/name args" (turn.submit {command}). Claude Code
// 2.1.337 sends such a command to the model as one user message of two
// text blocks (docs/cc-parity/skill-invocation.md): the command tags,
//
//	<command-message>my-skill</command-message>
//	<command-name>/my-skill</command-name>
//	<command-args>the arguments</command-args>
//
// and the expanded prompt (a skill's starts with "Base directory for
// this skill: <dir>"). The transcript shows the command line only. sxh
// stores the line as a user_message item {text: "/my-skill the
// arguments", slash_command: {name, args}} followed by a context item {text:
// <prompt>, source: "command"}; HistoryToMessagesWith maps the two onto
// that message.

// ContextSourceCommand is the source of the context item that carries a
// command's expanded prompt.
const ContextSourceCommand = "command"

// ContextSourceCommandStacked is the source of the context item that
// carries the command tags of a stacked command ("/a /b text": the tags
// of /b); its prompt follows with ContextSourceCommand.
const ContextSourceCommandStacked = "command_stacked"

// ContextSourcePromptHook is the source of the context item after a
// prompt a hook stopped: the hook's text, which the next request carries
// with the prompt.
const ContextSourcePromptHook = "prompt_hook"

// ContextSourceReminder is the source of the context item a
// BeforeFinish hook adds to keep a turn going.
const ContextSourceReminder = "reminder"

// ContextSourceInterrupt is the source of the context item recording
// that the user's refusal ended the turn (tools.InterruptedForToolUse):
// it joins the tool results before it, and the next prompt joins it, as
// in Claude Code's requests.
const ContextSourceInterrupt = "interrupt"

// ErrUserInterrupt is the cause of a turn the user stopped (turn.cancel
// from a client, Esc): the loop then records what the model had written
// and Claude Code's "[Request interrupted by user]" (or, while a tool
// ran, the refusal and "[Request interrupted by user for tool use]").
var ErrUserInterrupt = errors.New("interrupted by the user")

// UserInterrupted reports whether ctx was cancelled by the user's stop.
func UserInterrupted(ctx context.Context) bool {
	return ctx.Err() != nil && errors.Is(context.Cause(ctx), ErrUserInterrupt)
}

// ContextSourceApprovalNote is the source of the context item carrying
// the note a person typed with their "Yes" to a tool call (Claude Code's
// "Yes, <note>"): it joins the tool results before it, and clients show
// it as the user's prompt.
const ContextSourceApprovalNote = "approval_note"

// ContextSourceFollowup is the source of the context item carrying a
// tool result's Followup: it joins the tool results before it.
const ContextSourceFollowup = "tool_followup"

// ContextSourceResume is the source of the context item a turn resumed
// after a crash gets (TurnRequest.ResumePrompt): it joins the tool
// results before it, as Claude Code's meta "Continue from where you
// left off." message joins them.
const ContextSourceResume = "resume"

// ContextSourceInstructionsReread is the source of the context item
// stored before the first prompt after a resume when the instruction
// files changed (Claude Code 2.1.347's "Instruction files were re-read
// when this session started…"): the prompt joins it in one user
// message.
const ContextSourceInstructionsReread = "instructions_reread"

// RespawnResumePrompt is Claude Code's prompt of a background session
// its daemon restarted after the worker exited unexpectedly (bundle
// 2.1.337 `ti`, CLAUDE_CODE_RESUME_PROMPT; the same text is in 2.1.351).
const RespawnResumePrompt = "Continue from where you left off. Note: this session was automatically restarted after its process exited unexpectedly; the user has not sent a new message since the restart. Re-verify anything time-sensitive (branch state, running processes, prior partial work) before continuing."

// RejectedSiblingText is Claude Code 2.1.353's result of a call that had
// not started when a message sent now moved the running call of its
// response to the background (live, captures
// cc-2.1.353/tool-call-markers p7 and sj1; application: sendnow.go).
// Up to 2.1.352 it was also the result of a call that came after a
// refused one (bundle rF), which is SkippedAfterRefusalText from
// 2.1.353 (D353-29).
const RejectedSiblingText = "The user doesn't want to take this action right now. STOP what you are doing and wait for the user to tell you how to proceed."

// DeferredSiblingText is Claude Code 2.1.349's result of a call a
// PreToolUse hook deferred when an earlier call of the same response is
// already deferred (D349-31, S349-09).
const DeferredSiblingText = "<tool_use_error>Error: A PreToolUse hook deferred this call, but another call from the same response is already waiting. This call did not run. Make it again after that one finishes.</tool_use_error>"

// SkippedSiblingText is Claude Code 2.1.346's result of a call that came
// after an answered AskUserQuestion in the same response: the turn
// paused for the question, the call did not run, and the model decides
// again with the answer (capture
// docs/cc-parity/captures/cc-2.1.346/askq). The result is an error.
const SkippedSiblingText = "[Tool call skipped: the turn paused before this call ran. Nothing refused it and it had no effects; re-run it if still needed.]"

// DataSkipped marks the result of such a call in its item data.
const DataSkipped = "skipped"

// pausesTurn reports a tool whose call pauses the turn for the user, so
// the calls after it in the same response do not run.
func pausesTurn(tool string) bool { return tool == "AskUserQuestion" }

// CommandRef names the command of a user_message item.
type CommandRef struct {
	Name string `json:"name"`
	Args string `json:"args,omitempty"`
}

// CommandLine is the line the user typed: "/name args".
func CommandLine(name, args string) string {
	if args = strings.TrimSpace(args); args != "" {
		return "/" + name + " " + args
	}
	return "/" + name
}

// CommandText is the model text of the command's user message: Claude
// Code's command tags (its Co(name, args)). The <command-args> line is
// left out when there are no arguments.
func CommandText(name, args string) string {
	name = strings.ReplaceAll(name, "<", "&lt;")
	text := "<command-message>" + name + "</command-message>\n<command-name>/" + name + "</command-name>"
	if args != "" {
		text += "\n<command-args>" + EscapeHarnessTags(args) + "</command-args>"
	}
	return text
}

// harnessTags are the tags whose opening bracket EscapeHarnessTags
// escapes, so that recorded text cannot open or close a frame of its own.
var harnessTags = []string{
	"command-name", "command-message", "command-args", "command-contents", "skill-format",
	"bash-input", "bash-stdout", "bash-stderr", "bash-exit-code",
	"local-command-stdout", "local-command-stderr", "local-command-caveat",
	"task-notification", "system-reminder", "persisted-output",
}

// EscapeHarnessTags is a reduced Claude Code cI: "<" becomes "&lt;" where
// it opens or closes one of the harness tags (case-insensitive). Claude
// Code escapes a longer list of tag names and their Unicode lookalikes.
func EscapeHarnessTags(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	lower := strings.ToLower(s)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			rest := lower[i+1:]
			rest = strings.TrimPrefix(rest, "/")
			hit := false
			for _, t := range harnessTags {
				if strings.HasPrefix(rest, t) {
					if len(rest) == len(t) || !isTagNameByte(rest[len(t)]) {
						hit = true
						break
					}
				}
			}
			if hit {
				b.WriteString("&lt;")
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isTagNameByte(c byte) bool {
	return c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}
