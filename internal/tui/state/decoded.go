package state

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/toolnames"
)

// Decoded item model (PERF-TUI-10). A tool call or result is JSON that
// may hold megabytes (a 1 MB command, a 1 MB output). It is decoded once
// per content into a typed record kept on the item itself: the mirror
// decodes it when the item arrives (upsertItem), and every reader (the
// transcript's grouping, phases and renderers, the app's features) reads
// the fields. An item's content is never changed in place (an update
// stores a new slice), so the record is valid while the content's first
// byte and length are those it was decoded from; a revision bump without
// new content (live output, an approval) keeps it. Nothing is global: a
// record lives and dies with its item.

// ToolCallInfo is a tool_call item's decoded content. A call stored by
// sxh 0.1.34 or earlier under a snake_case tool name comes back under
// today's name with today's input fields, so that old sessions render as
// new ones.
type ToolCallInfo struct {
	CallID string
	Name   string
	Args   json.RawMessage

	// argSummary memoises ArgSummary.
	argSummary *string
}

// ArgSummary returns fn(Name, Args), computed once per record: the
// transcript's one-line argument summary, which group labels ask for on
// every frame. The first caller's fn defines it (there is one).
func (c *ToolCallInfo) ArgSummary(fn func(name string, args json.RawMessage) string) string {
	if c.argSummary == nil {
		s := fn(c.Name, c.Args)
		c.argSummary = &s
	}
	return *c.argSummary
}

// AutoDecision is a tool_result's "auto_mode" object: the auto mode
// classifier's decision on the call ({decision: allowed|blocked, reason};
// absent when a rule, a mode or the user decided).
type AutoDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// ShellData is the Bash result data a client renders
// (docs/protocol/shell.md, "Client rendering of shell calls").
type ShellData struct {
	Cwd            string   `json:"cwd"`
	CwdReset       bool     `json:"cwd_reset"`
	TimedOut       bool     `json:"timed_out"`
	TimeoutMs      int64    `json:"timeout_ms"`
	TimeoutClamped bool     `json:"timeout_clamped"`
	Sandboxed      bool     `json:"sandboxed"`
	BlockedHosts   []string `json:"sandbox_blocked_hosts"`
	SandboxNote    string   `json:"sandbox_note"`
	OutputBytes    int64    `json:"output_bytes"`
	OutputFile     string   `json:"output_file"`
	// ExitNote says what an exit code that is no failure means ("No
	// matches found" for exit code 1 of grep).
	ExitNote string `json:"return_code_interpretation"`
	// EditDiff is the files the command changed (bashEditDiffEnabled).
	EditDiff *BashEditDiff `json:"bashEditDiff"`
}

// Present reports whether the result carried shell data at all (older
// daemons put only the bracketed notes in the output).
func (d ShellData) Present() bool { return d.Cwd != "" || d.TimeoutMs > 0 }

// BashEditDiff is a Bash result's file-change view (Claude Code's
// bashEditDiff): the files a command changed, with their hunks.
type BashEditDiff struct {
	Files []struct {
		FilePath string `json:"filePath"`
		Hunks    []struct {
			OldStart int      `json:"oldStart"`
			NewStart int      `json:"newStart"`
			Lines    []string `json:"lines"`
		} `json:"hunks"`
		Created bool `json:"created"`
		Deleted bool `json:"deleted"`
	} `json:"files"`
	MoreFiles    int      `json:"moreFiles"`
	ChangedFiles []string `json:"changedFiles"`
	DeletedFiles []string `json:"deletedFiles"`
	Unavailable  bool     `json:"unavailable"`
	// Shared: another command ran in the repository at the same time.
	Shared bool `json:"shared"`
	// Skipped: no diff was taken for this git command.
	Skipped bool `json:"skipped"`
}

