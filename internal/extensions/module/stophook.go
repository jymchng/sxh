package extmodule

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/hookfeedback"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tasks"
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

// metaStopErrors holds the "Stop hook blocking error from command" lines
// the turn's first request announces (a JSON list of strings).
const metaStopErrors = "stop_hook_errors"

// stopHookCap is the number of consecutive blocks honoured (0 or less:
// no cap).
func stopHookCap() int { return application.StopBlockCap(nil) }

// stopChain reports whether the turn was started by a blocking Stop
// hook (Claude Code's stop_hook_active) and how many blocks in a row led
// to it: a turn that made a tool call starts the count anew (Claude Code
// 2.1.354, probe of 2026-12-22: 300 blocks of turns that each ran a
// command, none overridden). It reads the turn's metadata, so it holds
// across restarts.
func (m *Module) stopChain(ctx context.Context, turnID string) (active bool, blocks int) {
	tr, err := m.app.TurnLookup(ctx, turnID)
	if err != nil || tr.Metadata[MetaStopHook] == "" {
		return false, 0
	}
	if m.app.TurnUsedTools(ctx, tr.SessionID, turnID) {
		return true, 0
	}
	n, _ := strconv.Atoi(tr.Metadata[MetaStopHook])
	return true, n
}

// stopFeedback is what continues a session, or a subagent, that a Stop or
// SubagentStop hook blocked, as Claude Code 2.1.354 words it (both say
// "Stop hook feedback:"): one block for each blocking hook, in the
// reminder that says whose words these are. A hook that exits 2 is named
// with its stderr, a prompt or agent hook with its prompt; a JSON answer
// ({"decision": "block", "reason": …}) gives its reason alone, and errs
// has a line of it that names the command, for the turn's announcements.
func stopFeedback(res hooks.Result) (blocks, errs []string) { return eventFeedback(hooks.Stop, res) }

// eventFeedback is stopFeedback under the event's own name: Claude Code
// builds a blocking Stop, TeammateIdle, TaskCreated and TaskCompleted
// hook's message alike, as "<event> hook feedback:\n" and the hook's
// error (2.1.337 bundle: rEs, used by Jdo and nCa), and gives it to the
// model as hook text.
func eventFeedback(event string, res hooks.Result) (blocks, errs []string) {
	add := func(text string) {
		blocks = append(blocks, hookfeedback.Reminder(event+" hook feedback:\n"+text))
	}
	for _, o := range res.Outcomes {
		if !o.Blocked {
			continue
		}
		msg := strings.TrimSpace(o.Message)
		switch typ := o.Hook.TypeOf(); {
		case typ == config.HookPrompt || typ == config.HookAgent:
			add("[" + o.Hook.Prompt + "]: " + msg)
		case o.JSON && msg != "":
			add(msg)
			errs = append(errs, event+" hook blocking error from command: \""+o.Hook.Label()+"\": "+msg)
		case msg == "":
			add("[" + o.Hook.Label() + "]: No stderr output")
		default:
			// The hook's stderr as it wrote it, its last line break kept.
			if strings.HasSuffix(o.Stderr, "\n") {
				msg += "\n"
			}
			add("[" + o.Hook.Label() + "]: " + msg)
		}
	}
	if len(blocks) == 0 {
		add(res.Reason)
	}
	for i := range blocks[:len(blocks)-1] {
		blocks[i] += "\n"
	}
	return blocks, errs
}

// stopMeta is the metadata of the turn that continues after the n-th
// block in a row.
func stopMeta(n int, turnID string, blocks, errs []string) map[string]string {
	meta := map[string]string{MetaStopHook: strconv.Itoa(n), "stop_hook_after_turn": turnID}
	if len(blocks) > 1 {
		raw, _ := json.Marshal(blocks)
		meta[turn.MetaInputBlocks] = string(raw)
	}
	if len(errs) > 0 {
		raw, _ := json.Marshal(errs)
		meta[metaStopErrors] = string(raw)
	}
	return meta
}

// stopErrors are the announcement lines of a turn stopMeta made.
func stopErrors(meta map[string]string) (errs []string) {
	_ = json.Unmarshal([]byte(meta[metaStopErrors]), &errs)
	return errs
}

