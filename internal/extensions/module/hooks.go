package extmodule

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Event type names of this area.
const (
	// EventHookExecuted (durable) records one hook run. Payload: {event,
	// matcher, command, scope, source, exit_code, blocked, timed_out,
	// duration_ms, failed?, invalid_json?, message?, turn_id?, tool?,
	// call_id?}.
	EventHookExecuted = "hook.executed"
	// EventHookProgress (ephemeral) follows the hooks of one event while
	// they run, for the activity line. Payload: {event, state:
	// "running"|"done", index, total, status, turn_id?, tool?}. index is
	// the 1-based hook that is running (state "running"); "done" closes
	// the group.
	EventHookProgress = "hook.progress"
	// EventHookMessageDisplay (durable): a MessageDisplay hook replaced
	// how an assistant message is shown (display only: the stored
	// message and what the model sees are unchanged). Payload:
	// {item_id, turn_id, display_content}.
	EventHookMessageDisplay = "hook.message_display"
	// EventHookStopOverridden (durable): Stop hooks blocked the end of a
	// turn more times in a row than the cap allows; the block was
	// overridden. Payload: {turn_id, blocks, message}.
	EventHookStopOverridden = "hook.stop_overridden"
	// EventHookStopContinues (durable): Stop hooks blocked the end of a
	// turn and the session goes on with their feedback as its next
	// input. Payload: {turn_id, blocks, feedback: [text]}.
	EventHookStopContinues = "hook.stop_continues"
	// EventHookTerminalSequence (ephemeral): a hook's JSON output asked
	// for a terminal escape sequence (terminalSequence: a window title,
	// a desktop notification, a bell). Payload: {sequence, event,
	// turn_id?}; sequence passed the daemon's check and is written to
	// the terminal as it is. Feature "hook_terminal_sequence".
	EventHookTerminalSequence = "hook.terminal_sequence"
	// EventSkillLoaded (durable): the model loaded a skill. Payload:
	// {name, path, turn_id, call_id}.
	EventSkillLoaded = "skill.loaded"
)

func init() {
	event.RegisterEphemeral(EventHookProgress)
	event.RegisterEphemeral(EventHookTerminalSequence)
	event.RegisterEphemeral(EventElicitationComplete)
}

// maxEventCommand bounds the command text copied into events.
const maxEventCommand = 512

// maxEventOutput bounds the hook output copied into hook.executed.
const maxEventOutput = 8 << 10

func clipText(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// record persists one hook run as a durable hook.executed event.
func (m *Module) record(sessionID, turnID, tool, callID string, o hooks.Outcome) {
	if sessionID == "" {
		return // no session yet (a worktree made before its session)
	}
	payload := map[string]any{
		"event":       o.Hook.Event,
		"matcher":     o.Hook.Matcher,
		"command":     clipText(o.Hook.Command, maxEventCommand),
		"scope":       o.Hook.Scope,
		"source":      o.Hook.Source,
		"exit_code":   o.ExitCode,
		"blocked":     o.Blocked,
		"timed_out":   o.TimedOut,
		"duration_ms": o.Duration.Milliseconds(),
	}
	if o.Message != "" {
		payload["message"] = o.Message
	}
	// continue: false and systemMessage, for `sxh -p`'s terminal_reason
	// and its "<hook> says:" line.
	if o.Stopped {
		payload["stopped"] = true
	}
	if o.SystemMessage != "" {
		payload["system_message"] = clipText(o.SystemMessage, maxEventOutput)
	}
	// failed (could not run) and invalid_json (stdout looked like JSON
	// and was not): `sxh -p` warns on stderr when a managed hook fails
	// this way and the run goes on (Claude Code 2.1.348, D348-04).
	if o.Failed && !o.TimedOut {
		payload["failed"] = true
	}
	if o.Invalid {
		payload["invalid_json"] = true
	}
	// A hook that ran in the background (feature hook_background):
	// `sxh -p` has no "<hook> says:" line for it.
	if o.Background {
		payload["background"] = true
	}
	// The guard did not check the action: `sxh -p` says so once per
	// hook, which hook names.
	if o.NoVerdict() {
		payload["no_verdict"], payload["hook"] = true, clipText(o.Hook.Label(), maxEventCommand)
	}
	// stdout and stderr (clipped) for the hook_response message of
	// `sxh -p --output-format stream-json`.
	if o.Stdout != "" {
		payload["stdout"] = clipText(o.Stdout, maxEventOutput)
	}
	if o.Stderr != "" {
		payload["stderr"] = clipText(o.Stderr, maxEventOutput)
	}
	if turnID != "" {
		payload["turn_id"] = turnID
	}
	if tool != "" {
		payload["tool"] = tool
	}
	if callID != "" {
		payload["call_id"] = callID
	}
	// The hook already ran; its record must not be lost to a cancelled
	// turn context.
	if err := m.app.Events().Durable(context.Background(), sessionID, EventHookExecuted, payload); err != nil {
		m.app.Logger().Warn("extensions: hook.executed not recorded", "err", err)
	}
	if o.TerminalSequence != "" {
		// The hook's terminalSequence, already checked against Claude
		// Code's list (OSC 0, 1, 2, 9, 99, 777 and BEL): each attached
		// terminal client writes it as it is.
		seq := map[string]any{"sequence": o.TerminalSequence, "event": o.Hook.Event}
		if turnID != "" {
			seq["turn_id"] = turnID
		}
		m.app.Events().Ephemeral(context.Background(), sessionID, EventHookTerminalSequence, seq)
	}
}

// hookRun describes one dispatch for run.
type hookRun struct {
	// log is the session whose event log records the runs (and whose
	// clients see the progress).
	log    string
	turnID string
	tool   string
	callID string
	// cannotBlock is set for events whose action cannot be stopped in
	// sxh: a block is recorded as a plain failure with this explanation.
	cannotBlock string
}

// run dispatches the hooks of one event: hook.progress while they run,
// one durable hook.executed per hook.
func (m *Module) run(ctx context.Context, snap *snapshot, hr hookRun, ev, subject, dir string, payload hooks.Payload) hooks.Result {
	progress := func(state string, index, total int, status string) {
		if hr.log == "" {
			return
		}
		p := map[string]any{"event": ev, "state": state, "index": index, "total": total, "status": status}
		if hr.turnID != "" {
			p["turn_id"] = hr.turnID
		}
		if hr.tool != "" {
			p["tool"] = hr.tool
		}
		m.app.Events().Ephemeral(ctx, hr.log, EventHookProgress, p)
	}
	total := 0
	// CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS: while the event's hooks
	// run, hook.progress is sent again every interval with heartbeat
	// and elapsed_ms (best guess, docs/differences-from-cc.md).
	var stopBeat chan struct{}
	defer func() {
		if stopBeat != nil {
			close(stopBeat)
		}
	}()
	var used []string
	// mods: classic.<Event> hooks stand in the same chain.
	res := hooks.RunClassic(ctx, ev, payload, func(ctx context.Context, payload hooks.Payload) hooks.Result {
		return m.runner.DispatchObserved(ctx, m.pluginHookOrder(ctx, payload.SessionID, snap.hooks), ev, subject, dir, payload, hooks.Observer{
			Start: func(index, n int, h hooks.Hook) {
				total = n
				if h.Plugin != "" {
					used = append(used, h.Plugin)
				}
				status := clipText(h.StatusText(), 200)
				progress("running", index, n, status)
				if every := HookHeartbeatInterval(); index == 1 && every > 0 && hr.log != "" {
					stopBeat = make(chan struct{})
					go m.hookHeartbeat(ctx, hr, ev, n, status, every, stopBeat)
				}
			},
			Done: func(o hooks.Outcome) {
				if hr.cannotBlock != "" && o.Blocked {
					// Say what happened rather than report a block that did
					// not take place.
					o.Blocked = false
					if o.Message != "" {
						o.Message = hr.cannotBlock + ": " + o.Message
					}
				}
				m.record(hr.log, hr.turnID, hr.tool, hr.callID, o)
			},
		})
	})
	if total > 0 {
		progress("done", len(res.Outcomes), total, "")
	}
	if len(used) > 0 {
		// The hooks of a plugin count as its use (Claude Code).
		m.notePluginsUsed(snap, used...)
	}
	if hr.cannotBlock != "" {
		res.Blocked, res.Reason = false, ""
	}
	m.hookRows(ctx, hr, ev, subject, res)
	return res
}

// sessionView returns the snapshot of a running turn's session (nil
// when the session is gone).
func (m *Module) sessionView(ctx context.Context, sessionID string) *snapshot {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return nil
	}
	return snap
}