// ToolResultInfo is a tool_result item's decoded content.
type ToolResultInfo struct {
	CallID string
	// Output is the model-visible output: the excerpt when Truncated.
	// Today's daemon nests it as {output:{output,is_error}}; newer daemons
	// store a string (contract D22). Both are accepted.
	Output  string
	IsError bool
	// Shown is Output as Claude Code's screen shows it: a refused call's
	// <tool_use_error> tags taken off; the result of an MCP tool with an
	// image as its texts, `[Image]` and `[Image: source: <file>]`.
	Shown string
	// Blocks are the parts of Shown for such an image result, in order
	// (the detailed view draws each as a result of its own).
	Blocks []string
	// ExitCode is the optional exit_code (top level or in the output).
	ExitCode *int
	// Interrupted: the call was cut short by the turn's cancellation.
	Interrupted bool
	// Refused: the call was refused before it ran, "permission" or
	// "hook" (the item's refused, feature tool_result_refused).
	Refused string
	// Truncated: Output is an excerpt; ArtifactID names the full output
	// (artifact.get) and FullSize its bytes.
	Truncated  bool
	ArtifactID string
	FullSize   int64
	// Memory is the memory activity the result reports (data.memory:
	// read, write or search; "" otherwise).
	Memory string
	// Edit is an Edit result's {path, hunks, replacements}; Read a Read
	// result's summary ({type, lines, size, cells, pages}); Notebook a
	// NotebookEdit result's ({edit_mode, cell_id, new_source, ...}).
	Edit, Read, Notebook json.RawMessage
	// SkillTools is the number of tools a loaded skill allows.
	SkillTools int
	// Auto is the auto mode classifier's decision.
	Auto AutoDecision
	// Shell is a Bash result's rendered data.
	Shell ShellData
}

// itemDecoded holds an item's records for one content.
type itemDecoded struct {
	p      *byte
	n      int
	call   *ToolCallInfo
	result *ToolResultInfo
}

var decodeCount atomic.Int64

// DecodeCount is the number of tool call and result decodes done so far
// (a record read again is not counted). Cost tests (PERF-GUARD-01)
// compare it before and after an operation.
func DecodeCount() int64 { return decodeCount.Load() }

func (it *Item) decoded() *itemDecoded {
	var p *byte
	if len(it.Content) > 0 {
		p = &it.Content[0]
	}
	if d := it.dec; d != nil && d.p == p && d.n == len(it.Content) {
		return d
	}
	it.dec = &itemDecoded{p: p, n: len(it.Content)}
	return it.dec
}

// CallInfo returns a tool_call item's decoded content. Callers only read
// it.
func (it *Item) CallInfo() *ToolCallInfo {
	d := it.decoded()
	if d.call == nil {
		d.call = decodeCall(it.Content)
	}
	return d.call
}

// ResultInfo returns a tool_result item's decoded content. Callers only
// read it.
func (it *Item) ResultInfo() *ToolResultInfo {
	d := it.decoded()
	if d.result == nil {
		d.result = decodeResult(it.Content)
	}
	return d.result
}

// decodeEager decodes a tool item when it arrives, so that readers on
// every frame only read fields.
func (it *Item) decodeEager() {
	switch it.Type {
	case ItemToolCall:
		it.CallInfo()
	case ItemToolResult:
		it.ResultInfo()
	}
}

var emptyCall = &ToolCallInfo{}

