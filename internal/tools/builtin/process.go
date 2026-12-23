package builtin

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// ShellRunner runs Bash commands through the daemon's process
// manager (internal/procs): foreground runs stay promotable to the
// background while they run (tool.background, auto-background), and
// run_in_background starts a managed process. The application installs
// one in ShellConfig.Runner.
type ShellRunner interface {
	// RunShell runs a command and waits for it, unless it is promoted:
	// then bg is set and res holds the output captured so far.
	RunShell(ctx context.Context, req ShellRequest) (res execution.Result, bg *BackgroundProcess, err error)
	// StartBackground starts a managed background process owned by the
	// session and returns at once.
	StartBackground(ctx context.Context, req ShellRequest) (*BackgroundProcess, error)
}

// ShellRequest is one Bash command for a ShellRunner.
type ShellRequest struct {
	SessionID, TurnID, CallID string
	Command                   string
	// Argv, when set, runs the command (the shell wrapped it already);
	// Description is the call's short summary (the process name).
	Argv           []string
	Description    string
	Dir            string
	Env            []string
	Timeout        time.Duration
	MaxOutputBytes int64
	OnOutput       func(stream string, p []byte)
	// OnExit is called when a command that ran in the background has
	// ended (ShellRun.Exited).
	OnExit func(rec procs.Process) procs.ExitNote
}

// BackgroundProcess identifies a managed process started or promoted by
// Bash.
type BackgroundProcess struct {
	ID  string
	PID int
	// Auto is true when the promotion came from auto-background (not
	// from tool.background).
	Auto bool
	// LogPath is the process log: the output file the model reads.
	LogPath string
	// After is how long an auto-backgrounded command had run; Timeout
	// is the call's timeout (both zero for run_in_background).
	After, Timeout time.Duration
	// ForMessage is true when the command was moved so that a message
	// that arrived while it ran reaches the model (send now, a message
	// from another agent).
	ForMessage bool
	// ForAgentReport is true when it was moved after a minute so that a
	// subagent's message or report is read (Claude Code's
	// backgroundedForAgentReport).
	ForAgentReport bool
	// Limit is the session's background time limit (0 = none): the
	// command is stopped when it has run this long in the background.
	Limit time.Duration
	// EndsWithCaller: a subagent its caller waits for started it, and
	// it is ended with that subagent's final response.
	EndsWithCaller bool
}

// backgroundEndsText is what Claude Code 2.1.354 tells a subagent its
// caller waits for instead of "You will be notified when it completes."
// (live, zfgbash, zfhfg).
const backgroundEndsText = "If it exits while you are still working you will be notified, but it is terminated when you give your final response and no notification can follow that \u2014 so do not end your turn to wait for it; if you need its result, wait for it before giving your final response."

// backgroundLimitText is Claude Code's XXr: what a moved command is told
// about the background time limit; "" without one.
func backgroundLimitText(limit time.Duration, forMessage bool) string {
	if limit <= 0 {
		return ""
	}
	plus := ""
	if forMessage {
		plus = " (plus the timeout it was started with, up to the background maximum)"
	}
	return "If it is still running after " + procs.DurationText(limit) + " in the background" + plus + ", it will be stopped and you will be notified."
}

// BackgroundParamText is Claude Code 2.1.351's run_in_background
// parameter description in a session with a background time limit
// (-p; parity harness 2026-12-17, 2.1.341's longer text before).
func BackgroundParamText(limit, max time.Duration) string {
	return fmt.Sprintf("Set to true to run this command in the background. With it, `timeout` limits how long the command may run in the background before it is stopped (default %d ms, max %d ms). If a command needs longer, split it or first tell the user, who can raise the max with BASH_MAX_TIMEOUT_MS.", limit.Milliseconds(), max.Milliseconds())
}

// BackgroundTimeoutText is what Claude Code 2.1.339's Bash description
// says about `timeout` with run_in_background in such a session, after
// "re-invokes you when it exits." (parity harness, 2026-12-09).
func BackgroundTimeoutText(limit, max time.Duration) string {
	return fmt.Sprintf(" With it, `timeout` is how long the command may run in the background (default %d, max %d); at that limit it is stopped and you are re-invoked.",
		limit.Milliseconds(), max.Milliseconds())
}

