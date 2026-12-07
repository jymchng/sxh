package builtin

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// ShellRunner runs execute_shell commands through the daemon's process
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

// ShellRequest is one execute_shell command for a ShellRunner.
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
}

// BackgroundProcess identifies a managed process started or promoted by
// execute_shell.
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
	// the user sent while it ran reaches the model (send now).
	ForMessage bool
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
		return tools.Result{Output: "could not prepare the shell: " + err.Error(), IsError: true}, nil
	}
	req := t.request(cc, a.Command, execution.Options{Dir: run.Dir, Env: run.Env})
	req.Argv, req.Description = run.Argv, a.Description
	bg, err := t.cfg.Runner.StartBackground(ctx, req)
	if err != nil {
		return tools.Result{Output: "could not start the background process: " + err.Error(), IsError: true}, nil
	}
	data := map[string]any{"process_id": bg.ID, "pid": bg.PID, "backgrounded": true, "cwd": run.Dir}
	if run.Sandboxed {
		data["sandboxed"] = true
	} else if run.SandboxNote != "" {
		data["sandbox_note"] = run.SandboxNote
	}
	if a.Description != "" {
		data["description"] = a.Description
	}
	return tools.Result{Output: backgroundStartText(bg) + backgroundCwdHint(a.Command, run.Dir), Data: data}, nil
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
// that it must not poll the output file or sleep while it waits.
func backgroundStartText(bg *BackgroundProcess) string {
	if bg.LogPath == "" {
		return fmt.Sprintf("Command running in background with ID: %s. You will be notified when it completes \u2014 do not poll it or sleep while waiting. Use process_output with that ID only if the user asks for progress, or if you need a line it prints before you can go on, such as a server's ready line or port.", bg.ID)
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

func backgroundedResult(res execution.Result, bg *BackgroundProcess) tools.Result {
	out := strings.TrimSpace(string(res.Stdout))
	if errOut := strings.TrimSpace(string(res.Stderr)); errOut != "" {
		if out != "" {
			out += "\n--- stderr ---\n" + errOut
		} else {
			out = errOut
		}
	}
	return tools.Result{
		Output: backgroundedText(bg, out),
		Data:   backgroundedData(bg),
	}
}

func backgroundedData(bg *BackgroundProcess) map[string]any {
	data := map[string]any{"process_id": bg.ID, "pid": bg.PID, "backgrounded": true, "auto": bg.Auto, "output_file": bg.LogPath}
	if bg.ForMessage {
		data["for_message"] = true
	}
	return data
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
	switch {
	case bg.ForMessage:
		msg = "Command was moved to the background (ID: " + bg.ID + ") so that a message that arrived while it was running can reach you; it was not interrupted." + where
	case !bg.Auto:
		msg = "Command was manually backgrounded by user with ID: " + bg.ID + "." + where
		told = false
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
		msg += " You will be notified when it completes. It is running now: do not start a second copy while it runs. If it is no longer needed, stop it with process_stop."
		if bg.Auto && strings.TrimSpace(soFar) == "" {
			msg += " No output had been read from it when it was moved. A program that buffers its output, or a pipe into one such as tail, can keep the output file empty until the command finishes."
		}
		if bg.LogPath != "" {
			msg += " To check interim output, use read_file on that file path."
		} else {
			msg += " To check interim output, use process_output with that ID."
		}
	}
	if soFar != "" {
		return soFar + "\n" + msg
	}
	return msg
}

// ProcessTools returns the agent's process and monitor tools for one
// session: process_output, process_stop, monitor and monitor_stop. They
// act only on processes and monitors of that session.
func ProcessTools(m *procs.Manager, ws *workspace.Workspace, info SessionInfo) []tools.Tool {
	if m == nil {
		return nil
	}
	b := procTool{m: m, ws: ws, sessionID: info.SessionID}
	return []tools.Tool{&processOutput{b}, &processStop{b}, &monitorTool{b}, &monitorStop{b}}
}

type procTool struct {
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

// ---- process_output ----

type processOutput struct{ procTool }

func (t *processOutput) Definition() tools.Definition {
	return tools.Definition{
		Name:        "process_output",
		Description: "Read the output (stdout and stderr, interleaved) and status of a background process of this session. By default returns the last 50 lines; pass offset to read forward from a byte offset (use next_offset from a previous call).",
		InputSchema: schema(`{"process_id":{"type":"string"},"tail_lines":{"type":"integer","minimum":1,"maximum":1000},"offset":{"type":"integer","minimum":0}}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "process_id",
	}
}

func (t *processOutput) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		ProcessID string `json:"process_id"`
		TailLines int    `json:"tail_lines"`
		Offset    *int64 `json:"offset"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	rec, err := t.process(ctx, a.ProcessID)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	req := procs.LogsRequest{MaxBytes: 32 << 10}
	switch {
	case a.Offset != nil:
		if *a.Offset < 0 {
			return tools.Result{Output: "offset must not be negative", IsError: true}, nil
		}
		req.Offset = *a.Offset
	default:
		req.TailLines = a.TailLines
		if req.TailLines <= 0 {
			req.TailLines = 50
		}
		if req.TailLines > 1000 {
			req.TailLines = 1000
		}
	}
	chunk, eof, err := t.m.Logs(ctx, rec.ID, req)
	if err != nil {
		return tools.Result{Output: "read log: " + err.Error(), IsError: true}, nil
	}
	var b strings.Builder
	b.WriteString(describeProcess(rec))
	text := strings.ToValidUTF8(string(chunk.Chunk), "�")
	switch {
	case len(chunk.Chunk) == 0 && chunk.End == 0:
		b.WriteString("\n(no output yet)")
	case len(chunk.Chunk) == 0:
		fmt.Fprintf(&b, "\n(no output at offset %d; the output ends at %d)", req.Offset, chunk.End)
	default:
		fmt.Fprintf(&b, "\n--- output bytes %d-%d of %d", chunk.Offset, chunk.NextOffset, chunk.End)
		if chunk.Truncated {
			b.WriteString(" (older output was dropped from the log)")
		}
		b.WriteString(" ---\n")
		b.WriteString(strings.TrimRight(text, "\n"))
		if !eof && chunk.NextOffset < chunk.End {
			fmt.Fprintf(&b, "\n--- more output follows: next_offset %d ---", chunk.NextOffset)
		}
	}
	return tools.Result{
		Output: b.String(),
		Data: map[string]any{
			"process_id": rec.ID, "status": string(rec.Status), "next_offset": chunk.NextOffset,
			"end": chunk.End, "eof": eof,
		},
	}, nil
}

// ---- process_stop ----

// processStop is Claude Code's TaskStop: it stops a background process
// or a monitor of this session by its id.
type processStop struct{ procTool }

func (t *processStop) Definition() tools.Definition {
	return tools.Definition{
		Name: "process_stop",
		Description: "\n- Stops a running background task by its ID\n- Takes a task_id parameter identifying the task to stop: a background command (process id) or a monitor (monitor id)\n" +
			"- A process gets SIGTERM to its process group, then SIGKILL after a grace period; monitors watching it end\n- Returns a success or failure status\n" +
			"- Use this tool when you need to terminate a long-running task\n",
		InputSchema: schema(`{"task_id":{"type":"string","description":"The ID of the background task to stop: a process id or a monitor id."},` +
			`"shell_id":{"type":"string","description":"Deprecated: use task_id instead"},` +
			`"process_id":{"type":"string","description":"Deprecated: use task_id instead"}}`),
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
		return tools.Result{Output: "task_id is required", IsError: true}, nil
	}
	rec, err := t.process(ctx, id)
	if err != nil {
		return t.stopMonitor(ctx, id)
	}
	if rec.Status.Terminal() {
		return tools.Result{Output: fmt.Sprintf("Task %s is not running (status: %s)", rec.ID, rec.Status), IsError: true,
			Data: map[string]any{"process_id": rec.ID, "status": string(rec.Status)}}, nil
	}
	out, err := t.m.Stop(ctx, rec.ID, "", "stopped by agent")
	if err != nil {
		return tools.Result{Output: "stop: " + err.Error(), IsError: true}, nil
	}
	return tools.Result{
		Output: fmt.Sprintf("Successfully stopped task: %s (%s)", out.ID, out.Command),
		Data:   map[string]any{"process_id": out.ID, "status": string(out.Status)},
	}, nil
}

// stopMonitor stops a monitor of this session for process_stop.
func (t *processStop) stopMonitor(ctx context.Context, id string) (tools.Result, error) {
	mon, err := t.m.GetMonitor(ctx, id)
	if err != nil || mon.SessionID != t.session(ctx) {
		return tools.Result{Output: "No task found with ID: " + id, IsError: true}, nil
	}
	if mon.State != procs.MonitorActive {
		return tools.Result{Output: fmt.Sprintf("Task %s is not running (status: %s)", mon.ID, mon.State), IsError: true,
			Data: map[string]any{"monitor_id": mon.ID, "state": string(mon.State)}}, nil
	}
	out, err := t.m.StopMonitor(ctx, mon.ID, "stopped by agent")
	if err != nil {
		return tools.Result{Output: "stop: " + err.Error(), IsError: true}, nil
	}
	what := out.Description
	if what == "" {
		what = "monitor"
	}
	return tools.Result{
		Output: fmt.Sprintf("Successfully stopped task: %s (%s)", out.ID, what),
		Data:   map[string]any{"monitor_id": out.ID, "state": string(out.State)},
	}, nil
}

// ---- monitor ----

type monitorTool struct{ procTool }

// monitorDescription is Claude Code 2.1.337's Monitor description with
// sxh tool names and the sxh facts where the mechanics differ (batching,
// no automatic stop for a noisy source), then the sxh extras
// (docs/cc-parity/background-wakeup.md §3.3).
//
//go:embed monitor_description.txt
var monitorDescription string

func (t *monitorTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        "monitor",
		Description: strings.TrimRight(monitorDescription, "\n"),
		InputSchema: schema(`{"description":{"type":"string","description":"Short human-readable description of what you are monitoring (shown in notifications)."},"command":{"type":"string","description":"Shell command or script. Each stdout line is an event; exit ends the watch."},"process_id":{"type":"string","description":"An already running background process of this session to watch instead of a command."},"ws":{"type":"object","description":"WebSocket to open. Each text frame is an event; binary frames are reported as a placeholder line. Socket close ends the watch. Cannot be combined with command.","properties":{"url":{"type":"string","description":"ws:// or wss:// URL"},"protocols":{"type":"array","items":{"type":"string"}}},"required":["url"]},"pattern":{"type":"string","description":"RE2 regular expression; only matching stdout lines are delivered."},` +
			`"timeout_ms":{"type":"number","minimum":1000,"maximum":3600000,"default":300000,"description":"Kill the monitor after this deadline. Default 300000ms. Deadlines above 1800000ms are capped to 1800000ms. You are notified at expiry and can re-arm."},` +
			`"deadline_seconds":{"type":"integer","minimum":1,"description":"Deprecated: use timeout_ms instead."}}`),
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
	mon, err := t.m.StartMonitor(ctx, spec)
	if err != nil {
		msg := err.Error()
		for _, e := range []error{procs.ErrInvalid, procs.ErrNotFound, procs.ErrConflict, procs.ErrLimit} {
			if errors.Is(err, e) {
				msg = strings.TrimPrefix(strings.TrimPrefix(msg, e.Error()), ": ")
			}
		}
		return tools.Result{Output: "could not start the monitor: " + msg, IsError: true}, nil
	}
	return tools.Result{
		Output: monitorStartedText(mon, a.ProcessID != ""),
		Data:   monitorStartedData(mon),
	}, nil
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
// pattern) after it.
func monitorStartedText(mon *procs.Monitor, existing bool) string {
	var b strings.Builder
	// Claude Code's text for a monitor without a deadline (`persistent`).
	timeout := "persistent \u2014 runs until process_stop or session end"
	if mon.DeadlineAt != nil {
		timeout = "expires in " + ccDuration(mon.DeadlineAt.Sub(mon.CreatedAt).Round(time.Second)) +
			" unless the source ends first; you get one notice at expiry \u2014 re-arm if you still need the watch"
	}
	if mon.State != procs.MonitorActive {
		fmt.Fprintf(&b, "Monitor %s already ended (%s): %s", mon.ID, mon.EndReason, mon.EndDetail)
		return b.String()
	}
	fmt.Fprintf(&b, "Monitor started (task %s, %s). You will be notified on each event. Keep working \u2014 do not poll or sleep. Events may arrive while you are waiting for the user \u2014 an event is not their reply.", mon.ID, timeout)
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

// ---- monitor_stop ----

type monitorStop struct{ procTool }

func (t *monitorStop) Definition() tools.Definition {
	return tools.Definition{
		Name:        "monitor_stop",
		Description: "Stop a monitor of this session. A monitor started with a command also stops its process.",
		InputSchema: schema(`{"monitor_id":{"type":"string"}}`),
		Effects:     []tools.Effect{tools.EffectShell},
		ResourceKey: "monitor_id",
	}
}

func (t *monitorStop) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		MonitorID string `json:"monitor_id"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	mon, err := t.m.GetMonitor(ctx, a.MonitorID)
	if err != nil || mon.SessionID != t.session(ctx) {
		return tools.Result{Output: fmt.Sprintf("no monitor %s in this session", a.MonitorID), IsError: true}, nil
	}
	if mon.State != procs.MonitorActive {
		return tools.Result{Output: fmt.Sprintf("Monitor %s already ended (%s).", mon.ID, mon.EndReason), Data: map[string]any{"monitor_id": mon.ID, "state": string(mon.State)}}, nil
	}
	out, err := t.m.StopMonitor(ctx, mon.ID, "stopped by agent")
	if err != nil {
		return tools.Result{Output: "stop: " + err.Error(), IsError: true}, nil
	}
	return tools.Result{
		Output: fmt.Sprintf("Monitor %s stopped after %d events.", out.ID, out.FiredCount),
		Data:   map[string]any{"monitor_id": out.ID, "state": string(out.State)},
	}, nil
}