func decodeCall(content json.RawMessage) *ToolCallInfo {
	if len(content) == 0 {
		return emptyCall
	}
	decodeCount.Add(1)
	var c struct {
		CallID    string          `json:"call_id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	_ = json.Unmarshal(content, &c)
	return &ToolCallInfo{CallID: c.CallID, Name: toolnames.Current(c.Name), Args: toolnames.CurrentInput(c.Name, c.Arguments)}
}

// resultFields is every field of a tool result in one struct: one pass
// over the content when it decodes without an error. Otherwise each
// group of fields is decoded alone, as before PERF-TUI-10 (a field of
// the wrong type spoils only its own group).
type resultFields struct {
	CallID   string          `json:"call_id"`
	Output   json.RawMessage `json:"output"`
	IsError  bool            `json:"is_error"`
	ExitCode *int            `json:"exit_code"`
	Data     struct {
		Memory string `json:"memory"`
	} `json:"data"`
	resultExtras
	ShellData
}

type resultExtras struct {
	Interrupted bool            `json:"interrupted"`
	Refused     string          `json:"refused"`
	Edit        json.RawMessage `json:"edit"`
	Read        json.RawMessage `json:"read"`
	Notebook    json.RawMessage `json:"notebook"`
	SkillTools  int             `json:"skill_tools"`
	Truncated   bool            `json:"truncated"`
	AutoMode    AutoDecision    `json:"auto_mode"`
	FullSize    int64           `json:"full_size"`
	Artifact    struct {
		ID string `json:"id"`
	} `json:"artifact"`
	// Parts: the result's content when it holds more than text (an MCP
	// tool's image); only the kinds and the texts are read.
	Parts []resultPart `json:"parts"`
}

type resultPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// omittedImageLine is the line the result's text has in place of an
// image ("[image image/png, 96 base64 bytes omitted]").
var omittedImageLine = regexp.MustCompile(`(?m)^\[image [^\]\n]*, \d+ base64 bytes omitted\]\n?`)

// imageShown is the output of an MCP result with an image as Claude
// Code 2.1.358 shows it (live): the texts, `[Image]` for each image, and
// the `[Image: source: <file>]` text that follows an image the daemon
// saved (it is in the parts only then). "" when the parts hold no image
// or the text names none. One entry per part.
func imageShown(output string, parts []resultPart) []string {
	if !omittedImageLine.MatchString(output) {
		return nil
	}
	var rows []string
	images := 0
	for _, p := range parts {
		switch p.Type {
		case "image":
			images++
			rows = append(rows, "[Image]")
		case "text":
			if t := strings.TrimRight(omittedImageLine.ReplaceAllString(p.Text, ""), "\n"); t != "" {
				rows = append(rows, t)
			}
		}
	}
	if images == 0 {
		return nil
	}
	return rows
}

func (r *ToolResultInfo) setExtras(x *resultExtras) {
	r.Interrupted, r.Edit, r.Read, r.Notebook = x.Interrupted, x.Edit, x.Read, x.Notebook
	r.Refused = x.Refused
	r.Auto, r.SkillTools = x.AutoMode, x.SkillTools
	r.Truncated, r.FullSize, r.ArtifactID = x.Truncated, x.FullSize, x.Artifact.ID
}

func decodeResult(content json.RawMessage) *ToolResultInfo {
	decodeCount.Add(1)
	r := &ToolResultInfo{}
	var parts []resultPart
	var all resultFields
	if json.Unmarshal(content, &all) == nil {
		out, nestedErr := decodeOutput(all.Output)
		r.CallID, r.Output, r.IsError = all.CallID, out, all.IsError || nestedErr
		r.ExitCode = all.ExitCode
		if r.ExitCode == nil && len(all.Output) > 0 {
			var o struct {
				ExitCode *int `json:"exit_code"`
			}
			if json.Unmarshal(all.Output, &o) == nil {
				r.ExitCode = o.ExitCode
			}
		}
		r.Memory = all.Data.Memory + outputMemory(all.Output)
		r.setExtras(&all.resultExtras)
		r.Shell = all.ShellData
		parts = all.Parts
	} else {
		r.CallID, r.Output, r.IsError = decodeToolResult(content)
		r.ExitCode = decodeExitCode(content)
		r.Memory = decodeMemory(content)
		_ = json.Unmarshal(content, &r.Shell)
		var x resultExtras
		if json.Unmarshal(content, &x) == nil {
			r.setExtras(&x)
			parts = x.Parts
		}
	}
	r.Shown = r.Output
	if r.IsError {
		r.Shown = stripToolUseError(r.Output)
	} else if blocks := imageShown(r.Output, parts); blocks != nil {
		r.Shown, r.Blocks = strings.Join(blocks, "\n"), blocks
	}
	return r
}

// outputMemory is data.memory inside a nested output object.
func outputMemory(raw json.RawMessage) string {
	if len(raw) == 0 || raw[0] != '{' {
		return ""
	}
	var o struct {
		Data struct {
			Memory string `json:"memory"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &o)
	return o.Data.Memory
}

func decodeToolResult(content json.RawMessage) (callID, output string, isError bool) {
	var c struct {
		CallID  string          `json:"call_id"`
		Output  json.RawMessage `json:"output"`
		IsError bool            `json:"is_error"`
	}
	_ = json.Unmarshal(content, &c)
	out, nestedErr := decodeOutput(c.Output)
	return c.CallID, out, c.IsError || nestedErr
}

// decodeExitCode reads the optional exit_code of a tool_result.
func decodeExitCode(content json.RawMessage) *int {
	var c struct {
		ExitCode *int `json:"exit_code"`
		Output   struct {
			ExitCode *int `json:"exit_code"`
		} `json:"output"`
	}
	if json.Unmarshal(content, &c) != nil {
		var flat struct {
			ExitCode *int `json:"exit_code"`
		}
		if json.Unmarshal(content, &flat) == nil {
			return flat.ExitCode
		}
		return nil
	}
	if c.ExitCode != nil {
		return c.ExitCode
	}
	return c.Output.ExitCode
}

func decodeMemory(content json.RawMessage) string {
	var r struct {
		Data struct {
			Memory string `json:"memory"`
		} `json:"data"`
		Output struct {
			Data struct {
				Memory string `json:"memory"`
			} `json:"data"`
		} `json:"output"`
	}
	_ = json.Unmarshal(content, &r)
	return r.Data.Memory + r.Output.Data.Memory
}

// stripToolUseError takes off the <tool_use_error> tags around a result.
func stripToolUseError(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "<tool_use_error>") && strings.HasSuffix(t, "</tool_use_error>") {
		return strings.TrimSuffix(strings.TrimPrefix(t, "<tool_use_error>"), "</tool_use_error>")
	}
	return s
}