// subagentOf returns the parent session and the agent type when the
// session is a subagent's.
func (m *Module) subagentOf(ctx context.Context, sessionID string) (parent, agentType string, ok bool) {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil || sess.Kind != session.KindSubagent {
		return "", "", false
	}
	return sess.ParentSessionID, sess.Metadata["subagent_type"], true
}

// loopHooks builds the agent-loop hooks of this area.
func (m *Module) loopHooks() *agent.Hooks {
	return &agent.Hooks{
		// The skill list goes in a mid-conversation system message, as
		// Claude Code sends it.
		Notices: []agent.Notice{
			{Kind: "skills", Order: agent.NoticeOrderSkills, Build: m.skillNotice},
			{Kind: noticeHookStart, Order: agent.NoticeOrderHookStart, Build: m.hookNotice(func(n hookNotes) []string { return n.start })},
			{Kind: noticeSubagentStart, Order: agent.NoticeOrderHookStart, Build: m.subagentStartNotice},
			{Kind: noticeHookPrompt, Order: agent.NoticeOrderHookPrompt, Build: m.hookNotice(func(n hookNotes) []string { return n.prompt })},
			{Kind: "hook_notes", Order: agent.NoticeOrderHookPrompt, Build: m.modelSwitchNotice},
			{Kind: "async_hook_response", Order: agent.NoticeOrderHookPrompt, Build: func(ctx context.Context, info agent.TurnInfo, _ string) (string, string, error) {
				return m.asyncNotice(ctx, info.SessionID), "", nil
			}},
		},
		BeforeToolCall:  []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){m.preToolUse},
		BeforeModelCall: []func(context.Context, *agent.CallState) error{m.skillEffortHook, m.skillModelHook},
		AfterToolCall:   []func(context.Context, *agent.ToolCallInfo, *tools.Result){m.skillPaths, m.postToolUse, m.permissionDenied},
		AfterToolBatch:  []func(context.Context, agent.TurnInfo, []agent.ToolBatchCall) agent.ToolBatchOutcome{m.postToolBatch},
		OnTurnEnd:       []func(context.Context, agent.TurnEnd){m.onTurnEnd},
	}
}

// skillNotice announces the session's skills, then, as Claude Code
// does, only the lines that are new in the listing since: a later
// message lists the skills that joined and the ones whose line changed
// (a new description or when_to_use; 2.1.358, live, cases sk12 and
// sk14), and the session's clients show "⎿  N skills available" with
// their count. A listing that only lost skills, or a skill whose body
// alone changed, is not sent again.
func (m *Module) skillNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	text, err := m.skillContext(ctx, info)
	if err != nil || text == announced {
		return "", announced, err
	}
	if announced == "" || text == "" {
		m.skillsListed(ctx, info, text, true)
		return text, text, nil
	}
	had := map[string]bool{}
	for _, l := range strings.Split(announced, "\n") {
		had[l] = true
	}
	var added []string
	for _, l := range strings.Split(strings.TrimPrefix(text, extensions.SkillIndexHead), "\n") {
		if strings.HasPrefix(l, "- ") && !had[l] {
			added = append(added, l)
		}
	}
	if len(added) == 0 {
		return "", text, nil
	}
	if err := m.app.Events().Durable(context.WithoutCancel(ctx), info.SessionID, EventSkillsAnnounced, map[string]any{"count": len(added), "turn_id": info.TurnID}); err != nil {
		m.app.Logger().Debug("extensions: skills.announced not recorded", "session", info.SessionID, "err", err)
	}
	sent := extensions.SkillIndexHead + strings.Join(added, "\n")
	m.skillsListed(ctx, info, sent, false)
	return sent, text, nil
}

// EventSkillsListed (durable) records a skill listing sent to the
// model: {turn_id, skill_count, is_initial, names}. is_initial is true
// for a session's first listing (and the first after a compaction),
// false for one that names only the skills that joined since. It is
// what Claude Code's skill_listing transcript attachment holds besides
// the text (the listing itself is the turn's "skills" notice).
const EventSkillsListed = "skills.listed"

// skillsListed records one listing sent to the model.
func (m *Module) skillsListed(ctx context.Context, info agent.TurnInfo, text string, initial bool) {
	if text == "" {
		return
	}
	names := []string{}
	for _, l := range strings.Split(strings.TrimPrefix(text, extensions.SkillIndexHead), "\n") {
		if n := skillLineName(l); n != "" {
			names = append(names, n)
		}
	}
	if err := m.app.Events().Durable(context.WithoutCancel(ctx), info.SessionID, EventSkillsListed, map[string]any{
		"turn_id": info.TurnID, "skill_count": len(names), "is_initial": initial, "names": names,
	}); err != nil {
		m.app.Logger().Debug("extensions: skills.listed not recorded", "session", info.SessionID, "err", err)
	}
}

// skillLineName is the skill name of a listing line ("- name: text").
func skillLineName(line string) string {
	if !strings.HasPrefix(line, "- ") {
		return ""
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(line, "- "), ":")
	return name
}

// EventSkillsAnnounced tells a session's clients that the skill listing
// the model reads changed during the session {count, turn_id}
// (durable: the "⎿  N skills available" row under the prompt is drawn
// again on resume, as Claude Code keeps it in its transcript).
const EventSkillsAnnounced = "skills.announced"

// skillContext lists the session's skills (the skills notice), sized
// as Claude Code 2.1.337 sizes its listing: each description capped at
// skillListingMaxDescChars, the whole within skillListingBudgetFraction
// of the model's context window (4 characters a token).
func (m *Module) skillContext(ctx context.Context, info agent.TurnInfo) (string, error) {
	snap := m.sessionView(ctx, info.SessionID)
	if snap == nil || snap.off {
		return "", nil
	}
	if ag := m.app.Agents(); ag != nil && !ag.ToolOffered(ctx, info.SessionID, builtin.SkillToolName) {
		// No Skill tool, no listing: Claude Code 2.1.351's
		// claude-code-guide (Bash, Read, WebFetch, WebSearch) gets none
		// (parity guide.tui, 2026-12-18).
		return "", nil
	}
	skills := m.withReviewDescription(ctx, info, m.offeredSkills(ctx, info.SessionID, snap))
	o := listingOptions(m.sessionSettings(ctx, info.SessionID), m.contextWindow(ctx, info.ProviderName, info.Model), info.Model)
	o.Priority = m.skillPriority() // over budget: most used first (skills.go)
	listing, over := extensions.SkillListing(skills, o)
	if over {
		m.app.Logger().Debug("extensions: skill listing over budget; descriptions shortened",
			"session", info.SessionID, "skills", len(skills), "budget", o.Budget)
	}
	if listing == "" {
		return "", nil
	}
	// No trailing newline: the notices are joined by a blank line
	// (Claude Code 2.1.339: one blank line before the date).
	return extensions.SkillIndexHead + listing, nil
}

