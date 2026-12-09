package extmodule

import (
	"context"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/hooks"
)

// Hook rows (EXT-01): what Claude Code 2.1.337 shows in the transcript
// about the hooks of one event. Each row is a system item the model
// never reads; its subtype is Claude Code's attachment type
// (hook_non_blocking_error, hook_blocking_error,
// hook_stopped_continuation, hook_system_message, hook_cancelled,
// hook_success, async_hook_response) or
// its stop_hook_summary system message. The TUI draws them
// (internal/tui/transcript/hook_rows.go) and the ~/.sxh/projects
// transcript writes them in Claude Code's shape (internal/homestore).

// Subtypes of the hook rows.
const (
	RowHookNonBlockingError = "hook_non_blocking_error"
	RowHookBlockingError    = "hook_blocking_error"
	RowHookStopped          = "hook_stopped_continuation"
	RowHookSystemMessage    = "hook_system_message"
	RowHookCancelled        = "hook_cancelled"
	// RowHookSuccess is the row of a hook that ran and succeeded. No
	// client draws it (Claude Code 2.1.339 writes it to the transcript
	// only, where its doctor skill counts the hook runs).
	RowHookSuccess       = "hook_success"
	RowStopHookSummary   = "stop_hook_summary"
	RowAsyncHookResponse = "async_hook_response"
)

// nonBlockingPrefix starts the stderr of Claude Code's
// hook_non_blocking_error for an exit code other than 0 and 2.
const nonBlockingPrefix = "Failed with non-blocking status code: "

// stoppedDefault is Claude Code's reason of a hook that answered
// continue: false without a stopReason.
const (
	stoppedDefault     = "Execution stopped by hook"
	stopStoppedDefault = "Stop hook prevented continuation"
)

// stoppedReason is the reason shown for a hook's continue: false.
func stoppedReason(ev string, o hooks.Outcome) string {
	if o.StopReason != "" {
		return o.StopReason
	}
	if ev == hooks.PreToolUse || ev == hooks.PostToolUse {
		return "Execution stopped by " + ev + " hook"
	}
	return stoppedDefault
}

// noBlockRow lists the events whose blocking error has no row of its own:
// a PreToolUse block is the call's error, a PermissionRequest block its
// denial, a prompt block ends the turn with its own message, and the
// Stop events have their summary.
var noBlockRow = map[string]bool{
	hooks.PreToolUse: true, hooks.PermissionRequest: true,
	hooks.UserPromptSubmit: true, hooks.UserPromptExpansion: true,
	hooks.Stop: true, hooks.SubagentStop: true,
}

// hookRows stores the rows of one dispatch. o.Blocked of an event that
// cannot block was already cleared by run (the exit code 2 remains).
func (m *Module) hookRows(ctx context.Context, hr hookRun, ev, subject string, res hooks.Result) {
	if hr.log == "" || len(res.Outcomes) == 0 {
		return
	}
	if ev == hooks.Stop || ev == hooks.SubagentStop {
		m.stopHookSummary(ctx, hr, ev, res)
		return
	}
	name := hooks.HookName(ev, subject)
	for _, o := range res.Outcomes {
		if o.Async {
			continue
		}
		base := func(subtype string) map[string]any {
			row := map[string]any{
				"subtype": subtype, "hook_name": name, "hook_event": ev,
				"command": clipText(o.Hook.Label(), maxEventCommand),
			}
			if hr.callID != "" {
				row["tool_use_id"] = hr.callID
			}
			return row
		}
		if hookSucceeded(o) {
			// Claude Code writes the run before what the hook said.
			row := base(RowHookSuccess)
			row["content"] = successContent(o)
			row["stdout"], row["stderr"], row["exit_code"] = clipText(o.Stdout, 2000), clipText(o.Stderr, 2000), 0
			row["duration_ms"] = o.Duration.Milliseconds()
			m.hookRow(ctx, hr, row)
		}
		if o.SystemMessage != "" {
			row := base(RowHookSystemMessage)
			row["text"] = name + " says: " + o.SystemMessage
			row["content"] = o.SystemMessage
			m.hookRow(ctx, hr, row)
		}
		switch {
		case o.Stopped:
			reason := stoppedReason(ev, o)
			row := base(RowHookStopped)
			row["text"] = name + " hook stopped Claude: " + reason
			row["message"] = reason
			m.hookRow(ctx, hr, row)
		case o.Blocked && !noBlockRow[ev]:
			msg := hooks.BlockingError(o)
			row := base(RowHookBlockingError)
			row["text"] = name + " hook returned blocking error: " + msg
			row["blocking_error"] = msg
			m.hookRow(ctx, hr, row)
		case o.TimedOut && ev == hooks.UserPromptSubmit && !o.Blocked:
			row := base(RowHookCancelled)
			row["text"] = name + " hook timed out"
			row["timed_out"] = true
			row["timeout_ms"] = hooks.TimeoutOf(o.Hook).Milliseconds()
			m.hookRow(ctx, hr, row)
		case !o.Blocked && (o.NonBlockingError() || o.ExitCode == 2):
			stderr, code := nonBlockingStderr(o)
			row := base(RowHookNonBlockingError)
			row["text"] = name + " hook error: " + stderr
			row["stderr"], row["stdout"], row["exit_code"] = stderr, clipText(o.Stdout, 2000), code
			row["duration_ms"] = o.Duration.Milliseconds()
			m.hookRow(ctx, hr, row)
		}
	}
}

