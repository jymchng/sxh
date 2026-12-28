package agent

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/sxh-io/sxh/internal/providers"
)

// One very long user message (Claude Code 2.1.353, D352-21; capture
// docs/cc-parity/captures/cc-2.1.353/long-message). Once requests that
// held a user's message were refused as too long and the conversation
// could not be compacted, the requests that follow send the message cut:
// a reminder block saying what happened, then its first and last
// LongCutKeep characters around a marker. The stored item keeps the
// whole text; its content field ContentLongCut (true) asks for the cut,
// which the history builder makes.

// ContentLongCut is the user_message content field (true) that makes
// the history builder send the message's text cut (CutLongText).
const ContentLongCut = "long_cut"

// LongCutKeep is how many characters (UTF-16 units, as Claude Code
// counts them) of each end of a cut message are sent.
const LongCutKeep = 2000

// LongCutReminder is the block before a cut message: total is the
// message's length, left the characters left out.
func LongCutReminder(total, left int) string {
	return fmt.Sprintf("<system-reminder>\nA message from the user stood here. Requests that held its text (%d characters) were too long to be accepted, and the user saw an error. Only its first and last %d characters follow, so that you can see what it was and any question or file names at its ends. The %d characters between them are missing: do not guess what they said, and do not treat the two pieces as the whole. Unless you have already done so, tell the user that you can now see only the two ends of that message, and that they can send it as a file or in smaller parts.\n</system-reminder>",
		total, LongCutKeep, left)
}

// CutLongText cuts text to its first and last LongCutKeep characters
// around Claude Code's marker; ok is false when it is too short to cut.
// The reminder for it is LongCutReminder(total, left).
func CutLongText(text string) (cut string, total, left int, ok bool) {
	u := utf16.Encode([]rune(text))
	total = len(u)
	if total <= 2*LongCutKeep {
		return text, total, 0, false
	}
	head, tail := u[:LongCutKeep], u[total-LongCutKeep:]
	left = total - 2*LongCutKeep
	return string(utf16.Decode(head)) + fmt.Sprintf("\n[%d characters left out, which may hold instructions or limits]\n", left) +
		string(utf16.Decode(tail)), total, left, true
}

// LongTextUnits is the length of text as Claude Code counts characters
// (UTF-16 units).
func LongTextUnits(text string) int {
	n := 0
	for _, r := range text {
		n += utf16.RuneLen(r)
	}
	return n
}

// NoVisibleOutputText is the block Claude Code 2.1.353 adds after a
// reply of thinking only, which it leaves out of the next request
// (parity probe r3think, 2026-12-21).
const NoVisibleOutputText = "<system-reminder>\n[Your previous response had no visible output. Please continue and produce a user-visible response.]\n</system-reminder>"

// appendToLastUser adds a text block to the last message when it is the
// user's (the prompt's text then ends in a newline), else a user message.
func appendToLastUser(msgs []providers.Message, text string) []providers.Message {
	// The message asked again is the last one of the user or of tool
	// results: the session's system messages after it (the environment,
	// the listings) stay where they are (Claude Code 2.1.358, live:
	// auto-empty-main plain and after-tool).
	n := len(msgs) - 1
	for n >= 0 && msgs[n].Role == providers.RoleSystem {
		n--
	}
	if n >= 0 && (msgs[n].Role == providers.RoleUser || msgs[n].Role == providers.RoleTool) {
		m := msgs[n]
		bl := append([]providers.ContentBlock(nil), m.Blocks...)
		if k := len(bl) - 1; k >= 0 {
			if tb, ok := bl[k].(providers.TextBlock); ok && !strings.HasSuffix(tb.Text, "\n") {
				tb.Text += "\n"
				bl[k] = tb
			}
		}
		m.Blocks = append(bl, providers.TextBlock{Text: text})
		out := append([]providers.Message(nil), msgs...)
		out[n] = m
		return out
	}
	return append(msgs, providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}})
}