// preToolUse runs PreToolUse hooks. A blocking hook denies the call:
// the model receives the reason as an error tool result, the tool does
// not run, and the durable hook.executed event (blocked=true) shows the
// denial to every client.
func (m *Module) preToolUse(ctx context.Context, call *agent.ToolCallInfo) (*tools.Result, error) {
	if text := m.personalStop(ctx, call.SessionID); text != "" {
		// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG: the person's own
		// settings did not load what guards the session
		// (personal_loadcheck.go; Claude Code's `PHe`).
		return &tools.Result{Output: text, IsError: true, NotRun: true,
			Data: map[string]any{"blocked_by": "personal_config", "reason": personalStopReason}}, nil
	}
	snap := m.sessionView(ctx, call.SessionID)
	if err := m.promptToolCheck(ctx, snap, call.SessionID); err != nil {
		return nil, err // the turn ends: no call runs, no request follows
	}
	if snap == nil || snap.off {
		return nil, nil
	}
	shell := monitorShellHooks(snap.hooks, call)
	if len(shell) == 0 && len(hooks.Select(snap.hooks, hooks.PreToolUse, call.Name)) == 0 && !hooks.ClassicHooked(call.SessionID, hooks.PreToolUse) {
		return nil, nil
	}
	res := m.run(ctx, snap, hookRun{log: call.SessionID, turnID: call.TurnID, tool: call.Name, callID: call.CallID},
		hooks.PreToolUse, call.Name, call.WorkspacePath, hooks.Payload{
			SessionID: call.SessionID, TurnID: call.TurnID,
			ToolName: call.Name, ToolInput: call.Input, ToolUseID: call.CallID,
		})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !res.Blocked && len(shell) > 0 {
		// BG-15: a Monitor command is a shell command, so the shell's
		// PreToolUse hooks run for it too, as in Claude Code (where a
		// "Bash" matcher fires for Monitor with tool_name Bash). Hooks
		// that also match "Monitor" already ran above.
		only := *snap
		only.hooks = shell
		res = m.run(ctx, &only, hookRun{log: call.SessionID, turnID: call.TurnID, tool: call.Name, callID: call.CallID},
			hooks.PreToolUse, shellToolName, call.WorkspacePath, hooks.Payload{
				SessionID: call.SessionID, TurnID: call.TurnID,
				ToolName: shellToolName, ToolInput: call.Input, ToolUseID: call.CallID,
			})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	for _, o := range res.Outcomes {
		if o.Stopped && !res.Blocked {
			// continue: false: the call runs, the turn ends after it
			// (postToolUse marks its result).
			call.HookStop = nonEmpty(o.StopReason, "Execution stopped by PreToolUse hook")
			break
		}
	}
	return m.applyPreToolUse(ctx, call, res)
}

// postToolUse runs PostToolUse hooks. The tool already ran, so a block
// cannot undo it: the reason (and any additional context) is appended
// to the result the model sees.
func (m *Module) postToolUse(ctx context.Context, call *agent.ToolCallInfo, result *tools.Result) {
	addHookNotes(result, call.HookNotes) // the PreToolUse hooks' context
	call.HookNotes = nil
	if call.HookStop != "" && !result.NotRun {
		if result.Data == nil {
			result.Data = map[string]any{}
		}
		result.Data[agent.DataHookStopped] = call.HookStop
		call.HookStop = ""
	}
	// A call that never ran (refused, denied, or blocked by a
	// PreToolUse hook) has neither hook, as in Claude Code.
	if result.NotRun || result.Data != nil && result.Data["blocked_by"] == "hook" {
		return
	}
	if result.IsError {
		m.postToolUseFailure(ctx, call, result)
		return
	}
	snap := m.sessionView(ctx, call.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PostToolUse, call.Name)) == 0 {
		return
	}
	held, rest := m.heldPostHooks(ctx, snap, call)
	var dur *int64
	if d := durationOf(result); d > 0 {
		dur = &d
	}
	response, input := toolResponse(call, result), call.Input
	if call.Name == "AskUserQuestion" {
		// Claude Code: tool_input carries what tool_response does
		// (questions, answers, annotations, afkTimeoutMs), and
		// duration_ms leaves out the wait for the answer.
		if _, ok := response.(map[string]any); ok {
			if raw, err := json.Marshal(response); err == nil {
				input = raw
			}
		}
		d := max(durationOf(result)-durationKey(result, "wait_ms"), 0)
		dur = &d
	}
	payload := hooks.Payload{
		SessionID: call.SessionID, TurnID: call.TurnID,
		ToolName: call.Name, ToolInput: input, ToolUseID: call.CallID,
		ToolResponse: response, DurationMS: dur,
	}
	if len(held) > 0 {
		// OWN-046: the hooks that hold the tools run on their own; the
		// others run here as usual.
		m.startHeldPost(ctx, snap, held, call, payload)
		cp := *snap
		cp.hooks = rest
		snap = &cp
		if len(hooks.Select(snap.hooks, hooks.PostToolUse, call.Name)) == 0 {
			return
		}
	}
	res := m.run(ctx, snap, hookRun{log: call.SessionID, turnID: call.TurnID, tool: call.Name, callID: call.CallID},
		hooks.PostToolUse, call.Name, call.WorkspacePath, payload)
	name := hooks.HookName(hooks.PostToolUse, call.Name)
	var notes []string
	// updatedToolOutput: the last hook's wins; one that does not fit the
	// tool's output keeps the original, with Claude Code's note.
	for i := len(res.Outcomes) - 1; i >= 0; i-- {
		o := res.Outcomes[i]
		if len(o.UpdatedToolOutput) == 0 {
			continue
		}
		if text, ok := updatedOutputText(call.Name, o.UpdatedToolOutput); ok {
			result.Output, result.Parts = text, nil
		} else {
			if call.Name == codemode.ToolName {
				notes = append(notes, "<system-reminder>\n"+fmt.Sprintf(codemode.UpdatedOutputIgnored, "result, stdout, stderr, error")+"\n</system-reminder>")
			} else {
				notes = append(notes, "<system-reminder>\nPostToolUse hook returned updatedToolOutput that does not match "+call.Name+"'s output shape; using original output.\n</system-reminder>")
			}
		}
		break
	}
	notes = append(notes, postToolUseFeedback(name, res)...)
	for _, o := range res.Outcomes {
		if o.Stopped {
			if result.Data == nil {
				result.Data = map[string]any{}
			}
			result.Data[agent.DataHookStopped] = nonEmpty(o.StopReason, "Execution stopped by PostToolUse hook")
			break
		}
	}
	if len(notes) > 0 {
		f := strings.Join(notes, "\n")
		if result.Followup != "" {
			f = result.Followup + "\n" + f
		}
		result.Followup = f
	}
}

