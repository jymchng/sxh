package extmodule

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/hooks"
)

// recordHookDenial lists a hook's denial of a tool call in Recently
// blocked (PERM-14): a durable permission.blocked {source: "hook",
// hook_event, command, tool, reason, …} beside the policy's own blocks.
func (m *Module) recordHookDenial(sessionID, turnID, callID, tool, event_ string, res hooks.Result) {
	if sessionID == "" || !res.Blocked {
		return
	}
	command, reason := "", res.Reason
	for _, o := range res.Outcomes {
		if o.Blocked {
			command, reason = clipText(o.Hook.Label(), maxEventCommand), o.Message
			break
		}
	}
	payload := map[string]any{
		"session_id": sessionID, "turn_id": turnID, "call_id": callID,
		"tool": tool, "reason": reason, "source": "hook",
		"hook_event": event_, "command": command,
	}
	if err := m.app.Events().Durable(context.Background(), sessionID, event.PermissionBlocked, payload); err != nil {
		m.app.Logger().Warn("extensions: hook denial not recorded", "err", err)
	}
}
