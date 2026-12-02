package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// ToolOutputEvent is the ephemeral event type carrying live tool output
// (payload {turn_id, call_id, tool, stream, chunk, offset}).
const ToolOutputEvent = "tool.output"

// liveChunkMax bounds one tool.output chunk; liveCap bounds the total live
// bytes per call (the buffered tool result is unaffected).
const (
	liveChunkMax = 4 << 10
	liveCap      = 2 << 20
)

// liveOutput turns process output into line-oriented tool.output events.
// Lines are emitted as soon as they complete; partial lines are emitted
// when they exceed liveChunkMax or when the process ends.
type liveOutput struct {
	mu      sync.Mutex
	emit    func(string, map[string]any)
	pending map[string][]byte
	offset  map[string]int64
	sent    int64
	capped  bool
}

func newLiveOutput(emit func(string, map[string]any)) *liveOutput {
	return &liveOutput{emit: emit, pending: map[string][]byte{}, offset: map[string]int64{}}
}

func (l *liveOutput) write(stream string, p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	buf := append(l.pending[stream], p...)
	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			break
		}
		l.send(stream, buf[:i+1])
		buf = buf[i+1:]
	}
	for len(buf) >= liveChunkMax {
		l.send(stream, buf[:liveChunkMax])
		buf = buf[liveChunkMax:]
	}
	l.pending[stream] = append([]byte(nil), buf...)
}

func (l *liveOutput) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, stream := range []string{"stdout", "stderr"} {
		if len(l.pending[stream]) > 0 {
			l.send(stream, l.pending[stream])
			l.pending[stream] = nil
		}
	}
}

// send must be called with l.mu held.
func (l *liveOutput) send(stream string, chunk []byte) {
	if l.capped {
		return
	}
	if l.sent+int64(len(chunk)) > liveCap {
		l.capped = true
		l.emit(ToolOutputEvent, map[string]any{"stream": stream, "chunk": "", "offset": l.offset[stream], "truncated": true})
		return
	}
	l.emit(ToolOutputEvent, map[string]any{"stream": stream, "chunk": string(chunk), "offset": l.offset[stream]})
	l.offset[stream] += int64(len(chunk))
	l.sent += int64(len(chunk))
}

// executeShell runs a shell command inside the workspace root. The child
// runs in its own process group with a hard timeout and output caps. The
// child inherits the daemon environment; output streams live as
// tool.output events through the executor's CallContext.
type executeShell struct {
	ws  *workspace.Workspace
	cfg ShellConfig
}

func (t *executeShell) Definition() tools.Definition {
	desc, props := "Run a shell command inside the workspace. Requires approval by default.", `{"command":{"type":"string"}}`
	if t.cfg.Runner != nil {
		desc += " Set run_in_background to start a long-running command (server, watcher, long build) as a background process: the call returns at once with a process id, output goes to the process log (process_output), and you are notified when it exits."
		props = `{"command":{"type":"string"},"run_in_background":{"type":"boolean","description":"Start the command as a managed background process and return immediately."}}`
	}
	return tools.Definition{
		Name:        "execute_shell",
		Description: desc,
		InputSchema: schema(props),
		Effects:     []tools.Effect{tools.EffectShell},
		ResourceKey: "command",
	}
}

func (t *executeShell) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Command         string `json:"command"`
		RunInBackground bool   `json:"run_in_background"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if strings.TrimSpace(a.Command) == "" {
		return tools.Result{}, fmt.Errorf("command is required")
	}
	cc, _ := tools.CallFrom(ctx)
	if a.RunInBackground {
		return t.startBackground(ctx, cc, a.Command)
	}
	live := newLiveOutput(cc.Emit)
	opts := execution.Options{
		Dir:            t.ws.Root(),
		Env:            append([]string{}, t.cfg.ExtraEnv...), // appended to the daemon env (B8)
		Timeout:        t.cfg.Timeout,
		MaxOutputBytes: t.cfg.MaxOutputBytes,
		OnOutput:       live.write,
	}
	var (
		res execution.Result
		err error
	)
	if t.cfg.Runner != nil && cc.SessionID != "" {
		// Through the process manager: the run can be promoted to the
		// background while it runs (tool.background).
		var bg *BackgroundProcess
		res, bg, err = t.runManaged(ctx, cc, a.Command, opts)
		if err == nil && bg != nil {
			live.flush()
			return backgroundedResult(res, bg), nil
		}
	} else {
		res, err = execution.RunShell(ctx, a.Command, opts)
	}
	live.flush()
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	out := strings.TrimSpace(string(res.Stdout))
	if errOut := strings.TrimSpace(string(res.Stderr)); errOut != "" {
		if out != "" {
			out += "\n--- stderr ---\n" + errOut
		} else {
			out = errOut
		}
	}
	if res.TimedOut {
		return tools.Result{
			Output:  out + "\n[command timed out]",
			Data:    map[string]any{"exit_code": res.ExitCode, "timed_out": true},
			IsError: true,
		}, nil
	}
	return tools.Result{
		Output:  out,
		Data:    map[string]any{"exit_code": res.ExitCode, "timed_out": false},
		IsError: res.ExitCode != 0,
	}, nil
}
