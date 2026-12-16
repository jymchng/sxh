package transcript

import (
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Decoding a tool call or result parses its JSON content, which may hold
// megabytes (a 1 MB command, a 1 MB output). Grouping, focus view, phase
// inspection and rendering all ask for the same decode on every rebuild,
// so decodes are memoised per item revision: Item.Rev changes whenever
// the content does. The cache is bounded and shared by all models (it is
// cleared when full; a miss only costs a decode).

type decodeKey struct {
	it  *state.Item
	rev int64
	n   int // content length: guards items whose Rev was not bumped
}

type callDecode struct {
	callID, name string
	args         json.RawMessage
}

type resultDecode struct {
	callID, output string
	isErr          bool
	exitCode       *int
	// interrupted: the call was cut short by the turn's cancellation.
	interrupted bool
	// edit is an Edit result's {path, hunks, replacements}.
	edit json.RawMessage
	// truncated: output is the model-visible excerpt; artifactID names
	// the full output (artifact.get) and fullSize its bytes.
	truncated  bool
	artifactID string
	fullSize   int64
	// shell is an Bash result's rendered data (shell.md).
	shell shellData
	// read is a Read result's summary ({type, lines, size, cells,
	// pages}) and notebook a NotebookEdit result's ({edit_mode,
	// cell_id, new_source, ...}).
	read, notebook json.RawMessage
	// auto is the auto mode classifier's decision on the call
	// ({decision: allowed|blocked, reason}; absent when a rule, a mode or
	// the user decided).
	auto autoDecision
}

// autoDecision is a tool_result's "auto_mode" object
// (docs/protocol/permissions.md, Auto mode).
type autoDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// shellData is the Bash result data a client renders
// (docs/protocol/shell.md, "Client rendering of shell calls").
type shellData struct {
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
	EditDiff *bashEditDiff `json:"bashEditDiff"`
}

// present reports whether the result carried shell data at all (older
// daemons put only the bracketed notes in the output).
func (d shellData) present() bool { return d.Cwd != "" || d.TimeoutMs > 0 }

const decodeCacheMax = 8192

var decodes = struct {
	sync.Mutex
	calls   map[decodeKey]callDecode
	results map[decodeKey]*resultDecode
	args    map[decodeKey]string
	memory  map[decodeKey]groupKind
}{calls: map[decodeKey]callDecode{}, results: map[decodeKey]*resultDecode{}, args: map[decodeKey]string{}, memory: map[decodeKey]groupKind{}}

// decodeCount counts the item decodes done (memo misses): the hook and
// frame cost tests (PERF-GUARD-01) read it to check that a path decodes
// only the items that changed.
var decodeCount atomic.Int64

// DecodeCount is the number of tool call and result decodes the
// transcript has done so far (memoised decodes are not counted again).
// Cost tests compare it before and after an operation.
func DecodeCount() int64 { return decodeCount.Load() }

func keyOf(it *state.Item) decodeKey { return decodeKey{it, it.Rev, len(it.Content)} }

// toolCall is it.ToolCall(), memoised.
func toolCall(it *state.Item) (callID, name string, args json.RawMessage) {
	k := keyOf(it)
	decodes.Lock()
	d, ok := decodes.calls[k]
	decodes.Unlock()
	if !ok {
		decodeCount.Add(1)
		d.callID, d.name, d.args = it.ToolCall()
		decodes.Lock()
		if len(decodes.calls) >= decodeCacheMax {
			clear(decodes.calls)
		}
		decodes.calls[k] = d
		decodes.Unlock()
	}
	return d.callID, d.name, d.args
}

// toolArg is a tool call's argument summary (toolTitle's second value),
// sanitised to one trimmed line and memoised: group labels ask for it on
// every frame ("Reading 3 files · calc.py").
func toolArg(call *state.Item) string {
	k := keyOf(call)
	decodes.Lock()
	a, ok := decodes.args[k]
	decodes.Unlock()
	if !ok {
		_, name, args := toolCall(call)
		_, arg := toolTitle(name, args)
		a = strings.TrimSpace(term.Sanitize(arg, term.Inline))
		decodes.Lock()
		if len(decodes.args) >= decodeCacheMax {
			clear(decodes.args)
		}
		decodes.args[k] = a
		decodes.Unlock()
	}
	return a
}

// toolResult is it.ToolResult(), memoised.
func toolResult(it *state.Item) (callID, output string, isErr bool) {
	d := resultOf(it)
	return d.callID, d.output, d.isErr
}

// resultExitCode is the exit code a tool result reports (nil if none),
// memoised with the result decode.
func resultExitCode(it *state.Item) *int { return resultOf(it).exitCode }

// resultOf is a tool result's decode, memoised per revision. The cache
// holds pointers: a hit copies nothing and allocates nothing (the decode
// target escapes to the heap). Callers only read it.
func resultOf(it *state.Item) *resultDecode {
	k := keyOf(it)
	decodes.Lock()
	d, ok := decodes.results[k]
	decodes.Unlock()
	if !ok {
		d = &resultDecode{}
		decodeCount.Add(1)
		d.callID, d.output, d.isErr = it.ToolResult()
		if d.isErr {
			// Claude Code's screen does not show the <tool_use_error>
			// tags of a refused call.
			d.output = stripToolUseError(d.output)
		}
		d.exitCode = decodeExitCode(it)
		var extra struct {
			Interrupted bool            `json:"interrupted"`
			Edit        json.RawMessage `json:"edit"`
			Read        json.RawMessage `json:"read"`
			Notebook    json.RawMessage `json:"notebook"`
			Truncated   bool            `json:"truncated"`
			AutoMode    autoDecision    `json:"auto_mode"`
			FullSize    int64           `json:"full_size"`
			Artifact    struct {
				ID string `json:"id"`
			} `json:"artifact"`
		}
		_ = json.Unmarshal(it.Content, &d.shell)
		if json.Unmarshal(it.Content, &extra) == nil {
			d.interrupted, d.edit = extra.Interrupted, extra.Edit
			d.read, d.notebook = extra.Read, extra.Notebook
			d.auto = extra.AutoMode
			d.truncated, d.fullSize, d.artifactID = extra.Truncated, extra.FullSize, extra.Artifact.ID
		}
		decodes.Lock()
		if len(decodes.results) >= decodeCacheMax {
			clear(decodes.results)
		}
		decodes.results[k] = d
		decodes.Unlock()
	}
	return d
}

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

// stripToolUseError takes off the <tool_use_error> tags around a result.
func stripToolUseError(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "<tool_use_error>") && strings.HasSuffix(t, "</tool_use_error>") {
		return strings.TrimSuffix(strings.TrimPrefix(t, "<tool_use_error>"), "</tool_use_error>")
	}
	return s
}

// memoryOf is the memory activity a tool result reports (data.memory:
// read, write or search; gkNone otherwise), memoised per item revision.
// Only that field is decoded.
func memoryOf(res *state.Item) groupKind {
	k := keyOf(res)
	decodes.Lock()
	g, ok := decodes.memory[k]
	decodes.Unlock()
	if ok {
		return g
	}
	decodeCount.Add(1)
	var r struct {
		Data   struct{ Memory string } `json:"data"`
		Output struct {
			Data struct{ Memory string } `json:"data"`
		} `json:"output"`
	}
	_ = json.Unmarshal(res.Content, &r)
	switch r.Data.Memory + r.Output.Data.Memory {
	case "read":
		g = gkMemRead
	case "write":
		g = gkMemWrite
	case "search":
		g = gkMemSearch
	default:
		g = gkNone
	}
	decodes.Lock()
	if len(decodes.memory) >= decodeCacheMax {
		clear(decodes.memory)
	}
	decodes.memory[k] = g
	decodes.Unlock()
	return g
}
