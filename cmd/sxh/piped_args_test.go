package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

type pipedFakeLink struct {
	daemonlink.Link
	params map[string]any
}

func (f *pipedFakeLink) Call(_ context.Context, method string, params, out any) error {
	f.params, _ = params.(map[string]any)
	return json.Unmarshal([]byte(`{"prompt":"p","piped_not_run":2}`), out)
}

// D348-62: print mode with piped stdin asks commands.render with
// piped_arguments, counts what was left unrun, and warns as Claude Code
// 2.1.348 does (live 2.1.351, stderr).
func TestRenderLinkPipedArguments(t *testing.T) {
	f := &pipedFakeLink{}
	rl := &renderLink{Link: f, piped: true}
	var res struct {
		Prompt string `json:"prompt"`
	}
	if err := rl.Call(context.Background(), "commands.render", map[string]any{"name": "bang"}, &res); err != nil {
		t.Fatal(err)
	}
	if f.params["piped_arguments"] != true || res.Prompt != "p" || rl.pipedNotRun != 2 {
		t.Fatalf("params %v, res %+v, not run %d", f.params, res, rl.pipedNotRun)
	}
	f2 := &pipedFakeLink{}
	rl2 := &renderLink{Link: f2}
	_ = rl2.Call(context.Background(), "commands.render", map[string]any{"name": "bang"}, &res)
	if _, ok := f2.params["piped_arguments"]; ok {
		t.Fatal("typed arguments sent as piped")
	}
	if w := pipedShellWarning("bang"); w != `Warning: /bang didn't run a shell command that reads piped text. To run it, pipe nothing in and type only arguments you trust in the prompt: sxh -p "/bang <arguments>"` {
		t.Fatal(w)
	}
}
