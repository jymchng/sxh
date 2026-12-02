package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// executeShell runs a shell command inside the workspace root. The child
// runs in its own process group with a hard timeout and output caps.
type executeShell struct {
	ws  *workspace.Workspace
	cfg ShellConfig
}

func (t *executeShell) Definition() tools.Definition {
	return tools.Definition{
		Name:        "execute_shell",
		Description: "Run a shell command inside the workspace. Requires approval by default.",
		InputSchema: schema(`{"command":{"type":"string"}}`),
	}
}

func (t *executeShell) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Command string `json:"command"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if strings.TrimSpace(a.Command) == "" {
		return tools.Result{}, fmt.Errorf("command is required")
	}
	res, err := execution.RunShell(ctx, a.Command, execution.Options{
		Dir:            t.ws.Root(),
		Env:            append([]string{}, t.cfg.ExtraEnv...),
		Timeout:        t.cfg.Timeout,
		MaxOutputBytes: t.cfg.MaxOutputBytes,
	})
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