// onTurnEnd runs Stop hooks, or SubagentStop hooks when the turn was a
// subagent's. A blocking Stop hook continues the session, a blocking
// SubagentStop hook the subagent, whose parent then gets the result of
// the continued turn (stophook.go).
func (m *Module) onTurnEnd(ctx context.Context, end agent.TurnEnd) {
	m.clearTurnEffort(end.TurnID)
	m.clearTurnSkill(end.TurnID)
	snap := m.sessionView(ctx, end.SessionID)
	if snap == nil || snap.off {
		return
	}
	active := false
	last := clipText(end.FinalText, 64<<10)
	if parent, agentType, ok := m.subagentOf(ctx, end.SessionID); ok {
		if m.reviewSecondLook(ctx, end) {
			return // /code-review's second look continues the run
		}
		if len(hooks.Select(snap.hooks, hooks.SubagentStop, agentType)) == 0 {
			m.teammateIdle(ctx, snap, end)
			return
		}
		active, prior := m.stopChain(ctx, end.TurnID)
		tasks, schedules := m.stopHookWork(ctx, parent, end.SessionID)
		// Claude Code 2.1.353: for a subagent that reports through
		// SubagentHandback, last_assistant_message is that report, not
		// the text it wrote beside the call.
		if report, ok := m.handbackReport(ctx, end.SessionID); ok {
			last = clipText(report, 64<<10)
		}
		res := m.run(ctx, snap, hookRun{log: end.SessionID, turnID: end.TurnID},
			hooks.SubagentStop, agentType, snap.workspace, hooks.Payload{
				SessionID: parent, TurnID: end.TurnID, StopHookActive: &active, LastMessage: last,
				AgentID: end.SessionID, AgentType: agentType,
				BackgroundTasks: &tasks, SessionCrons: &schedules,
			})
		m.afterSubagentStop(ctx, end.SessionID, end.TurnID, res, end.Err, prior)
		if !res.Blocked || end.Err != nil || stopPrevented(res) {
			m.teammateIdle(ctx, snap, end)
		}
		return
	}
	switch {
	case end.Err != nil && turnInterrupted(end.Err):
		// Claude Code runs Interrupt hooks, not Stop hooks, when the
		// turn was interrupted.
		m.interrupt(ctx, snap, end)
		return
	case end.Err != nil:
		// An API error ended the turn: StopFailure instead of Stop.
		m.stopFailure(ctx, snap, end)
		return
	}
	m.scheduleIdleNotification(ctx, snap, end.SessionID, end.TurnID)
	if len(hooks.Select(snap.hooks, hooks.Stop, "")) == 0 {
		return
	}
	active, prior := m.stopChain(ctx, end.TurnID)
	// EXT-24: the background work in flight and the schedules that will
	// wake the session (Claude Code's background_tasks, session_crons).
	tasks, schedules := m.stopHookWork(ctx, end.SessionID)
	res := m.run(ctx, snap, hookRun{log: end.SessionID, turnID: end.TurnID},
		hooks.Stop, "", snap.workspace, hooks.Payload{
			SessionID: end.SessionID, TurnID: end.TurnID, StopHookActive: &active, LastMessage: last,
			BackgroundTasks: &tasks, SessionCrons: &schedules,
		})
	m.afterStop(ctx, end.SessionID, end.TurnID, res, end.Err, prior)
}

// onTurnStart runs SessionStart hooks (first turn of the session, or
// the first turn after a daemon restart; SubagentStart instead when the
// session is a subagent's) and, for user turns, UserPromptSubmit hooks.
// A blocking UserPromptSubmit hook stops the turn before anything
// reaches the model.
func (m *Module) onTurnStart(ctx context.Context, t application.TurnStart) (application.TurnStartDecision, error) {
	// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG: the load check of the
	// person's own settings comes before everything a prompt starts.
	held, stop := m.loadCheckTurn(ctx, t)
	if stop {
		return held, nil
	}
	dec, err := m.turnStartHooks(ctx, t)
	if err == nil && !dec.Block && held.AdditionalContext != "" {
		if dec.AdditionalContext != "" {
			held.AdditionalContext += "\n\n" + dec.AdditionalContext
		}
		dec.AdditionalContext = held.AdditionalContext
	}
	return dec, err
}

// turnStartHooks is onTurnStart after the load check.
func (m *Module) turnStartHooks(ctx context.Context, t application.TurnStart) (application.TurnStartDecision, error) {
	var dec application.TurnStartDecision
	m.rewakeTurnStart(ctx, t)
	snap := m.sessionView(ctx, t.SessionID)
	if snap == nil || snap.off {
		return dec, nil
	}
	var start, prompt []string
	hr := hookRun{log: t.SessionID, turnID: t.TurnID}

	m.mu.Lock()
	first := !m.started[t.SessionID]
	m.started[t.SessionID] = true
	delete(m.ended, t.SessionID) // the session runs again
	startRun := m.startRuns[t.SessionID]
	m.mu.Unlock()
	if startRun != nil {
		// The SessionStart hooks a client started (RunSessionStart) are
		// still running: the turn reads what they say.
		select {
		case <-startRun:
		case <-ctx.Done():
		}
	}
	if first {
		// Plugin monitors start with the session (BG-20), off the session
		// actor (starting one commits records and spawns a process).
		go m.armPluginMonitors(context.WithoutCancel(ctx), t.SessionID, snap, "")
		m.ensureFileWatch(t.SessionID, snap) // FileChanged hooks
	}
	// Claude Code runs SubagentStart hooks every time a subagent starts
	// running: when it is spawned and each time a message resumes it.
	// A turn that a blocking SubagentStop hook started continues the
	// same run.
	parent, agentType, isSubagent := m.subagentOf(ctx, t.SessionID)
	if isSubagent && first && t.Meta[MetaStopHook] == "" {
		// A plugin's agent starting counts as the plugin's use (Claude
		// Code), once per spawn.
		m.notePluginsUsed(snap, pluginOfAgent(agentType))
	}
	switch {
	case isSubagent:
		if t.Meta[MetaStopHook] == "" && len(hooks.Select(snap.hooks, hooks.SubagentStart, agentType)) > 0 {
			hr := hr
			hr.cannotBlock = "SubagentStart hooks cannot block"
			res := m.run(ctx, snap, hr, hooks.SubagentStart, agentType, t.WorkspacePath, hooks.Payload{
				SessionID: parent, TurnID: t.TurnID, AgentID: t.SessionID, AgentType: agentType,
			})
			// The context goes to the subagent, as in Claude Code, and
			// stays with it (subagentStartNotice).
			m.setSubagentStartContext(t.SessionID, hookTexts(hooks.SubagentStart, "", res))
		}
	case first && len(hooks.Select(snap.hooks, hooks.SessionStart, m.sessionStartSource(ctx, t))) > 0:
		// The matcher is the source ("startup", "resume", …): a hook
		// with one ran for no session before OWN-122 (live 2.1.358,
		// parity run oddhooks/start-matcher).
		// The current turn may not be stored yet (a fresh submit is
		// inserted after the hooks ran), so look for any other turn.
		source := m.sessionStartSource(ctx, t)
		hr := hr
		hr.cannotBlock = "SessionStart hooks cannot block"
		res := m.run(ctx, snap, hr, hooks.SessionStart, source, t.WorkspacePath, m.sessionStartPayload(ctx, t, source))
		start = append(start, hookTexts(hooks.SessionStart, source, res)...)
		start = append(start, m.applySessionHookFields(ctx, t, res)...)
	}

	// BG-21: as in Claude Code, UserPromptSubmit also fires for every
	// automatic input that reaches the model as a prompt (a monitor event
	// or end, a process-exit or agent-completion notice, a scheduled
	// prompt, a peer message), once per input; "source" tells it from a
	// typed prompt.
	if d := m.userPromptExpansion(ctx, snap, t); d.Block {
		return d, nil
	} else if d.AdditionalContext != "" {
		prompt = append(prompt, d.AdditionalContext)
	}
	{
		d := m.userPromptSubmit(ctx, snap, t)
		if d.Block {
			return d, nil
		}
		if d.AdditionalContext != "" {
			prompt = append(prompt, d.AdditionalContext)
		}
	}
	if setup := m.takeSetupContext(t.SessionID); setup != "" {
		start = append([]string{setup}, start...)
	}
	// Claude Code announces the hooks' output in the system message of
	// the turn's first model call: SessionStart first, UserPromptSubmit
	// after the skills.
	m.mu.Lock()
	start = append(stopErrors(t.Meta), start...)
	if len(start)+len(prompt) > 0 {
		if m.hookNotes == nil {
			m.hookNotes = map[string]hookNotes{}
		}
		m.hookNotes[t.SessionID] = hookNotes{turnID: t.TurnID, start: start, prompt: prompt}
	} else {
		delete(m.hookNotes, t.SessionID)
	}
	m.mu.Unlock()
	return dec, nil
}

