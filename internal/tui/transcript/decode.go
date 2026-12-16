package transcript

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Decoding a tool call or result parses its JSON content, which may hold
// megabytes (a 1 MB command, a 1 MB output). Grouping, focus view, phase
// inspection and rendering all ask for the same fields on every rebuild
// and frame: they read the typed records the session decoded once per
// content (state.ToolCallInfo, state.ToolResultInfo; PERF-TUI-10). The
// accessors below keep the signatures the renderers were written
// against.

// resultDecode is a tool result's decoded content.
type resultDecode = state.ToolResultInfo

// shellData is the Bash result data a client renders
// (docs/protocol/shell.md, "Client rendering of shell calls").
type shellData = state.ShellData

// autoDecision is a tool_result's "auto_mode" object
// (docs/protocol/permissions.md, Auto mode).
type autoDecision = state.AutoDecision

// DecodeCount is the number of tool call and result decodes done so far
// (a record read again is not counted). Cost tests (PERF-GUARD-01)
// compare it before and after an operation.
func DecodeCount() int64 { return state.DecodeCount() }

// toolCall is a tool call's decoded content.
func toolCall(it *state.Item) (callID, name string, args json.RawMessage) {
	c := it.CallInfo()
	return c.CallID, c.Name, c.Args
}

// toolArg is a tool call's argument summary (toolTitle's second value),
// sanitised to one trimmed line, computed once per call: group labels ask
// for it on every frame ("Reading 3 files · calc.py").
func toolArg(call *state.Item) string {
	return call.CallInfo().ArgSummary(func(name string, args json.RawMessage) string {
		_, arg := toolTitle(name, args)
		return strings.TrimSpace(term.Sanitize(arg, term.Inline))
	})
}

// toolResult is a tool result's call id, output as shown (a refused
// call's <tool_use_error> tags taken off) and error flag.
func toolResult(it *state.Item) (callID, output string, isErr bool) {
	d := it.ResultInfo()
	return d.CallID, d.Shown, d.IsError
}

// resultExitCode is the exit code a tool result reports (nil if none).
func resultExitCode(it *state.Item) *int { return it.ResultInfo().ExitCode }

// resultOf is a tool result's decoded content. Callers only read it.
func resultOf(it *state.Item) *resultDecode { return it.ResultInfo() }

// capBytes cuts s to at most n bytes at a rune boundary, reporting
// whether it cut. Callers that show only a few rows of a text cap it
// before sanitising and wrapping, so a 1 MB argument costs no more than
// a short one.
func capBytes(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

// memoryOf is the memory activity a tool result reports (data.memory:
// read, write or search; gkNone otherwise).
func memoryOf(res *state.Item) groupKind {
	switch res.ResultInfo().Memory {
	case "read":
		return gkMemRead
	case "write":
		return gkMemWrite
	case "search":
		return gkMemSearch
	}
	return gkNone
}