// stopHookInput is the Stop event's JSON for a turn of a session (the
// /goal check, a Stop prompt hook of Claude Code's, judges it).
func (m *Module) stopHookInput(ctx context.Context, sessionID, turnID, lastMessage string, active bool) string {
	tasks, schedules := m.stopHookWork(ctx, sessionID)
	return string(m.runner.Input(ctx, hooks.Stop, hooks.Payload{
		SessionID: sessionID, TurnID: turnID, StopHookActive: &active, LastMessage: lastMessage,
		BackgroundTasks: &tasks, SessionCrons: &schedules,
	}))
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
	blocks, errs := stopFeedback(res)
	if limit := stopHookCap(); limit > 0 && n > limit {
		// The last feedback, for the clients that show it before the
		// notice (Claude Code writes both).
		last := make([]string, len(blocks))
		for i, b := range blocks {
			last[i] = hookfeedback.Plain(b)
		}
		_ = m.app.Events().Durable(ctx, sessionID, EventHookStopOverridden, map[string]any{
			"turn_id": turnID, "blocks": n, "message": goals.StopOverriddenText(n), "feedback": last,
		})
		return
	}
	// For the clients that follow the continuation (`sxh -p` writes
	// Claude Code's "Stop hook feedback" message and goes on with the
	// next turn): durable, so that it comes before the turn's end.
	plain := make([]string, len(blocks))
	for i, b := range blocks {
		plain[i] = hookfeedback.Plain(b)
	}
	_ = m.app.Events().Durable(ctx, sessionID, EventHookStopContinues, map[string]any{"turn_id": turnID, "blocks": n, "feedback": plain})
	go func() {
		_, err := m.app.EnqueueInput(ctx, sessionID, strings.Join(blocks, ""), application.SourceSystem, stopMeta(n, turnID, blocks, errs))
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
	blocks, errs := stopFeedback(res)
	err := m.app.Agents().ContinueRun(ctx, childID, turnID, strings.Join(blocks, ""), stopMeta(n, turnID, blocks, errs))
	if err != nil {
		m.app.Logger().Warn("hooks: continue after a blocking SubagentStop hook", "session", childID, "err", err)
	}
}

// teammateIdle runs the hooks of an agent-team teammate whose turn
// completed (AGENT-16; Claude Code 2.1.337, the teammate part of its
// stop phase): first TaskCompleted for each task in progress that the
// teammate owns, then TeammateIdle. Exit code 2 of any of them keeps the
// teammate working, the hooks' messages as its next input, and the lead
// hears nothing until the teammate really stops (the hooks run before
// its idle notification); continue: false lets it go idle whatever the
// other hooks said ("TeammateIdle hook prevented continuation").
func (m *Module) teammateIdle(ctx context.Context, snap *snapshot, end agent.TurnEnd) {
	if end.Err != nil || m.app.Agents() == nil {
		return
	}
	team, name, ok := m.app.Agents().TeammateOf(ctx, end.SessionID)
	if !ok {
		return
	}
	hr := hookRun{log: end.SessionID, turnID: end.TurnID}
	var blocks []string
	prevented := false
	if store := m.app.TaskStore(); store != nil && len(hooks.Select(snap.hooks, hooks.TaskCompleted, "")) > 0 {
		for _, t := range store.List(team) {
			if t.Status != tasks.InProgress || t.Owner != name {
				continue
			}
			res := m.runTaskHooks(ctx, snap, hr, end.SessionID, hooks.TaskCompleted, t)
			prevented = prevented || stopPrevented(res)
			if res.Blocked {
				b, _ := eventFeedback(hooks.TaskCompleted, res)
				blocks = append(blocks, b...)
			}
		}
	}
	if len(hooks.Select(snap.hooks, hooks.TeammateIdle, "")) > 0 {
		res := m.run(ctx, snap, hr, hooks.TeammateIdle, "", snap.workspace, hooks.Payload{
			SessionID: end.SessionID, TurnID: end.TurnID, TeammateName: name, TeamName: team,
		})
		prevented = prevented || stopPrevented(res)
		if res.Blocked {
			b, _ := eventFeedback(hooks.TeammateIdle, res)
			blocks = append(blocks, b...)
		}
	}
	if len(blocks) == 0 || prevented {
		return
	}
	for i := range blocks[:len(blocks)-1] {
		if !strings.HasSuffix(blocks[i], "\n") {
			blocks[i] += "\n"
		}
	}
	_, prior := m.stopChain(ctx, end.TurnID)
	n := prior + 1
	ctx = context.WithoutCancel(ctx)
	if m.stopCapReached(ctx, end.SessionID, end.TurnID, n) {
		return
	}
	err := m.app.Agents().ContinueRun(ctx, end.SessionID, end.TurnID, strings.Join(blocks, ""), stopMeta(n, end.TurnID, blocks, nil))
	if err != nil {
		m.app.Logger().Warn("hooks: continue after a blocking TeammateIdle hook", "session", end.SessionID, "err", err)
	}
}

// stopCapReached overrides the n-th consecutive block past the cap
// (durable hook.stop_overridden) and reports it.
func (m *Module) stopCapReached(ctx context.Context, sessionID, turnID string, n int) bool {
	if limit := stopHookCap(); limit > 0 && n > limit {
		msg := goals.StopOverriddenText(n)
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
