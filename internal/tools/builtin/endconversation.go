package builtin

import (
	"context"
	_ "embed"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

// ToolEndConversation is Claude Code's tool that lets the model end the
// conversation for good (2.1.358 with the server flag
// tengu_umber_kestrel; captures/cc-2.1.358/flags/end-conversation.txt).
const ToolEndConversation = "EndConversation"

// EndConversationDescription is the tool's description (Claude Code
// 2.1.358's text, whole). The first call's result repeats it.
//
//go:embed endconversation.txt
var EndConversationDescription string

const endConversationSchema = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{},"additionalProperties":false}`

// EndConversationFunc runs a call for the calling session.
type EndConversationFunc func(ctx context.Context) tools.Result

// NewEndConversationTool returns the tool; run decides what a call does.
func NewEndConversationTool(run EndConversationFunc) tools.Tool {
	return &endConversationTool{run: run}
}

type endConversationTool struct{ run EndConversationFunc }

func (t *endConversationTool) Definition() tools.Definition {
	return tools.Definition{Name: ToolEndConversation, Description: EndConversationDescription,
		InputSchema: json.RawMessage(endConversationSchema), Effects: []tools.Effect{tools.EffectAgent}}
}

// Summary implements the approval summary.
func (t *endConversationTool) Summary(json.RawMessage) string { return "end this conversation" }

func (t *endConversationTool) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	return t.run(ctx), nil
}