func (t *executeShell) request(cc tools.CallContext, command string, opts execution.Options) ShellRequest {
	return ShellRequest{
		SessionID: cc.SessionID, TurnID: cc.TurnID, CallID: cc.CallID, Command: command,
		Dir: opts.Dir, Env: opts.Env, Timeout: opts.Timeout, MaxOutputBytes: opts.MaxOutputBytes,
		OnOutput: opts.OnOutput,
	}
}

// startBackground starts the command as a managed process in the
// session's current working directory. A background command does not
// move that directory.
func (t *executeShell) startBackground(ctx context.Context, cc tools.CallContext, a shellArgs) (tools.Result, error) {
	if t.cfg.Runner == nil || cc.SessionID == "" {
		return tools.Result{Output: "run_in_background is not available here: no process manager runs this session", IsError: true}, nil
	}
	run, err := t.prepare(ctx, cc, a, false)
	if err != nil {
		return prepareFailed(err), nil
	}
	req := t.request(cc, a.Command, execution.Options{Dir: run.Dir, Env: run.Env})
	req.Argv, req.Description, req.OnExit = run.Argv, a.Description, run.Exited
	// With run_in_background the call's `timeout` is how long the
	// command may run in the background (a session with a background
	// time limit; the runner ignores it otherwise).
	req.Timeout = 0
	var cutTo time.Duration
	if a.Timeout > 0 {
		req.Timeout = time.Duration(a.Timeout) * time.Millisecond
		// "A longer `timeout` is cut to the max" (Claude Code 2.1.341).
		if max := t.cfg.BackgroundMax; t.cfg.BackgroundLimit > 0 && max > 0 && req.Timeout > max {
			req.Timeout, cutTo = max, max
		}
	}
	bg, err := t.cfg.Runner.StartBackground(ctx, req)
	if err != nil {
		if run.Cleanup != nil {
			run.Cleanup()
		}
		return tools.Result{Output: "could not start the background process: " + err.Error(), IsError: true}, nil
	}
	data := map[string]any{"process_id": bg.ID, "pid": bg.PID, "backgrounded": true, "cwd": run.Dir}
	if cutTo > 0 {
		// Claude Code 2.1.341's Bash output field: the time limit of a
		// command started in the background, set only when it is
		// shorter than the requested timeout.
		data["backgroundTimeoutCutToMs"] = cutTo.Milliseconds()
	}
	if run.Sandboxed {
		data["sandboxed"] = true
	} else if run.SandboxNote != "" {
		data["sandbox_note"] = run.SandboxNote
	}
	if a.Description != "" {
		data["description"] = a.Description
	}
	// Claude Code 2.1.341's backgroundTimeoutCutToMs: the time limit of
	// a command started in the background, set only when it is shorter
	// than the `timeout` asked for (the runner cuts it to the maximum).
	if t.backgrounds() && t.cfg.BackgroundLimit > 0 && t.cfg.BackgroundMax > 0 && a.Timeout > 0 &&
		time.Duration(a.Timeout)*time.Millisecond > t.cfg.BackgroundMax {
		data["backgroundTimeoutCutToMs"] = t.cfg.BackgroundMax.Milliseconds()
	}
	return tools.Result{Output: backgroundStartText(t.withLimit(ctx, bg), t.cfg.Unattended) + backgroundCwdHint(a.Command, run.Dir), Data: data}, nil
}

// backgroundCwdHint is Claude Code's note under the result of a
// backgrounded command that contains a directory-change builtin (cd,
// pushd, popd, chdir): the session's working directory did not move.
// "" for any other command.
func backgroundCwdHint(command, dir string) string {
	changes := false
	for _, p := range shellSeparators.Split(command, -1) {
		if w := strings.Fields(p); len(w) > 0 {
			switch w[0] {
			case "cd", "pushd", "popd", "chdir":
				changes = true
			}
		}
	}
	if !changes {
		return ""
	}
	if dir == "" {
		return "\nSession cwd is as it was; directory changes made by the backgrounded command do not apply to subsequent commands."
	}
	return "\nSession cwd remains " + dir + "; directory changes made by the backgrounded command do not apply to subsequent commands."
}

