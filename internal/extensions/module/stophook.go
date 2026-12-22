package extmodule

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Stop hooks that block (EXT-01): as in Claude Code, a Stop hook that
// exits 2 (or answers {"decision": "block", "reason": …}) keeps the agent
// working. The turn has already ended in sxh's loop, so the feedback is
// sent as the session's next input (source system, turn metadata
// stop_hook_blocks), and that turn's Stop hooks get stop_hook_active: true.
// After SXH_STOP_HOOK_BLOCK_CAP or CLAUDE_CODE_STOP_HOOK_BLOCK_CAP (default
// 8; the SXH_ name wins) consecutive blocks the block is overridden and the session is
// told why.

// MetaStopHook marks a turn started by a blocking Stop hook; its value
// is the number of consecutive blocks that led to it.
const MetaStopHook = "stop_hook_blocks"

// defaultStopHookCap is Claude Code's default cap.
const defaultStopHookCap = 8

// stopHookCap is the number of consecutive blocks honoured (0 or less:
// no cap).
func stopHookCap() int {
	if v := strings.TrimSpace(envx.Get("CLAUDE_CODE_STOP_HOOK_BLOCK_CAP")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return defaultStopHookCap
}

// stopChain reports whether the turn was started by a blocking Stop
// hook (Claude Code's stop_hook_active) and how many blocks in a row led
// to it. It reads the turn's metadata, so it holds across restarts.
func (m *Module) stopChain(ctx context.Context, turnID string) (active bool, blocks int) {
	tr, err := m.app.TurnLookup(ctx, turnID)
	if err != nil || tr.Metadata[MetaStopHook] == "" {
		return false, 0
	}
	n, _ := strconv.Atoi(tr.Metadata[MetaStopHook])
	return true, n
}

// stopFeedback is the input that continues the session: Claude Code's
// "Stop hook feedback:" with each blocking hook's command and message.
func stopFeedback(res hooks.Result) string { return hookFeedback(hooks.Stop, res) }

// hookFeedback is Claude Code's "<event> hook feedback:" input.
func hookFeedback(event string, res hooks.Result) string {
	var lines []string
	for _, o := range res.Outcomes {
		if o.Blocked {
			msg := strings.TrimSpace(o.Message)
			if msg == "" {
				msg = "No stderr output"
			}
			lines = append(lines, fmt.Sprintf("[%s]: %s", o.Hook.Command, msg))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, res.Reason)
	}
	return event + " hook feedback:\n" + strings.Join(lines, "\n")
}

// stopPrevented reports a Stop hook that answered continue: false:
// Claude Code then ends the turn ("Stop hook prevented continuation")
// whatever the other hooks said.
func stopPrevented(res hooks.Result) bool {
	for _, o := range res.Outcomes {
		if o.Stopped {
			return true
		}
	}
	return false
}

// afterStop continues the session when its Stop hooks blocked a turn
// that completed (a cancelled or failed turn is never continued).
// prior is the number of blocks that led to this turn. The input is
// queued from a goroutine: the turn's session is still busy ending it.
func (m *Module) afterStop(ctx context.Context, sessionID, turnID string, res hooks.Result, ended error, prior int) {
	if !res.Blocked || ended != nil || stopPrevented(res) || m.app.StructuredGiven(turnID) {
		return
	}
	n := prior + 1
	ctx = context.WithoutCancel(ctx)
	if m.stopCapReached(ctx, sessionID, turnID, n) {
		return
	}
	input := stopFeedback(res)
	go func() {
		_, err := m.app.EnqueueInput(ctx, sessionID, input, application.SourceSystem,
			map[string]string{MetaStopHook: strconv.Itoa(n), "stop_hook_after_turn": turnID})
		if err != nil {
			m.app.Logger().Warn("hooks: continue after a blocking Stop hook", "session", sessionID, "err", err)
		}
	}()
}

// afterSubagentStop continues a subagent whose SubagentStop hooks
// blocked a turn that completed: the hook's reason is the child's next
// input and the run stays open, so the parent gets the result of the
// continued turn (Claude Code: a blocking SubagentStop hook makes the
// subagent continue). Same block cap as Stop hooks.
func (m *Module) afterSubagentStop(ctx context.Context, childID, turnID string, res hooks.Result, ended error, prior int) {
	if !res.Blocked || ended != nil || stopPrevented(res) || m.app.StructuredGiven(turnID) {
		return
	}
	n := prior + 1
	ctx = context.WithoutCancel(ctx)
	if m.stopCapReached(ctx, childID, turnID, n) {
		return
	}
	err := m.app.Agents().ContinueRun(ctx, childID, turnID, hookFeedback(hooks.SubagentStop, res),
		map[string]string{MetaStopHook: strconv.Itoa(n), "stop_hook_after_turn": turnID})
	if err != nil {
		m.app.Logger().Warn("hooks: continue after a blocking SubagentStop hook", "session", childID, "err", err)
	}
}

// teammateIdle runs TeammateIdle hooks when an agent-team teammate's
// turn completed (AGENT-16): exit code 2 keeps the teammate working,
// the hook's message as its next input (Claude Code 2.1.339);
// continue: false ends it ("TeammateIdle hook prevented continuation").
func (m *Module) teammateIdle(ctx context.Context, snap *snapshot, end agent.TurnEnd) {
	if end.Err != nil || m.app.Agents() == nil {
		return
	}
	team, name, ok := m.app.Agents().TeammateOf(ctx, end.SessionID)
	if !ok || len(hooks.Select(snap.hooks, hooks.TeammateIdle, "")) == 0 {
		return
	}
	_, prior := m.stopChain(ctx, end.TurnID)
	res := m.run(ctx, snap, hookRun{log: end.SessionID, turnID: end.TurnID},
		hooks.TeammateIdle, "", snap.workspace, hooks.Payload{
			SessionID: end.SessionID, TurnID: end.TurnID, TeammateName: name, TeamName: team,
		})
	if !res.Blocked || stopPrevented(res) {
		return
	}
	n := prior + 1
	ctx = context.WithoutCancel(ctx)
	if m.stopCapReached(ctx, end.SessionID, end.TurnID, n) {
		return
	}
	err := m.app.Agents().ContinueRun(ctx, end.SessionID, end.TurnID, hookFeedback(hooks.TeammateIdle, res),
		map[string]string{MetaStopHook: strconv.Itoa(n), "stop_hook_after_turn": end.TurnID})
	if err != nil {
		m.app.Logger().Warn("hooks: continue after a blocking TeammateIdle hook", "session", end.SessionID, "err", err)
	}
}

// stopCapReached overrides the n-th consecutive block past the cap
// (durable hook.stop_overridden) and reports it.
func (m *Module) stopCapReached(ctx context.Context, sessionID, turnID string, n int) bool {
	if limit := stopHookCap(); limit > 0 && n > limit {
		msg := fmt.Sprintf("A hook blocked the turn from ending %d consecutive times\u2014overriding and ending turn. "+
			"For Stop/SubagentStop hooks, check stop_hook_active in the input and return success while it's true. "+
			"Set SXH_STOP_HOOK_BLOCK_CAP (or CLAUDE_CODE_STOP_HOOK_BLOCK_CAP) to raise this limit.", n)
		_ = m.app.Events().Durable(ctx, sessionID, EventHookStopOverridden, map[string]any{
			"turn_id": turnID, "blocks": n, "message": msg,
		})
		return true
	}
	return false
}

// handbackReporter is the agents module's view of a subagent's
// SubagentHandback report (application.AgentsModule.HandbackReport).
type handbackReporter interface {
	HandbackReport(ctx context.Context, childID string) (report string, ok bool)
}

// handbackReport is the report a subagent delivered through
// SubagentHandback in its current run (ok is false for a subagent that
// reports with its final text, and before any report).
func (m *Module) handbackReport(ctx context.Context, childID string) (string, bool) {
	var ag any = m.app.Agents()
	if r, ok := ag.(handbackReporter); ok && m.app.Agents() != nil {
		return r.HandbackReport(ctx, childID)
	}
	return "", false
}