// hookSucceeded reports a hook that ran to the end without an error, a
// block, a stop or a timeout.
func hookSucceeded(o hooks.Outcome) bool {
	return o.ExitCode == 0 && !o.Failed && !o.Invalid && !o.TimedOut && !o.Blocked && !o.Stopped && !o.Async
}

// successContent is the content of Claude Code's hook_success row: what
// the hook printed, or nothing when it answered with JSON.
func successContent(o hooks.Outcome) string {
	out := strings.TrimSpace(o.Stdout)
	if strings.HasPrefix(out, "{") {
		return ""
	}
	return clipText(out, 2000)
}

// nonBlockingStderr is the stderr and exit code of Claude Code's
// hook_non_blocking_error: "Failed with non-blocking status code:
// <stderr or No stderr output>" for an exit code other than 0 and 2,
// the plain message for an exit code 2 that cannot block and for a hook
// that could not run or answered with JSON it may not use.
func nonBlockingStderr(o hooks.Outcome) (string, int) {
	msg := strings.TrimSpace(o.Message)
	if o.ExitCode > 0 && o.ExitCode != 2 && !o.Invalid && !o.Failed {
		return nonBlockingPrefix + nonEmpty(strings.TrimSpace(o.Stderr), "No stderr output"), o.ExitCode
	}
	if i := strings.Index(msg, ": "); o.ExitCode == 2 && i > 0 && strings.HasSuffix(msg[:i], "cannot block") {
		msg = msg[i+2:] // run's "<Event> hooks cannot block: " explanation
	}
	code := o.ExitCode
	if code <= 0 {
		code = 1
	}
	return nonEmpty(msg, "No stderr output"), code
}

// stopHookSummary stores Claude Code's stop_hook_summary of a Stop or
// SubagentStop dispatch: the hooks that ran, their errors (a blocking
// error included), their additional context and whether one prevented
// the continuation.
func (m *Module) stopHookSummary(ctx context.Context, hr hookRun, ev string, res hooks.Result) {
	infos := make([]map[string]any, 0, len(res.Outcomes))
	errs, failed, extra := []string{}, []int{}, []string{}
	prevented, stopReason, hasOutput := false, "", false
	var total int64
	for _, o := range res.Outcomes {
		info := map[string]any{"command": clipText(o.Hook.Label(), maxEventCommand)}
		if !o.Async {
			info["duration_ms"] = o.Duration.Milliseconds()
			total += o.Duration.Milliseconds()
		}
		infos = append(infos, info)
		switch {
		case o.Async:
		case o.Stopped:
			prevented, stopReason, hasOutput = true, nonEmpty(o.StopReason, stopStoppedDefault), true
		case o.Blocked:
			errs, hasOutput = append(errs, hooks.BlockingError(o)), true
		case o.NonBlockingError():
			failed = append(failed, len(errs))
			msg := strings.TrimSpace(o.Stderr)
			if msg == "" && (o.Failed || o.Invalid) {
				msg = strings.TrimSpace(o.Message)
			}
			if o.ExitCode > 0 && !o.Invalid && !o.Failed {
				msg = nonBlockingPrefix + nonEmpty(msg, "No stderr output")
			}
			errs, hasOutput = append(errs, nonEmpty(msg, "Exit code "+strconv.Itoa(o.ExitCode))), true
		default:
			if strings.TrimSpace(o.Stdout) != "" || strings.TrimSpace(o.Stderr) != "" {
				hasOutput = true
			}
		}
		if o.AdditionalContext != "" && o.JSON {
			extra, hasOutput = append(extra, o.AdditionalContext), true
		}
	}
	n := len(res.Outcomes)
	// The text (what a client without a hook row renderer shows) is
	// empty when Claude Code hides the row: no error, no feedback and
	// no stop.
	text := ""
	if len(errs) > 0 || len(extra) > 0 || prevented {
		text = "Ran " + strconv.Itoa(n) + " stop hook"
		if n != 1 {
			text += "s"
		}
		if prevented {
			text += "\n" + stopReason
		}
		for _, e := range errs {
			text += "\nStop hook error: " + e
		}
		for _, e := range extra {
			text += "\nStop hook feedback: " + e
		}
	}
	row := map[string]any{
		"subtype": RowStopHookSummary, "text": text, "level": "suggestion", "hook_event": ev,
		"hook_count": n, "hook_infos": infos, "hook_errors": errs, "failed_hook_error_indexes": failed,
		"hook_additional_context": extra, "prevented_continuation": prevented,
		"stop_reason": stopReason, "has_output": hasOutput, "total_duration_ms": total,
	}
	m.hookRow(ctx, hr, row)
}

// hookRow stores one row in the session's conversation.
func (m *Module) hookRow(ctx context.Context, hr hookRun, row map[string]any) {
	if hr.log == "" {
		return
	}
	if _, ok := row["tool_use_id"]; !ok && hr.callID != "" {
		row["tool_use_id"] = hr.callID
	}
	if err := m.app.AppendHookRow(context.WithoutCancel(ctx), hr.log, hr.turnID, row); err != nil {
		m.app.Logger().Debug("extensions: hook row not stored", "session", hr.log, "subtype", row["subtype"], "error", err.Error())
	}
}