// backgroundStartText is Claude Code 2.1.337's run_in_background result
// in an interactive session (docs/cc-parity/background-wakeup.md §2.1),
// with sxh tool names: the model is told that it will be notified and
// that it must not poll the output file or sleep while it waits. A
// session nobody watches (unattended: -p, the SDK) gets Claude Code
// 2.1.351's print-mode text (parity harness bgbash, 2026-12-17).
func backgroundStartText(bg *BackgroundProcess, unattended bool) string {
	if bg.EndsWithCaller && bg.LogPath != "" {
		return fmt.Sprintf("Command running in background with ID: %s. Output is being written to: %s. "+backgroundEndsText+" To check interim output, use Read on that file path.", bg.ID, bg.LogPath)
	}
	if unattended && bg.LogPath != "" {
		return fmt.Sprintf("Command running in background with ID: %s. Output is being written to: %s. You will be notified when it completes. To check interim output, use Read on that file path.", bg.ID, bg.LogPath)
	}
	if bg.LogPath == "" {
		return fmt.Sprintf("Command running in background with ID: %s. You will be notified when it completes \u2014 do not poll it or sleep while waiting.", bg.ID)
	}
	return fmt.Sprintf("Command running in background with ID: %s. Output is being written to: %s. You will be notified when it completes \u2014 do not poll that file or sleep while waiting. Read the file only if the user asks for progress, or if you need a line it prints before you can go on, such as a server's ready line or port.", bg.ID, bg.LogPath)
}

// roundSeconds is Claude Code's Math.max(1, Math.round(ms/1000)).
func roundSeconds(d time.Duration) int64 {
	n := (d + 500*time.Millisecond) / time.Second
	if n < 1 {
		n = 1
	}
	return int64(n)
}

func backgroundedResult(res execution.Result, bg *BackgroundProcess, unattended bool) tools.Result {
	// One stream (MergeOutput): the output in the order it was written.
	out := strings.TrimSpace(string(res.Stdout))
	if errOut := strings.TrimSpace(string(res.Stderr)); errOut != "" {
		out = strings.TrimSpace(out + "\n" + errOut)
	}
	return tools.Result{
		Output: movedText(bg, out, unattended),
		Data:   backgroundedData(bg),
	}
}

// withLimit returns bg with the session's background time limit, and
// whether it ends with the calling subagent.
func (t *executeShell) withLimit(ctx context.Context, bg *BackgroundProcess) *BackgroundProcess {
	if bg != nil {
		bg.EndsWithCaller = t.cfg.EndsWithCaller != nil && t.cfg.EndsWithCaller(ctx)
		bg.Limit = t.cfg.BackgroundLimit
	}
	return bg
}

func backgroundedData(bg *BackgroundProcess) map[string]any {
	data := map[string]any{"process_id": bg.ID, "pid": bg.PID, "backgrounded": true, "auto": bg.Auto, "output_file": bg.LogPath}
	if bg.ForMessage {
		data["for_message"] = true
		// Claude Code's Bash output fields.
		data["backgroundedToDeliverMessage"] = true
	}
	if bg.ForAgentReport {
		data["backgroundedForAgentReport"] = true
	}
	return data
}

// movedText is backgroundedText, but for a timeout of less than a
// second, which reads as a command started in the background (Claude
// Code 2.1.354, live, zstrict: timeout 5).
func movedText(bg *BackgroundProcess, soFar string, unattended bool) string {
	if bg.Auto && !bg.ForMessage && bg.Timeout > 0 && bg.Timeout < time.Second && soFar == "" {
		return backgroundStartText(bg, unattended)
	}
	return backgroundedText(bg, soFar)
}

