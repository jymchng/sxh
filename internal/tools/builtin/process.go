package builtin

import (
	"context"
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
	return tools.Result{
		Output: fmt.Sprintf("Started background process %s (pid %d). Its output goes to the process log: read it with process_output {\"process_id\":%q}, stop it with process_stop. You will get an automatic notice when it exits.", bg.ID, bg.PID, bg.ID),
		Data:   data,
	}, nil
}

func backgroundedResult(res execution.Result, bg *BackgroundProcess) tools.Result {
	how := "was moved to the background"
	if bg.Auto {
		how = "ran too long and was moved to the background"
	}
	out := strings.TrimSpace(string(res.Stdout))
	if errOut := strings.TrimSpace(string(res.Stderr)); errOut != "" {
		if out != "" {
			out += "\n--- stderr ---\n" + errOut
		} else {
			out = errOut
		}
	}
	msg := fmt.Sprintf("The command %s as process %s (pid %d); it keeps running. Read its output with process_output {\"process_id\":%q}, stop it with process_stop. You will get an automatic notice when it exits.", how, bg.ID, bg.PID, bg.ID)
	if out != "" {
		msg += "\nOutput so far:\n" + out
	}
	return tools.Result{
		Output: msg,
		Data:   map[string]any{"process_id": bg.ID, "pid": bg.PID, "backgrounded": true, "auto": bg.Auto},
	}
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

type processStop struct{ procTool }

func (t *processStop) Definition() tools.Definition {
	return tools.Definition{
		Name:        "process_stop",
		Description: "Stop a background process of this session: SIGTERM to its process group, SIGKILL after a grace period. Monitors watching it end.",
		InputSchema: schema(`{"process_id":{"type":"string"}}`),
		Effects:     []tools.Effect{tools.EffectShell},
		ResourceKey: "process_id",
	}
}

func (t *processStop) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		ProcessID string `json:"process_id"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	rec, err := t.process(ctx, a.ProcessID)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	if rec.Status.Terminal() {
		return tools.Result{Output: "Nothing to stop: " + describeProcess(rec), Data: map[string]any{"process_id": rec.ID, "status": string(rec.Status)}}, nil
	}
	out, err := t.m.Stop(ctx, rec.ID, "", "stopped by agent")
	if err != nil {
		return tools.Result{Output: "stop: " + err.Error(), IsError: true}, nil
	}
	return tools.Result{
		Output: "Stopped " + describeProcess(out),
		Data:   map[string]any{"process_id": out.ID, "status": string(out.Status)},
	}, nil
}

// ---- monitor ----

type monitorTool struct{ procTool }

func (t *monitorTool) Definition() tools.Definition {
	return tools.Definition{
		Name: "monitor",
		Description: "Watch a command's stdout and get new lines back as automatic turns. Give either command (started now as a background process owned by the monitor) or process_id (an already running background process of this session; only new output is watched). " +
			"Lines that arrive together are batched into one event (at most 200 lines are quoted, the rest are counted and stay in the log). Only stdout is delivered; stderr goes to the process log. " +
			"pattern is an optional regular expression: non-matching lines are logged but never start a turn, so a quiet watch costs nothing. " +
			"The monitor ends when the stream ends, when the command fails, at its deadline (deadline_seconds, default 300, at most 1800) or with monitor_stop. Running a command requires the same approval as execute_shell. " +
			"ws source: instead of a command, give ws {url, protocols?} to open a WebSocket and get each incoming text frame as an event (no shell, no polling; binary frames are reported as [binary frame, N bytes]; the socket closing ends the watch with its close code). Addresses in private, loopback, link-local or cloud-metadata ranges are refused.",
		InputSchema: schema(`{"description":{"type":"string","description":"What is watched, shown to the user."},"command":{"type":"string"},"process_id":{"type":"string"},"ws":{"type":"object","description":"WebSocket to open. Each text frame is an event; binary frames are reported as a placeholder line. Socket close ends the watch. Cannot be combined with command.","properties":{"url":{"type":"string","description":"ws:// or wss:// URL"},"protocols":{"type":"array","items":{"type":"string"}}},"required":["url"]},"pattern":{"type":"string","description":"RE2 regular expression; only matching stdout lines are delivered."},"deadline_seconds":{"type":"integer","minimum":1}}`),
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
		Description     string `json:"description"`
		Command         string `json:"command"`
		ProcessID       string `json:"process_id"`
		Pattern         string `json:"pattern"`
		DeadlineSeconds int    `json:"deadline_seconds"`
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
	sid := t.session(ctx)
	if sid == "" {
		return tools.Result{Output: "monitor needs a session", IsError: true}, nil
	}
	cc, _ := tools.CallFrom(ctx)
	spec := procs.MonitorSpec{
		SessionID: sid, TurnID: cc.TurnID, Command: a.Command, ProcessID: a.ProcessID,
		Description: a.Description, Pattern: a.Pattern, Deadline: time.Duration(a.DeadlineSeconds) * time.Second,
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
	var b strings.Builder
	fmt.Fprintf(&b, "Monitor %s started on process %s", mon.ID, mon.ProcessID)
	if mon.DeadlineAt != nil {
		fmt.Fprintf(&b, ", deadline %s", mon.DeadlineAt.Sub(mon.CreatedAt).Round(time.Second))
	}
	if mon.Pattern != "" {
		fmt.Fprintf(&b, ", only lines matching %q", mon.Pattern)
	}
	if mon.State != procs.MonitorActive {
		fmt.Fprintf(&b, ". It already ended (%s): %s", mon.EndReason, mon.EndDetail)
	} else {
		b.WriteString(". New stdout lines will come back to you as automatic turns; you do not need to poll. Stop it with monitor_stop.")
	}
	return tools.Result{
		Output: b.String(),
		Data:   map[string]any{"monitor_id": mon.ID, "process_id": mon.ProcessID, "state": string(mon.State)},
	}, nil
}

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
