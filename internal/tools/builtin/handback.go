package builtin

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// SubagentHandback is Claude Code 2.1.339's hand-back tool: a subagent of
// an interactive session delivers its final report to the agent that
// spawned it by calling it, and the call ends its run. The texts are
// Claude Code's (its tool definition as a session that has the tool
// shows it; the bundle's strings).
const (
	ToolSubagentHandback = "SubagentHandback"

	handbackDescription = "Deliver your final report to the agent that spawned you (your caller). Use it once, for that hand-off only: when your work is complete, call SubagentHandback({message: <your full report>}). The call ends your run, so do everything else first and put everything your caller needs in that one report. It is not a messaging channel: do not use it for progress updates or questions.\n\nOnly a report delivered through SubagentHandback reaches your caller; plain text you write at the end of your run is NOT delivered. There is no recipient parameter: the report can only go to your caller."
	handbackSchema      = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"message":{"description":"Your full report for your caller","type":"string"}},"required":["message"],"additionalProperties":false}`
)

// HandbackFunc delivers a report; it returns the tool's result.
type HandbackFunc func(ctx context.Context, message string) tools.Result

// NewHandbackTool builds the SubagentHandback tool.
func NewHandbackTool(run HandbackFunc) tools.Tool { return &handbackTool{run: run} }

type handbackTool struct{ run HandbackFunc }

func (t *handbackTool) Definition() tools.Definition {
	return tools.Definition{Name: ToolSubagentHandback, Description: handbackDescription,
		InputSchema: json.RawMessage(handbackSchema), Effects: []tools.Effect{tools.EffectAgent}}
}

// Summary implements the approval summary.
func (t *handbackTool) Summary(json.RawMessage) string { return "hand the final report to the caller" }

func (t *handbackTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Message *string `json:"message"`
	}
	if err := json.Unmarshal(input, &in); err != nil || in.Message == nil {
		return tools.Result{Output: "InputValidationError: SubagentHandback failed: the required parameter `message` is missing", IsError: true, NotRun: true}, nil
	}
	if strings.TrimSpace(*in.Message) == "" {
		return tools.Result{Output: "InputValidationError: SubagentHandback failed: `message` is empty: write your full report in it", IsError: true, NotRun: true}, nil
	}
	return t.run(ctx, *in.Message), nil
}