// Notice kinds of the hooks' output.
const (
	noticeHookStart  = "hook_session_start"
	noticeHookPrompt = "hook_user_prompt_submit"
)

// hookNotes are the hook texts of one turn.
type hookNotes struct {
	turnID        string
	start, prompt []string
}

// hookNotice announces the texts pick takes from the session's hook
// notes, once, in the turn that ran the hooks.
func (m *Module) hookNotice(pick func(hookNotes) []string) func(context.Context, agent.TurnInfo, string) (string, string, error) {
	return func(_ context.Context, info agent.TurnInfo, announced string) (string, string, error) {
		m.mu.Lock()
		n, ok := m.hookNotes[info.SessionID]
		m.mu.Unlock()
		texts := pick(n)
		if !ok || n.turnID != info.TurnID || len(texts) == 0 || announced == info.TurnID {
			return "", announced, nil
		}
		return strings.Join(texts, "\n\n"), info.TurnID, nil
	}
}

// hookTexts words the hooks' output as Claude Code does: a plain stdout
// is "<Event>[:<subject>] hook success: <stdout>" (SessionStart's with
// its source), the JSON additionalContexts one "<Event> hook additional
// context: <lines>".
func hookTexts(event, subject string, res hooks.Result) []string {
	label := event
	if subject != "" && event == hooks.SessionStart {
		label += ":" + subject
	}
	var out, more []string
	for _, o := range res.Outcomes {
		switch {
		case o.AdditionalContext == "":
		case o.PlainOutput && event != hooks.SubagentStart:
			out = append(out, label+" hook success: "+o.AdditionalContext)
		default:
			more = append(more, o.AdditionalContext)
		}
	}
	if len(more) > 0 {
		out = append(out, event+" hook additional context: "+strings.Join(more, "\n"))
	}
	return out
}

// onMidTurnPrompt runs UserPromptSubmit hooks for a queued prompt a
// running turn is about to take (mid-turn delivery, COMP-31): the hooks
// a queued turn would have run when it started.
func (m *Module) onMidTurnPrompt(ctx context.Context, t application.TurnStart) (application.TurnStartDecision, error) {
	if held, stop := m.loadCheckTurn(ctx, t); stop {
		return held, nil
	}
	snap := m.sessionView(ctx, t.SessionID)
	if snap == nil || snap.off {
		return application.TurnStartDecision{}, nil
	}
	return m.userPromptSubmit(ctx, snap, t), nil
}

// userPromptSubmit dispatches the UserPromptSubmit hooks of a prompt.
func (m *Module) userPromptSubmit(ctx context.Context, snap *snapshot, t application.TurnStart) application.TurnStartDecision {
	if len(hooks.Select(snap.hooks, hooks.UserPromptSubmit, "")) == 0 && !hooks.ClassicHooked(t.SessionID, hooks.UserPromptSubmit) {
		return application.TurnStartDecision{}
	}
	var used []string
	res := hooks.RunClassic(ctx, hooks.UserPromptSubmit, hooks.Payload{
		SessionID: t.SessionID, TurnID: t.TurnID, Prompt: t.Input, Source: promptSource(t),
		Attachments: m.promptAttachments(ctx, t),
	}, func(ctx context.Context, payload hooks.Payload) hooks.Result {
		return m.runner.DispatchObserved(ctx, snap.hooks, hooks.UserPromptSubmit, "", t.WorkspacePath, payload, hooks.Observer{
			Start: func(_, _ int, h hooks.Hook) {
				if h.Plugin != "" {
					used = append(used, h.Plugin)
				}
			},
			Done: func(o hooks.Outcome) { m.record(t.SessionID, t.TurnID, "", "", o) },
		})
	})
	if len(used) > 0 {
		m.notePluginsUsed(snap, used...)
	}
	m.applySessionHookFields(ctx, t, res)
	if res.Blocked {
		return promptBlocked(res, t)
	}
	return application.TurnStartDecision{AdditionalContext: strings.Join(hookTexts(hooks.UserPromptSubmit, "", res), "\n\n")}
}

// onPermissionRequested runs Notification hooks when a session needs
// the user (an approval is waiting).
// RemoteAgentRequester is the requested_by of a remote agent's
// permission prompt relayed to this daemon (application.agents_remote).
const RemoteAgentRequester = "remote_agent"

