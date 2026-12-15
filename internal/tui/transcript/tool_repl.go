package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Code Mode's REPL (CODEMODE-12): in the conversation the user sees the
// tool calls a script makes, drawn as ordinary rows, and not the code.
// The transcript view (ctrl+o) shows each script as a "Code" row with
// its description and its code. A script that failed shows its one-line
// error label in the conversation; one stopped by Esc leaves the
// "Interrupted" row to the call it stopped.
func init() {
	RegisterTool(codemode.ToolName, ToolRenderer{
		Title:       "Code",
		Arg:         func(a json.RawMessage) string { return argString(a, "description") },
		BriefHidden: true,
		BriefShow: func(s *state.Session, call *state.Item) bool {
			id, _, _ := toolCall(call)
			return replLabel(s.ToolResult(id)) != ""
		},
		WholeAlways: true,
		Whole:       replWhole,
		Body:        replBody,
	})
	RegisterTool(codemode.PollTool, ToolRenderer{
		Title:    "Poll",
		TitleFor: func(json.RawMessage) string { return codemode.PollRowRunning },
	})
}

// replView is the code_mode object of a REPL result.
type replView struct {
	Code      string `json:"code"`
	Label     string `json:"label"`
	Cancelled string `json:"cancelled"`
	Eval      int    `json:"eval"`
}

func replOf(result *state.Item) (replView, bool) {
	var c struct {
		CodeMode *replView `json:"code_mode"`
	}
	if result == nil || json.Unmarshal(result.Content, &c) != nil || c.CodeMode == nil {
		return replView{}, false
	}
	return *c.CodeMode, true
}

// replLabel is the error label of a failed script ("" when it did not
// fail, or Esc stopped it).
func replLabel(result *state.Item) string {
	v, ok := replOf(result)
	if !ok || v.Cancelled == "person" {
		return ""
	}
	if _, _, isErr := result.ToolResult(); !isErr {
		return ""
	}
	return v.Label
}

// replWhole draws a failed script in the conversation: the Code row and
// its label in place of the red error.
func replWhole(call, result *state.Item, c RenderCtx) []string {
	if c.O.Detailed {
		return nil
	}
	label := replLabel(result)
	if label == "" {
		return []string{}
	}
	v := inspectTool(c.S, call)
	rows := toolHeader(v, c)
	rows = append(rows, resultBlock([]sline{{tokSpan(c.O.Theme, theme.Error, term.Sanitize(label, term.Inline))}}, c)...)
	return fitLines(rows, c.W)
}

// replBody is the script's code under its Code row (ctrl+o).
func replBody(call, result *state.Item, c RenderCtx) []string {
	var in struct {
		Code string `json:"code"`
	}
	_, _, args := toolCall(call)
	_ = json.Unmarshal(args, &in)
	if strings.TrimSpace(in.Code) == "" {
		return nil
	}
	var rows []sline
	for _, l := range strings.Split(strings.TrimRight(term.Sanitize(in.Code, term.ToolOutput), "\n"), "\n") {
		rows = append(rows, sline{tokSpan(c.O.Theme, theme.Subtle, l)})
	}
	rows = resultBlock(rows, c)
	if _, out, _ := result.ToolResult(); out != "" {
		for _, l := range strings.Split(strings.TrimRight(term.Sanitize(out, term.ToolOutput), "\n"), "\n") {
			rows = append(rows, sline{plainSpan("     " + l)})
		}
	}
	return fitLines(rows, c.W)
}
