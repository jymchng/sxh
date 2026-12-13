package application

// prompt.attachment (docs/mods/api-surface.md; d.ts PromptAttachmentInput):
// once per message the engine injects for the model on its own (a
// reminder, a mode transition, a listing), before its row is stored.
// next(e) resolves {text}; a hook rewrites the text or answers
// {text: null} to leave the message out of the request.

import (
	"context"

	"github.com/sxh-io/sxh/internal/jsrt"
	modev "github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// attachmentTypes are sxh's notice kinds as Claude Code names its
// attachments; a kind not listed keeps its own name.
var attachmentTypes = map[string]string{
	NoticeAgentTypes:      "agent_listing_delta",
	"deferred_tools":      "deferred_tools_delta",
	"mcp_instructions":    "mcp_instructions_delta",
	"skills":              "skill_listing",
	"plan_mode":           "plan_mode",
	"output_style":        "output_style",
	"date":                "date_change",
	"nested_memory":       "nested_memory",
	NoticeChangedFiles:    "edited_text_file",
	"task_reminder":       "todo_reminder",
	"hook_session_start":  "hook_additional_context",
	"hook_subagent_start": "hook_additional_context",
}

// attachmentOrigin is who authored a notice's text.
func attachmentOrigin(kind string) *jsrt.Object {
	switch kind {
	case "hook_session_start":
		return jsrt.NewObject("kind", "hook", "event", "SessionStart")
	case "hook_subagent_start":
		return jsrt.NewObject("kind", "hook", "event", "SubagentStart")
	}
	return jsrt.NewObject("kind", "engine")
}

// noticeFilter raises prompt.attachment for one notice.
func (m *modsModule) noticeFilter(ctx context.Context, info agent.TurnInfo, kind, text string) string {
	// The notices come before the turn's first model call: the mods
	// load now if they have not yet (the call would load them).
	r, agentID := m.s.modRoot(ctx, info.SessionID, true)
	if r == nil || r.h == nil || !r.h.Hooked("prompt.attachment") {
		return text
	}
	typ := attachmentTypes[kind]
	if typ == "" {
		typ = kind
	}
	e := modev.PromptAttachment(typ, text, map[string]any{"origin": attachmentOrigin(kind)})
	if agentID != "" {
		e.Set("agentId", agentID)
	}
	res, err := r.h.Dispatch(ctx, host.Event{Name: "prompt.attachment", Input: e, AgentID: agentID,
		Core: func(_ context.Context, e host.Value) (host.Value, error) {
			return jsrt.NewObject("text", jsrt.StringField(e, "text")), nil
		}})
	if err != nil {
		return text
	}
	v, ok := jsrt.Field(res, "text")
	if !ok {
		return text
	}
	if s, isStr := v.(string); isStr {
		return s
	}
	return "" // null: left out
}