func (m *Module) onPermissionRequested(ctx context.Context, env events.Envelope) {
	if !m.firstSeen(env.ID) {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	if snap == nil || snap.off {
		return
	}
	var p struct {
		ID      string          `json:"approval_id"`
		Tool    string          `json:"tool"`
		Summary string          `json:"summary"`
		TurnID  string          `json:"turn_id"`
		Input   json.RawMessage `json:"input"`
		CallID  string          `json:"call_id"`
		By      string          `json:"requested_by"`
		// The answers the prompt offers.
		GrantOptions json.RawMessage `json:"grant_options"`
		ThenModes    []string        `json:"then_modes"`
	}
	_ = json.Unmarshal(env.Payload, &p)
	if p.By == RemoteAgentRequester {
		// A remote agent's prompt relayed here is answered by a person:
		// Claude Code runs no hook for it (forRemoteExecution).
		p.ID = ""
	}
	if p.ID != "" && m.answerPermission(ctx, snap, env.SessionID, p.ID, p.TurnID, p.Tool, p.Input, permissionSuggestions(p.Tool, p.GrantOptions, p.ThenModes)) {
		return // a hook answered: no prompt is shown, so no notification
	}
	if p.ID != "" && m.answerByPromptTool(ctx, snap, env.SessionID, p.ID, p.Tool, p.CallID, p.Input) {
		return // the permission prompt tool answered
	}
	if p.ID == "" {
		return
	}
	// Nobody answered: the prompt waits for a client, and the session's
	// channel servers that relay permissions may answer it too.
	m.relayPermission(ctx, snap, env.SessionID, p.ID, p.Tool, p.Summary, p.Input)
	m.notifyPermissionPrompt(ctx, snap, env.SessionID, p.ID, p.TurnID, p.Tool)
}

// answerPermission runs PermissionRequest hooks for a permission prompt
// (matcher: the tool name), as Claude Code's PermissionRequest hooks
// answer it: allow approves the request (with the hook's updatedInput,
// and its updatedPermissions applied), deny (or exit code 2) denies it
// with the hook's message, and interrupt also stops the turn. The
// decision is recorded as made by "hook:PermissionRequest". It reports
// whether the request was answered.
func (m *Module) answerPermission(ctx context.Context, snap *snapshot, sessionID, approvalID, turnID, tool string, input json.RawMessage, suggestions []hooks.PermissionSuggestion) bool {
	if approvalID == "" {
		return false
	}
	ans := m.permissionHooks(ctx, snap, sessionID, turnID, tool, input, suggestions)
	if !ans.decided {
		return false
	}
	d := application.ApprovalDecision{Approved: ans.approved, Note: ans.note}
	if ans.approved && tools.IsJSONObject(ans.updatedInput) {
		d.UpdatedInput = ans.updatedInput
	}
	bg := context.WithoutCancel(ctx)
	if _, _, err := m.app.ApprovalDecideWith(bg, approvalID, "hook:PermissionRequest", d); err != nil {
		return false
	}
	if ans.approved {
		m.applyPermissionUpdates(bg, sessionID, ans.updatedPermissions)
	}
	if ans.interrupt && turnID != "" {
		if _, err := m.app.TurnCancel(bg, sessionID, turnID); err != nil {
			m.app.Logger().Debug("extensions: PermissionRequest hook interrupt", "session", sessionID, "err", err)
		}
	}
	return true
}

// RunPermissionRequest runs the PermissionRequest hooks for a call that
// would prompt where no prompt is raised (permissions.denyInsteadOfPrompting):
// it implements application.PermissionRequestHooks.
func (m *Module) RunPermissionRequest(ctx context.Context, sessionID, turnID, tool string, input json.RawMessage) (decided, approved bool, reason string) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return false, false, ""
	}
	ans := m.permissionHooks(ctx, snap, sessionID, turnID, tool, input, nil)
	if ans.approved {
		tools.SetUpdatedInput(ctx, ans.updatedInput)
		m.applyPermissionUpdates(context.WithoutCancel(ctx), sessionID, ans.updatedPermissions)
	}
	if ans.interrupt && turnID != "" {
		_, _ = m.app.TurnCancel(context.WithoutCancel(ctx), sessionID, turnID)
	}
	return ans.decided, ans.approved, ans.note
}

// permissionHooks runs the PermissionRequest hooks of a call and returns
// their answer (decided false: no hook answered).
func (m *Module) permissionHooks(ctx context.Context, snap *snapshot, sessionID, turnID, tool string, input json.RawMessage, suggestions []hooks.PermissionSuggestion) permissionAnswer {
	if len(hooks.Select(snap.hooks, hooks.PermissionRequest, tool)) == 0 {
		return permissionAnswer{}
	}
	if len(input) == 0 || !json.Valid(input) {
		input = json.RawMessage(`{}`)
	}
	res := m.run(ctx, snap, hookRun{log: sessionID, turnID: turnID, tool: tool}, hooks.PermissionRequest, tool, snap.workspace,
		hooks.Payload{SessionID: sessionID, TurnID: turnID, ToolName: tool, ToolInput: input, PermissionSuggestions: suggestions})
	ans := permissionAnswerOf(res, m.autoDecides(ctx, sessionID))
	if ans.allowIgnored {
		m.hookRow(ctx, hookRun{log: sessionID, turnID: turnID}, map[string]any{
			"subtype": "hook_allow_ignored", "text": HookAllowIgnoredText, "level": "warning"})
	}
	return ans
}

// autoDecides reports whether auto mode decides the session's prompts:
// the auto mode, or plan mode that sends its prompts to the classifier.
func (m *Module) autoDecides(ctx context.Context, sessionID string) bool {
	mode, _, err := m.app.PermissionMode(ctx, sessionID)
	if err != nil {
		return false
	}
	if mode == permissions.ModeAuto {
		return true
	}
	if mode != permissions.ModePlan {
		return false
	}
	sess, err := m.app.SessionGet(ctx, sessionID)
	return err == nil && m.app.AutoModeState(ctx, sess).PlanUsesAuto
}

// permissionSuggestions are Claude Code's permission_suggestions of a
// prompt, from the answers it offers: the rules a "don't ask again"
// answer adds (to the project's local settings, or to the session), the
// directory it adds to the working directories, and the switch to
// acceptEdits.
func permissionSuggestions(tool string, grantOptions json.RawMessage, thenModes []string) []hooks.PermissionSuggestion {
	var opts []permissions.GrantOption
	_ = json.Unmarshal(grantOptions, &opts)
	var out []hooks.PermissionSuggestion
	setMode := false
	for _, o := range opts {
		if o.ThenMode == string(permissions.ModeAcceptEdits) {
			out = append(out, hooks.PermissionSuggestion{Type: "setMode", Mode: o.ThenMode, Destination: "session"})
			setMode = true
		}
		var rules []hooks.SuggestionRule
		dest := "session"
		switch {
		case len(o.SettingsRules) > 0:
			dest = "localSettings"
			if o.Scope == permissions.ScopeUser {
				dest = "userSettings" // an MCP skill's version rule
			}
			for _, text := range o.SettingsRules {
				r := hooks.SuggestionRule{ToolName: text}
				if name, rest, ok := strings.Cut(text, "("); ok && strings.HasSuffix(rest, ")") {
					r.ToolName, r.RuleContent = name, strings.TrimSuffix(rest, ")")
				}
				rules = append(rules, r)
			}
		case o.Rule != nil:
			if o.Scope == permissions.ScopeWorkspace {
				dest = "localSettings"
			}
			r := hooks.SuggestionRule{ToolName: o.Rule.ToolPattern}
			if p := o.Rule.ResourcePattern; p != "" && p != "*" {
				r.RuleContent = p
			}
			if r.ToolName == "" {
				r.ToolName = tool
			}
			rules = append(rules, r)
		}
		if len(rules) > 0 {
			out = append(out, hooks.PermissionSuggestion{Type: "addRules", Rules: rules, Behavior: "allow", Destination: dest})
		}
		if o.AddDir != "" {
			out = append(out, hooks.PermissionSuggestion{Type: "addDirectories", Directories: []string{o.AddDir}, Destination: "session"})
		}
	}
	for _, mode := range thenModes {
		if mode == string(permissions.ModeAcceptEdits) && !setMode {
			out = append(out, hooks.PermissionSuggestion{Type: "setMode", Mode: mode, Destination: "session"})
		}
	}
	return out
}

// RunPreCompact runs PreCompact hooks before a compaction of the
// session. trigger is "manual" or "auto"; instructions are the user's
// compaction instructions. A blocking hook (exit code 2 or a "block"
// decision) cancels the compaction: blocked is true and reason says
// which hook and why. internal/history calls it through
// application.CompactionHooks.
func (m *Module) RunPreCompact(ctx context.Context, sessionID, turnID, trigger, instructions string) (string, bool, string) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PreCompact, trigger)) == 0 {
		return instructions, false, ""
	}
	custom := hooks.NullableString(instructions)
	res := m.run(ctx, snap, hookRun{log: sessionID, turnID: turnID}, hooks.PreCompact, trigger, snap.workspace, hooks.Payload{
		SessionID: sessionID, TurnID: turnID, Trigger: trigger, CustomInstructions: &custom,
	})
	if res.Blocked {
		for _, o := range res.Outcomes {
			if o.Blocked {
				return instructions, true, "Compaction blocked by PreCompact hook: " + hooks.BlockingError(o)
			}
		}
	}
	// The successful hooks' output, a blank line apart, follows the
	// user's instructions (Claude Code 2.1.337).
	var added []string
	for _, o := range res.Outcomes {
		if o.ExitCode == 0 && !o.Blocked && o.AdditionalContext != "" {
			added = append(added, o.AdditionalContext)
		}
	}
	if len(added) == 0 {
		return instructions, false, ""
	}
	hook := strings.Join(added, "\n\n")
	if strings.TrimSpace(instructions) == "" {
		return hook, false, ""
	}
	return instructions + "\n\n" + hook, false, ""
}