// backgroundedText is Claude Code 2.1.337's text for a foreground command
// moved to the background (by the user, for a message the user sent, or
// at the auto-background limit), with sxh tool names, after the output
// read so far (docs/cc-parity/background-wakeup.md §2.2).
func backgroundedText(bg *BackgroundProcess, soFar string) string {
	where := ""
	if bg.LogPath != "" {
		where = " Output is being written to: " + bg.LogPath + "."
	}
	var msg string
	// told: the model is told what follows (not for the user's Ctrl+B,
	// which Claude Code reports with the one sentence).
	told := true
	// unfinished: the command is still needed (a message cut the wait).
	unfinished := false
	switch {
	case bg.ForMessage:
		msg = "Command was moved to the background (ID: " + bg.ID + ") so that a message that arrived while it was running can reach you; it was not interrupted." + where
		unfinished = true
	case !bg.Auto:
		msg = "Command was manually backgrounded by user with ID: " + bg.ID + "." + where
		told = false
		if lt := backgroundLimitText(bg.Limit, false); lt != "" {
			msg += " " + lt
		}
	case bg.After > 0 && bg.Timeout > 0 && bg.After < bg.Timeout:
		msg = fmt.Sprintf("Command was moved to the background (ID: %s) after running for %ds.%s", bg.ID, roundSeconds(bg.After), where)
	default:
		limit := bg.Timeout
		if limit <= 0 {
			limit = bg.After
		}
		msg = fmt.Sprintf("Command did not complete within its %ds timeout and was moved to the background (ID: %s).%s", roundSeconds(limit), bg.ID, where)
	}
	if told {
		if bg.EndsWithCaller {
			msg += " " + backgroundEndsText
		} else {
			msg += " You will be notified when it completes."
		}
		if unfinished {
			// Claude Code 2.1.354 (live, ystop/queued).
			msg += " Until then it has not finished, whatever its output shows, so do not start a step that needs its result."
		}
		if lt := backgroundLimitText(bg.Limit, bg.ForMessage); lt != "" && !bg.EndsWithCaller {
			msg += " " + lt
		}
		msg += " It is running now: do not start a second copy while it runs."
		if bg.Auto && strings.TrimSpace(soFar) == "" {
			msg += " No output had been read from it when it was moved. A program that buffers its output, or a pipe into one such as tail, can keep the output file empty until the command finishes."
		}
		if bg.LogPath != "" {
			msg += " To check interim output, use Read on that file path."
		}
	}
	if soFar != "" {
		return soFar + "\n" + msg
	}
	return msg
}

// ProcessTools returns the agent's process and monitor tools for one
// session: TaskStop and Monitor. They act only on processes and
// monitors of that session.
// mon are the daemon's additions to Monitor; stoppers are tried, in
// order, for an id that names no process or monitor of the session.
//
// running lists, for the "No task found" answer, what the session has
// running (nil: nothing is listed).
func ProcessTools(m *procs.Manager, ws *workspace.Workspace, info SessionInfo, mon MonitorHooks, running TaskStopRunning, stoppers ...TaskStopper) []tools.Tool {
	if m == nil {
		return nil
	}
	b := procTool{m: m, ws: ws, sessionID: info.SessionID, mon: mon, running: running, stoppers: stoppers}
	return []tools.Tool{&processStop{b}, &monitorTool{b}}
}

type procTool struct {
	stoppers  []TaskStopper
	running   TaskStopRunning
	mon       MonitorHooks
	m         *procs.Manager
	ws        *workspace.Workspace
	sessionID string
}

func (b procTool) session(ctx context.Context) string {
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" {
		return cc.SessionID
	}
	return b.sessionID
}

// process loads a process of the calling session.
func (b procTool) process(ctx context.Context, id string) (*procs.Process, error) {
	if strings.TrimSpace(id) == "" {
		return nil, fmt.Errorf("process_id is required")
	}
	rec, err := b.m.Get(ctx, id)
	if err != nil || rec.SessionID != b.session(ctx) {
		return nil, fmt.Errorf("no process %s in this session", id)
	}
	return rec, nil
}

func describeProcess(p *procs.Process) string {
	var b strings.Builder
	fmt.Fprintf(&b, "process %s", p.ID)
	if p.Name != "" {
		fmt.Fprintf(&b, " %q", p.Name)
	}
	switch p.Status {
	case procs.StatusRunning:
		fmt.Fprintf(&b, ": running (pid %d, for %s)", p.PID, time.Since(p.StartedAt).Round(time.Second))
	case procs.StatusExited:
		fmt.Fprintf(&b, ": exited with code %d", deref(p.ExitCode))
	case procs.StatusKilled:
		b.WriteString(": stopped")
		if p.Signal != "" {
			fmt.Fprintf(&b, " (signal %s)", p.Signal)
		}
	case procs.StatusLost:
		b.WriteString(": lost (it was running when the daemon stopped)")
	}
	if p.Detail != "" && p.Status != procs.StatusRunning {
		fmt.Fprintf(&b, " — %s", p.Detail)
	}
	if p.EndedAt != nil {
		fmt.Fprintf(&b, " after %s", p.EndedAt.Sub(p.StartedAt).Round(time.Millisecond))
	}
	fmt.Fprintf(&b, "; %d bytes of output\nCommand: %s", p.OutputBytes, p.Command)
	return b.String()
}

