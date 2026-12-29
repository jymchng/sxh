package builtin

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

// ToolMarkChapter is Claude Code's chapter marker, offered with
// CLAUDE_CODE_ENABLE_CHAPTERS (2.1.358, live, parity runs
// oddcli2/chapters-on and chapters-tui; captures/cc-2.1.358/
// requests-round3/chapters.txt). The call changes nothing: its result
// is MarkChapterDone, and the terminal draws no row for it (the divider
// and the table of contents its description names belong to Claude
// Code's other hosts).
const ToolMarkChapter = "MarkChapter"

// MarkChapterDescription is the tool's description (Claude Code
// 2.1.358's text, whole).
const MarkChapterDescription = "Mark the start of a new chapter in this session.\n\n" +
	"Call this when the work shifts to a meaningfully different phase \u2014 e.g. after finishing exploration and starting implementation, after a fix lands and you move to verification, or when the user pivots to an unrelated request. The user sees a divider in the transcript and a floating table of contents for jumping between chapters.\n\n" +
	"Use sparingly: a chapter should cover a coherent stretch of work, not every tool call. A typical session has 3\u20138 chapters. Do not mark a chapter for the very first message \u2014 the session start is implicit.\n\n" +
	"The title is a short noun phrase (\"Codebase exploration\", \"Auth bug fix\", \"Test verification\"), not a sentence."

// MarkChapterDone is the result of a call.
const MarkChapterDone = "Chapter marked. Continue your current work."

const markChapterSchema = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"title":{"description":"Short noun-phrase title for the chapter (under 40 chars). Shown in the table of contents.","type":"string"},"summary":{"description":"Optional one-line summary of what this chapter covers. Shown on hover in the table of contents.","type":"string"}},"required":["title"],"additionalProperties":false}`

// NewMarkChapterTool returns the tool.
func NewMarkChapterTool() tools.Tool { return markChapterTool{} }

type markChapterTool struct{}

func (markChapterTool) Definition() tools.Definition {
	return tools.Definition{Name: ToolMarkChapter, Description: MarkChapterDescription,
		InputSchema: json.RawMessage(markChapterSchema), Effects: []tools.Effect{tools.EffectRead}, Instant: true}
}

// Summary implements the approval summary.
func (markChapterTool) Summary(json.RawMessage) string { return "mark a chapter" }

func (markChapterTool) Execute(context.Context, json.RawMessage) (tools.Result, error) {
	// A title longer than the 40 characters the schema asks for is
	// taken as it is, and the result carries no data (live: the
	// stream's tool_use_result is {}).
	return tools.Result{Output: MarkChapterDone, Data: map[string]any{}}, nil
}