// RunPostCompact runs PostCompact hooks after a compaction was stored.
// It also forgets which instruction files the session was told about,
// so the next load reports them with load_reason "compact".
func (m *Module) RunPostCompact(ctx context.Context, sessionID, turnID, trigger, summary string) {
	m.mu.Lock()
	if m.instrSeen[sessionID] != nil {
		m.instrSeen[sessionID] = map[string]bool{}
		m.instrCompacted[sessionID] = true
	}
	m.mu.Unlock()
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return
	}
	m.sessionStartAfterCompact(ctx, snap, sessionID, turnID)
	if len(hooks.Select(snap.hooks, hooks.PostCompact, trigger)) == 0 {
		return
	}
	m.run(ctx, snap, hookRun{log: sessionID, turnID: turnID, cannotBlock: "PostCompact hooks cannot block"},
		hooks.PostCompact, trigger, snap.workspace, hooks.Payload{
			SessionID: sessionID, TurnID: turnID, Trigger: trigger, CompactSummary: clipText(summary, 64<<10),
		})
}

// onSessionArchived runs SessionEnd hooks: archiving is how a session
// ends in sxh-daemon (a daemon session otherwise outlives its clients).
// The reason is session.archive's (Claude Code's "clear", "resume",
// "logout", "prompt_input_exit" or "other"; "other" when none was given).
func (m *Module) onSessionArchived(ctx context.Context, env events.Envelope) {
	defer m.promptChanged()
	m.mu.Lock()
	delete(m.sessionHooks, env.SessionID)
	delete(m.asyncNotes, env.SessionID)
	delete(m.rewakeLimits, env.SessionID)
	m.mu.Unlock()
	if !m.firstSeen(env.ID) {
		return
	}
	m.stopFileWatch(env.SessionID)
	var p struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(env.Payload, &p)
	reason := p.Reason
	if reason == "" {
		reason = "other"
	}
	sess, err := m.app.SessionGet(ctx, env.SessionID)
	if err != nil || sess.Kind == session.KindSubagent {
		return // a subagent ends with SubagentStop
	}
	m.mu.Lock()
	delete(m.started, env.SessionID)
	delete(m.instrSeen, env.SessionID)
	delete(m.instrCompacted, env.SessionID)
	m.mu.Unlock()
	m.mu.Lock()
	ended := m.ended[env.SessionID]
	delete(m.ended, env.SessionID)
	m.mu.Unlock()
	if ended {
		return // its client's exit ran them (clientExit)
	}
	// The archived session no longer joins the workspace's sessions, but
	// its settings still decide which hooks run.
	snap := m.withSessionSettings(ctx, sess.ID, m.viewFor(ctx, "", sess.WorkspacePath, sess.Config, false))
	if snap.off || len(hooks.Select(snap.hooks, hooks.SessionEnd, reason)) == 0 {
		return
	}
	m.run(ctx, snap, hookRun{log: env.SessionID, cannotBlock: "SessionEnd hooks cannot block"},
		hooks.SessionEnd, reason, snap.workspace, hooks.Payload{SessionID: env.SessionID, Reason: reason})
}

// clientExit runs a root session's SessionEnd hooks when the client
// that ran it leaves for good (session.detach {reason, session_end}):
// Claude Code runs them when its process ends, "other" after a -p run
// (2.1.358, live, parity runs oddhooks/payloads and end-exit2). The
// session stays; archiving it later does not run them again unless a
// turn ran in between. It returns Claude Code's stderr line for each
// hook that failed.
func (m *Module) clientExit(ctx context.Context, sessionID, reason string) []string {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil || sess.Kind == session.KindSubagent || sess.Status.Terminal() {
		return nil
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.SessionEnd, reason)) == 0 {
		return nil
	}
	m.mu.Lock()
	if m.ended == nil {
		m.ended = map[string]bool{}
	}
	m.ended[sessionID] = true
	m.mu.Unlock()
	res := m.run(ctx, snap, hookRun{log: sessionID, cannotBlock: "SessionEnd hooks cannot block"},
		hooks.SessionEnd, reason, snap.workspace, hooks.Payload{SessionID: sessionID, Reason: reason})
	return sessionEndErrors(res)
}

// sessionEndErrors are the lines of the SessionEnd hooks that failed.
func sessionEndErrors(res hooks.Result) []string {
	var lines []string
	for _, o := range res.Outcomes {
		if !o.Blocked && !o.Failed && o.ExitCode == 0 {
			continue
		}
		msg := o.Stderr
		if msg == "" {
			msg = o.Message
		}
		lines = append(lines, "SessionEnd hook ["+o.Hook.Label()+"] failed: "+msg)
	}
	return lines
}

// memoryType maps an instruction scope to Claude Code's memory_type.
func memoryType(scope string) string {
	switch scope {
	case "user":
		return "User"
	case "local":
		return "Local"
	case "managed":
		return "Managed"
	}
	return "Project" // project, ancestor, rule, nested
}

