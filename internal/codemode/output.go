package codemode

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Output is the REPL tool's output record (Claude Code 2.1.346's Output
// shape: what PostToolUse hooks read as tool_response and may give back
// as updatedToolOutput).
type Output struct {
	// Code is the code that was executed.
	Code string `json:"code"`
	// Result is the return value's text ("" with no value).
	Result string `json:"result,omitempty"`
	// Stdout is what the script logged (log, self.log), one line each.
	Stdout string `json:"stdout"`
	// Stderr carries the engine's notes about the run (timers cancelled,
	// calls still running, console use).
	Stderr string `json:"stderr"`
	// Error is the error message when the code failed or was stopped.
	Error string `json:"error,omitempty"`
	// ToolsUsed are the names of the tools the script called, in first
	// call order.
	ToolsUsed []string `json:"toolsUsed,omitempty"`
	// ImagePagesFailed lists inner page-range Reads that could not be
	// shown as an image.
	ImagePagesFailed []string `json:"imagePagesFailed,omitempty"`
	// UncutOutputNote names the file with the uncut text.
	UncutOutputNote string `json:"uncutOutputNote,omitempty"`
	// RefusedCalls is the note on the calls refused while the script
	// ran, on a script that did not throw.
	RefusedCalls string `json:"refusedCalls,omitempty"`
	// Cancelled: "person" when the turn was cut, "other" when a script,
	// TaskStop or sxh cancelled it.
	Cancelled string `json:"cancelled,omitempty"`
	// Receipt: no execution output (an async eval's receipt).
	Receipt bool `json:"receipt,omitempty"`
	// Late: only an async eval's late output.
	Late bool `json:"late,omitempty"`

	// Eval is the eval's number (the asynchronous lane names it).
	Eval int `json:"eval,omitempty"`
	// Notes are lines after the element (the stop and refusal notes,
	// the tools that had completed).
	Notes []string `json:"notes,omitempty"`
	// Images and Documents are the media of inner Reads (base64).
	Images    []Media `json:"images,omitempty"`
	Documents []Media `json:"documents,omitempty"`
	// Label is the one-line summary of a failed script in the terminal
	// (ErrorLabels); "" for a script that ran to its end.
	Label string `json:"label,omitempty"`
}

// Media is a picture or a PDF an inner call returned.
type Media struct {
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// Media limits per script (Claude Code: "up to 8 pictures and 4 PDFs a
// script, and none if the script throws").
const (
	MaxImages    = 8
	MaxDocuments = 4
)

// PartLimit is about how many characters of each part of an output are
// shown (head and tail kept); TotalLimit caps the whole text.
const (
	PartLimit  = 20000
	TotalLimit = 100000
)

// Escape is Claude Code's escaping of output: &, < and > (Claude Code:
// "`&`, `<` and `>` are shown to you as `&amp;`, `&lt;` and `&gt;`").
func Escape(s string) string {
	if !strings.ContainsAny(s, "&<>") {
		return s
	}
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

// Cut keeps the head and tail of s around a marker when it is longer
// than limit characters (Claude Code's "[… N chars elided] …").
func Cut(s string, limit int) (string, bool) {
	if limit <= 0 || utf8.RuneCountInString(s) <= limit {
		return s, false
	}
	runes := []rune(s)
	head := limit * 2 / 3
	tail := limit - head
	elided := len(runes) - head - tail
	return string(runes[:head]) + "\n... [" + strconv.Itoa(elided) + " chars elided] ...\n" + string(runes[len(runes)-tail:]), true
}

// Text is the model-facing text of an output: the <repl-output> element
// (<log> lines, then <result> or <error>), then the notes. cut reports
// whether a part was cut.
func (o Output) Text() (text string, cut bool) {
	var b strings.Builder
	if o.Receipt {
		return fmt.Sprintf("(dispatched #%d)", o.Eval), false
	}
	open := "<repl-output>"
	if o.Eval > 0 {
		open = fmt.Sprintf("<repl-output eval=\"%d\">", o.Eval)
	}
	b.WriteString(open)
	b.WriteString("\n")
	if len(o.ToolsUsed) > 0 {
		b.WriteString("<tools>" + Escape(strings.Join(o.ToolsUsed, ", ")) + "</tools>\n")
	}
	part := func(tag, s string) {
		s, c := Cut(s, PartLimit)
		cut = cut || c
		b.WriteString("<" + tag + ">" + Escape(s) + "</" + tag + ">\n")
	}
	if o.Stdout != "" {
		for _, line := range strings.Split(strings.TrimRight(o.Stdout, "\n"), "\n") {
			part("log", line)
		}
	}
	if o.Error != "" {
		part("error", o.Error)
	} else if o.Result != "" {
		part("result", o.Result)
	}
	b.WriteString("</repl-output>")
	if o.Stderr != "" {
		s, c := Cut(strings.TrimRight(o.Stderr, "\n"), PartLimit)
		cut = cut || c
		b.WriteString("\n" + Escape(s))
	}
	if o.RefusedCalls != "" {
		b.WriteString("\n" + Escape(o.RefusedCalls))
	}
	for _, n := range o.Notes {
		b.WriteString("\n" + Escape(n))
	}
	if o.UncutOutputNote != "" {
		b.WriteString("\n" + o.UncutOutputNote)
	}
	out := b.String()
	if s, c := Cut(out, TotalLimit); c {
		out, cut = s, true
	}
	return out, cut
}

// EventText is the text of a background script's outcome, delivered
// after its call returned (Claude Code's <event kind="repl-eval">).
func (o Output) EventText() string {
	o.Receipt = false
	text, _ := o.Text()
	inner := strings.TrimPrefix(text, fmt.Sprintf("<repl-output eval=\"%d\">", o.Eval))
	inner = strings.Replace(inner, "</repl-output>", "", 1)
	return fmt.Sprintf("<event kind=\"repl-eval\" eval=\"%d\">", o.Eval) + inner + "</event>"
}

// StatusEvent is the line that names the scripts still running (Claude
// Code's <event kind="repl-status">).
func StatusEvent(running []int) string {
	if len(running) == 0 {
		return ""
	}
	ids := make([]string, len(running))
	for i, n := range running {
		ids[i] = "#" + strconv.Itoa(n)
	}
	return "<event kind=\"repl-status\">still running: " + strings.Join(ids, ", ") + "</event>"
}

// UncutNote is Claude Code's note on a cut output.
func UncutNote(path string) string {
	return "Part of this output was cut. The uncut text is in " + path + "."
}

// DataOutput is the key of a REPL result's output record in its
// tools.Result Data (PostToolUse hooks read it as tool_response).
const DataOutput = "repl_output"

// Record is the output record as hooks read it.
func (o Output) Record() map[string]any {
	r := map[string]any{"code": o.Code, "stdout": o.Stdout, "stderr": o.Stderr}
	if o.Error != "" {
		r["error"] = o.Error
	} else {
		r["result"] = o.Result
	}
	if len(o.ToolsUsed) > 0 {
		r["toolsUsed"] = o.ToolsUsed
	}
	if o.Receipt {
		r["dispatched"] = o.Eval
	}
	return r
}

// LostEvent is the event that answers a background script that never
// settled (Claude Code's "Lost: …" events).
func LostEvent(eval int, why string) string {
	return fmt.Sprintf("<event kind=\"repl-eval\" eval=\"%d\">", eval) + why + "</event>"
}