func deref(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

// ---- TaskStop ----

// TaskStopper stops a task of another kind than a background command
// or a monitor (an MCP call moved to the background, a background
// agent) for TaskStop. ok is false when id names no such task of the
// session.
type TaskStopper func(ctx context.Context, sessionID, id string) (res tools.Result, ok bool)

// TaskStopRunning returns the sentences that follow TaskStop's "No task
// found with ID: <id>" (Claude Code 2.1.351 and later), each a list of
// what the session has running, in Claude Code's order, for example
// "Background agents running or waiting: <id> (<description>)".
type TaskStopRunning func(ctx context.Context, sessionID string) []string

// noTaskFound is TaskStop's answer for an id that names nothing of the
// session: Claude Code's "No task found with ID: <id>", then ". " and
// each list of what runs (captures cc-2.1.353/task-stop-unknown).
func (b procTool) noTaskFound(ctx context.Context, id string) tools.Result {
	text := "No task found with ID: " + id
	if b.running != nil {
		for _, s := range b.running(ctx, b.session(ctx)) {
			text += ". " + s
		}
	}
	return tools.Result{Output: tools.ToolUseError(text), IsError: true}
}

func (b procTool) stopOther(ctx context.Context, id string) (tools.Result, bool) {
	for _, f := range b.stoppers {
		if f == nil {
			continue
		}
		if res, ok := f(ctx, b.session(ctx), id); ok {
			return res, true
		}
	}
	return tools.Result{}, false
}

// The kinds of task in TaskStop's result.
const (
	TaskShell    = "local_bash" // also a monitor's command
	TaskAgent    = "local_agent"
	TaskWorkflow = "local_workflow"
	TaskMCP      = "mcp_task"
)

// TaskStopped is TaskStop's result as Claude Code 2.1.354 writes it:
// what was stopped, as JSON (captures cc-2.1.354/told/zts). command is
// a shell's command, an agent's or a workflow's description.
func TaskStopped(id, kind, command string) string {
	return TaskStoppedWith(fmt.Sprintf("Successfully stopped task: %s (%s)", id, command), id, kind, command)
}

// TaskStoppedWith is TaskStopped with a message of its own.
func TaskStoppedWith(message, id, kind, command string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(struct {
		Message string `json:"message"`
		TaskID  string `json:"task_id"`
		Type    string `json:"task_type"`
		Command string `json:"command"`
	}{message, id, kind, command})
	return strings.TrimSuffix(b.String(), "\n")
}

// TaskNotRunning is TaskStop's refusal for a task that has ended: ref is
// the id or name it was called with.
func TaskNotRunning(ref, status string) string {
	return tools.ToolUseError(fmt.Sprintf("Task %s is not running (status: %s)", ref, status))
}

// processStop is Claude Code's TaskStop: it stops a background process
// or a monitor of this session by its id.
type processStop struct{ procTool }

func (t *processStop) Definition() tools.Definition {
	return tools.Definition{
		Name:        "TaskStop",
		Description: ClaudeCodeDescription("TaskStop"),
		InputSchema: ClaudeCodeSchema("TaskStop"),
		Effects:     []tools.Effect{tools.EffectShell},
		ResourceKey: "task_id|shell_id|process_id",
	}
}

// Summary names the task for approvals (any of the id spellings).
func (t *processStop) Summary(input json.RawMessage) string {
	return "Stop task " + stopID(input)
}

func stopID(input json.RawMessage) string {
	var a struct {
		TaskID    string `json:"task_id"`
		ShellID   string `json:"shell_id"`
		ProcessID string `json:"process_id"`
	}
	_ = json.Unmarshal(input, &a)
	for _, id := range []string{a.TaskID, a.ShellID, a.ProcessID} {
		if strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

func (t *processStop) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		TaskID    string `json:"task_id"`
		ShellID   string `json:"shell_id"`
		ProcessID string `json:"process_id"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	id := stopID(input)
	if id == "" {
		return tools.Result{Output: tools.ToolUseError("Missing required parameter: task_id"), IsError: true}, nil
	}
	rec, err := t.process(ctx, id)
	if err != nil {
		if res, ok := t.stopOther(ctx, id); ok {
			return res, nil
		}
		return t.stopMonitor(ctx, id)
	}
	if rec.Status.Terminal() {
		// Claude Code forgets a command and a monitor when they end.
		return t.noTaskFound(ctx, id), nil
	}
	out, err := t.m.Stop(ctx, rec.ID, "", "stopped by agent")
	if err != nil {
		return tools.Result{Output: "stop: " + err.Error(), IsError: true}, nil
	}
	return tools.Result{
		Output: TaskStopped(out.ID, TaskShell, out.Command),
		Data:   map[string]any{"process_id": out.ID, "status": string(out.Status)},
	}, nil
}

// stopMonitor stops a monitor of this session for TaskStop.
func (t *processStop) stopMonitor(ctx context.Context, id string) (tools.Result, error) {
	mon, err := t.m.GetMonitor(ctx, id)
	if err != nil || mon.SessionID != t.session(ctx) || mon.State != procs.MonitorActive {
		return t.noTaskFound(ctx, id), nil
	}
	out, err := t.m.StopMonitor(ctx, mon.ID, "stopped by agent")
	if err != nil {
		return tools.Result{Output: "stop: " + err.Error(), IsError: true}, nil
	}
	what := out.Command
	if what == "" {
		what = out.Description
	}
	return tools.Result{
		Output: TaskStopped(out.ID, TaskShell, what),
		Data:   map[string]any{"monitor_id": out.ID, "state": string(out.State)},
	}, nil
}

// ---- monitor ----

type monitorTool struct{ procTool }

func (t *monitorTool) Definition() tools.Definition {
	desc, schema := monitorTexts(t.mon.maxDeadline(context.Background(), t.sessionID))
	return tools.Definition{
		Name:        "Monitor",
		Description: desc + t.mon.promptSuffix(t.sessionID),
		InputSchema: schema,
		Effects:     []tools.Effect{tools.EffectShell},
		ResourceKey: "command",
	}
}

// Summary describes a monitor call for approvals.
func (t *monitorTool) Summary(input json.RawMessage) string {
	var a struct {
		Description string          `json:"description"`
		Command     string          `json:"command"`
		ProcessID   string          `json:"process_id"`
		WS          *procs.WSSource `json:"ws"`
	}
	_ = json.Unmarshal(input, &a)
	target := a.Command
	switch {
	case target != "":
	case a.WS != nil:
		target = "websocket " + a.WS.URL
	default:
		target = "process " + a.ProcessID
	}
	return "Monitor: " + a.Description + "\n" + target
}

func (t *monitorTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Description     string   `json:"description"`
		Command         string   `json:"command"`
		ProcessID       string   `json:"process_id"`
		Pattern         string   `json:"pattern"`
		DeadlineSeconds int      `json:"deadline_seconds"`
		TimeoutMS       *float64 `json:"timeout_ms"`
		WS              *struct {
			URL       string   `json:"url"`
			Protocols []string `json:"protocols"`
		} `json:"ws"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if a.DeadlineSeconds < 0 {
		return tools.Result{Output: "deadline_seconds must be positive", IsError: true}, nil
	}
	deadline := time.Duration(a.DeadlineSeconds) * time.Second
	if a.TimeoutMS != nil {
		if *a.TimeoutMS < 1000 || *a.TimeoutMS > 3600000 {
			return tools.Result{Output: "timeout_ms must be between 1000 and 3600000", IsError: true}, nil
		}
		deadline = time.Duration(*a.TimeoutMS) * time.Millisecond
	}
	sid := t.session(ctx)
	if sid == "" {
		return tools.Result{Output: "monitor needs a session", IsError: true}, nil
	}
	deadline = min(deadline, t.mon.maxDeadline(ctx, sid))
	cc, _ := tools.CallFrom(ctx)
	spec := procs.MonitorSpec{
		SessionID: sid, TurnID: cc.TurnID, Command: a.Command, ProcessID: a.ProcessID,
		Description: a.Description, Pattern: a.Pattern, Deadline: deadline, CallID: cc.CallID,
	}
	if a.WS != nil {
		spec.WS = &procs.WSSource{URL: a.WS.URL, Protocols: a.WS.Protocols}
	}
	if a.Command != "" || a.WS != nil {
		spec.Cwd = t.ws.Root()
	}
	sandboxed := false
	if a.Command != "" && t.mon.Shell != nil {
		// The command runs as Bash's would: in the sandbox when the
		// session's sandbox takes it (its permission check counted on
		// that, sandbox.go sandboxCall).
		run, err := t.mon.Shell.PrepareShell(ctx, ShellPrepare{
			SessionID: sid, TurnID: cc.TurnID, CallID: cc.CallID, Command: a.Command,
			Roots: append([]string{}, t.ws.ExtraRoots()...),
		})
		if err != nil {
			return prepareFailed(err), nil
		}
		spec.Argv, spec.Env, spec.Cwd = run.Argv, run.Env, run.Dir
		sandboxed = run.Sandboxed
		if run.Cleanup != nil {
			var once sync.Once
			spec.OnExit = func() { once.Do(run.Cleanup) }
		}
	}
	mon, err := t.m.StartMonitor(ctx, spec)
	if err != nil {
		if spec.OnExit != nil {
			spec.OnExit()
		}
		msg := err.Error()
		for _, e := range []error{procs.ErrInvalid, procs.ErrNotFound, procs.ErrConflict, procs.ErrLimit} {
			if errors.Is(err, e) {
				msg = strings.TrimPrefix(strings.TrimPrefix(msg, e.Error()), ": ")
			}
		}
		return tools.Result{Output: "could not start the monitor: " + msg, IsError: true}, nil
	}
	data := monitorStartedData(mon)
	if sandboxed {
		data["sandboxed"] = true
	}
	ends := mon.State == procs.MonitorActive && t.mon.endsWithCaller(ctx, sid)
	if ends {
		data["ends_with_final_response"] = true
	}
	return tools.Result{Output: monitorStartedText(mon, a.ProcessID != "", ends), Data: data}, nil
}

// monitorStartedData is the structured result of a started monitor;
// timeout_ms is what clients show ("timeout 5m").
func monitorStartedData(mon *procs.Monitor) map[string]any {
	data := map[string]any{"monitor_id": mon.ID, "process_id": mon.ProcessID, "state": string(mon.State)}
	if mon.DeadlineAt != nil {
		data["timeout_ms"] = mon.DeadlineAt.Sub(mon.CreatedAt).Round(time.Second).Milliseconds()
	}
	return data
}

// monitorStartedText is Claude Code 2.1.337's Monitor result
// (docs/cc-parity/background-wakeup.md §2.4): "Monitor started (task
// <id>, expires in <t> unless the source ends first; you get one notice
// at expiry — re-arm if you still need the watch). You will be notified
// on each event. …", with the sxh extras (an existing process, a
// pattern) after it. endsWithCaller is the text of 2.1.346 for a
// monitor that a synchronous subagent starts: it is stopped at that
// subagent's final response (live probe, captures cc-2.1.346/gap-wave-p4).
func monitorStartedText(mon *procs.Monitor, existing, endsWithCaller bool) string {
	var b strings.Builder
	// Claude Code's text for a monitor without a deadline (`persistent`).
	timeout := "persistent \u2014 runs until TaskStop or session end"
	if mon.DeadlineAt != nil {
		timeout = "expires in " + ccDuration(mon.DeadlineAt.Sub(mon.CreatedAt).Round(time.Second)) +
			" unless the source ends first; you get one notice at expiry \u2014 re-arm if you still need the watch"
	}
	if mon.State != procs.MonitorActive {
		fmt.Fprintf(&b, "Monitor %s already ended (%s): %s", mon.ID, mon.EndReason, mon.EndDetail)
		return b.String()
	}
	if endsWithCaller {
		fmt.Fprintf(&b, "Monitor started (task %s, %s). You will be notified on each event only while you are still working: it is stopped when you give your final response, so do not end your turn to wait for it. If you need its result, wait for it first with a foreground Bash command, such as `until <check>; do sleep 2; done`, and then reply.", mon.ID, timeout)
	} else {
		fmt.Fprintf(&b, "Monitor started (task %s, %s). You will be notified on each event. Keep working \u2014 do not poll or sleep. Events may arrive while you are waiting for the user \u2014 an event is not their reply.", mon.ID, timeout)
	}
	if existing {
		fmt.Fprintf(&b, " It watches the new output of process %s.", mon.ProcessID)
	}
	if mon.Pattern != "" {
		fmt.Fprintf(&b, " Only lines matching %q are delivered.", mon.Pattern)
	}
	return b.String()
}

// ccDuration is Claude Code's duration text with hideTrailingZeros (the
// bundle's Mn): "20s", "5m", "1m 30s", "1h", "1h 5m", "1h 0m 5s",
// "2d 3h".
func ccDuration(d time.Duration) string { return procs.DurationText(d) }