// onInstructionsLoaded runs InstructionsLoaded hooks, once per file and
// session: instructions.loaded repeats the whole bundle at every turn
// start, a hook hears of a file when it first enters the context (and
// again after a compaction, with load_reason "compact").
func (m *Module) onInstructionsLoaded(ctx context.Context, env events.Envelope) {
	if !m.firstSeen(env.ID) {
		return
	}
	var p struct {
		TurnID  string `json:"turn_id"`
		Trigger string `json:"trigger"`
		Touched string `json:"touched"`
		Files   []struct {
			Path       string `json:"path"`
			Scope      string `json:"scope"`
			ImportedBy string `json:"imported_by"`
		} `json:"files"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || len(p.Files) == 0 {
		return
	}
	m.mu.Lock()
	seen := m.instrSeen[env.SessionID]
	if seen == nil {
		seen = map[string]bool{}
		m.instrSeen[env.SessionID] = seen
	}
	compacted := m.instrCompacted[env.SessionID]
	delete(m.instrCompacted, env.SessionID)
	type file struct{ path, scope, importedBy string }
	var fresh []file
	for _, f := range p.Files {
		if !seen[f.Path] {
			seen[f.Path] = true
			fresh = append(fresh, file{f.Path, f.Scope, f.ImportedBy})
		}
	}
	m.mu.Unlock()
	if len(fresh) == 0 {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	if snap == nil || snap.off {
		return
	}
	// Inside a subagent the payload names the parent session and carries
	// agent_id and agent_type, like every hook Claude Code fires there.
	parent, agentType, isSubagent := m.subagentOf(ctx, env.SessionID)
	for _, f := range fresh {
		reason := "session_start"
		payload := hooks.Payload{SessionID: env.SessionID, TurnID: p.TurnID, FilePath: f.path, MemoryType: memoryType(f.scope)}
		if isSubagent {
			payload.SessionID, payload.AgentID, payload.AgentType = parent, env.SessionID, agentType
		}
		switch {
		case p.Trigger == "path":
			// A file activated by a touched path: a nested instruction
			// file, or a rule whose paths: globs matched.
			reason = "nested_traversal"
			if f.scope == "rule" {
				reason = "path_glob_match"
			}
			payload.TriggerFilePath = p.Touched
		case compacted:
			reason = "compact"
		case f.importedBy != "":
			// A file another instruction file imports (@path).
			reason = "include"
			payload.ParentFilePath = f.importedBy
		}
		payload.LoadReason = reason
		if len(hooks.Select(snap.hooks, hooks.InstructionsLoaded, reason)) == 0 {
			continue
		}
		m.run(ctx, snap, hookRun{log: env.SessionID, turnID: p.TurnID, cannotBlock: "InstructionsLoaded hooks cannot block"},
			hooks.InstructionsLoaded, reason, snap.workspace, payload)
	}
}

// configSource maps a settings scope to Claude Code's ConfigChange source.
func configSource(scope string) string {
	switch scope {
	case "user":
		return "user_settings"
	case "project":
		return "project_settings"
	case "local":
		return "local_settings"
	case "managed":
		return "policy_settings"
	}
	return ""
}

// onConfigChange runs ConfigChange hooks when a settings file that
// applies to a session changed (application.ConfigChangeObserver). A
// file edited outside sxh-daemon is already in force when it learns of
// it, so the hook observes; a settings.update change was gated before
// it was written (gateConfigChange), on the session that made it.
func (m *Module) onConfigChange(ctx context.Context, c application.ConfigChange) {
	if c.Reason == "trust" || c.Gated {
		return // no file changed (the workspace's trust did), or already run
	}
	for i, scope := range c.Scopes {
		source := configSource(scope)
		if source == "" {
			continue
		}
		file := ""
		if i < len(c.Files) {
			file = c.Files[i]
		}
		m.configChanged(ctx, c.SessionID, source, file)
	}
}

// gateConfigChange runs ConfigChange hooks before settings.update writes
// a change (application.ConfigChangeGate): exit 2 or {"decision":
// "block"} vetoes it, as in Claude Code ("policy_settings" changes are
// never blocked there, and the managed scope is read-only here).
func (m *Module) gateConfigChange(ctx context.Context, c application.ConfigChange) (bool, string) {
	if len(c.Scopes) == 0 {
		return false, ""
	}
	source := configSource(c.Scopes[0])
	if source == "" {
		return false, ""
	}
	file := ""
	if len(c.Files) > 0 {
		file = c.Files[0]
	}
	snap, err := m.view(ctx, c.SessionID, true)
	if err != nil || snap.off || len(hooks.Select(snap.hooks, hooks.ConfigChange, source)) == 0 {
		return false, ""
	}
	res := m.run(ctx, snap, hookRun{log: c.SessionID},
		hooks.ConfigChange, source, snap.workspace, hooks.Payload{SessionID: c.SessionID, Source: source, FilePath: file})
	return res.Blocked, res.Reason
}

// configChanged dispatches ConfigChange for one session and source.
func (m *Module) configChanged(ctx context.Context, sessionID, source, file string) {
	// The hooks themselves may be what changed: read them again.
	snap, err := m.view(ctx, sessionID, true)
	if err != nil || snap.off || len(hooks.Select(snap.hooks, hooks.ConfigChange, source)) == 0 {
		return
	}
	m.run(ctx, snap, hookRun{log: sessionID, cannotBlock: "ConfigChange hooks cannot block in sxh (the change is already applied)"},
		hooks.ConfigChange, source, snap.workspace, hooks.Payload{SessionID: sessionID, Source: source, FilePath: file})
}

// monitorShellHooks returns the PreToolUse hooks of the shell tool that
// a command-based monitor call must also run: those matching
// Bash and not already matching the monitor tool.
func monitorShellHooks(list []hooks.Hook, call *agent.ToolCallInfo) []hooks.Hook {
	if call.Name != "Monitor" {
		return nil
	}
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(call.Input, &in) != nil || strings.TrimSpace(in.Command) == "" {
		return nil
	}
	var out []hooks.Hook
	for _, h := range list {
		if h.Event == hooks.PreToolUse && hooks.Match(h.Matcher, shellToolName) && !hooks.Match(h.Matcher, call.Name) {
			out = append(out, h)
		}
	}
	return out
}

// promptSource is the UserPromptSubmit "source" of a turn: empty for a
// typed prompt, otherwise the input's trigger (monitor_event,
// monitor_ended, process_exit, schedule, …) or its source.
// promptAttachments are the images of a prompt for its UserPromptSubmit
// hooks (Claude Code 2.1.348, D348-01; live 2.1.351): each saved to the
// session's tool-results folder as image-<sha256 of the bytes>.<ext>,
// the hook given that path. sxh prompts carry no documents.
func (m *Module) promptAttachments(ctx context.Context, t application.TurnStart) []hooks.PromptAttachment {
	raw := t.Meta[turn.MetaInputImages]
	if raw == "" || m.app == nil {
		return nil
	}
	var images []turn.InputImage
	if json.Unmarshal([]byte(raw), &images) != nil || len(images) == 0 {
		return nil
	}
	dir := ""
	if sess, err := m.app.SessionGet(ctx, t.SessionID); err == nil && sess != nil {
		dir = m.app.NamedToolResultsDir(ctx, sess)
	}
	out := make([]hooks.PromptAttachment, 0, len(images))
	for _, im := range images {
		a := hooks.PromptAttachment{Type: "image", MediaType: im.MediaType}
		if data, err := base64.StdEncoding.DecodeString(im.Data); err == nil && dir != "" {
			sum := sha256.Sum256(data)
			ext := strings.TrimPrefix(im.MediaType, "image/")
			if ext == "jpeg" {
				ext = "jpg"
			}
			path := filepath.Join(dir, "image-"+hex.EncodeToString(sum[:])+"."+ext)
			if _, err := os.Stat(path); err == nil {
				a.FilePath = path
			} else if os.MkdirAll(dir, 0o700) == nil && os.WriteFile(path, data, 0o600) == nil {
				a.FilePath = path
			}
		}
		out = append(out, a)
	}
	return out
}

func promptSource(t application.TurnStart) string {
	if t.Source == application.SourceUser || t.Source == "" {
		return ""
	}
	if tr := t.Meta["trigger"]; tr != "" {
		return tr
	}
	return t.Source
}

// EnvHookHeartbeat is Claude Code's CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS
// (envx alias SXH_HOOK_HEARTBEAT_INTERVAL_MS).
const EnvHookHeartbeat = "CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS"

// HookHeartbeatInterval is the hook heartbeat interval: the variable in
// milliseconds (at least 100), 0 (no heartbeat) when unset or invalid.
func HookHeartbeatInterval() time.Duration {
	v, ok := envx.Lookup(EnvHookHeartbeat)
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return 0
	}
	return max(time.Duration(n)*time.Millisecond, 100*time.Millisecond)
}

// hookHeartbeat sends hook.progress {heartbeat: true, elapsed_ms} every
// interval until stop is closed.
func (m *Module) hookHeartbeat(ctx context.Context, hr hookRun, ev string, total int, status string, every time.Duration, stop <-chan struct{}) {
	start := time.Now()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-t.C:
		}
		p := map[string]any{"event": ev, "state": "running", "index": 1, "total": total, "status": status,
			"heartbeat": true, "elapsed_ms": time.Since(start).Milliseconds()}
		if hr.turnID != "" {
			p["turn_id"] = hr.turnID
		}
		if hr.tool != "" {
			p["tool"] = hr.tool
		}
		m.app.Events().Ephemeral(ctx, hr.log, EventHookProgress, p)
	}
}
