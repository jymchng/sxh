package server_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestLiveShell runs a real model turn against a live OpenAI-compatible
// endpoint (opt-in: SXH_LIVE_OPENAI=1; SXH_LIVE_BASE_URL, SXH_LIVE_MODEL,
// SXH_LIVE_API_KEY default to the local gateway). The model runs a
// Python script and a bash script in the workspace through
// execute_shell, changes directory, and a later call starts there. The
// daemon is isolated: a private data directory and socket, no HTTP.
func TestLiveShell(t *testing.T) {
	if os.Getenv("SXH_LIVE_OPENAI") != "1" {
		t.Skip("set SXH_LIVE_OPENAI=1 to run live provider tests")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	get := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return def
	}
	base, model := get("SXH_LIVE_BASE_URL", "http://localhost:4000/v1"), get("SXH_LIVE_MODEL", "gpt-6-luna")
	t.Setenv("SXH_LIVE_KEY_FOR_TEST", get("SXH_LIVE_API_KEY", "dummy"))
	e := startE1(t, func(c *config.Config) {
		c.Providers.Registry["live"] = config.ProviderConfig{
			Type: "openai", Model: model, BaseURL: base, APIKeyEnv: "SXH_LIVE_KEY_FOR_TEST",
			Timeout: config.Duration(3 * time.Minute),
		}
		c.Providers.Default = "live"
	})
	ctx := context.Background()
	root := e.session().WorkspacePath
	write := func(rel, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("calc.py", "import sys\nprint('calc-result', 6 * 7, 'python', sys.version_info[0])\n", 0o644)
	// Bash only: an array, [[ ]] and pipefail fail under dash.
	write("build.sh", "#!/usr/bin/env bash\nset -euo pipefail\ntargets=(api web docs)\nif [[ ${#targets[@]} -eq 3 ]]; then echo \"built ${#targets[@]} targets: ${targets[*]}\"; fi\n", 0o755)
	write("scripts/where.sh", "#!/usr/bin/env bash\necho \"here: $(basename \"$PWD\")\"\n", 0o755)

	turn := func(input string) {
		t.Helper()
		tr, err := e.c.TurnSubmitWith(ctx, e.sid, input, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(4 * time.Minute)
		for time.Now().Before(deadline) {
			got, err := e.d.App.TurnGet(ctx, e.sid, tr.ID)
			if err == nil && got.Status.Terminal() {
				if got.Status.String() != "COMPLETED" {
					t.Fatalf("turn ended %s: %s", got.Status, got.Error)
				}
				t.Logf("turn result: %s", got.Result)
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal("the turn did not finish")
	}
	turn("Use the execute_shell tool for each step, one command per call, and give every call a short description. " +
		"1) Run `python3 calc.py`. 2) Run `./build.sh`. 3) Run `cd scripts`. 4) Run `./where.sh`. " +
		"Then report the exact output of each command.")

	items, err := e.d.App.ConversationList(ctx, e.sid, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var results, calls []string
	described := 0
	for _, it := range items {
		switch it.Type {
		case conversation.ToolCall:
			var c struct {
				Name  string `json:"name"`
				Input struct {
					Command     string  `json:"command"`
					Description string  `json:"description"`
					Timeout     float64 `json:"timeout"`
				} `json:"arguments"`
			}
			_ = json.Unmarshal(it.Content, &c)
			calls = append(calls, c.Input.Command)
			if c.Input.Description != "" {
				described++
			}
			t.Logf("call: %s %q description=%q timeout=%v", c.Name, c.Input.Command, c.Input.Description, c.Input.Timeout)
		case conversation.ToolResult:
			var r struct {
				Output  string `json:"output"`
				IsError bool   `json:"is_error"`
			}
			_ = json.Unmarshal(it.Content, &r)
			results = append(results, r.Output)
			t.Logf("result (error=%v): %q", r.IsError, r.Output)
		}
	}
	all := strings.Join(results, "\n")
	for _, want := range []string{"calc-result 42 python 3", "built 3 targets: api web docs", "here: scripts"} {
		if !strings.Contains(all, want) {
			t.Errorf("no tool result contains %q", want)
		}
	}
	if described == 0 {
		t.Errorf("the model gave no call a description (%d calls)", len(calls))
	}
	// The cd carried over: the session's working directory is scripts/.
	if got := e.session().Config[application.ConfigShellCwd]; got != filepath.Join(root, "scripts") {
		t.Errorf("shell.cwd = %q, want %s (calls: %q)", got, filepath.Join(root, "scripts"), calls)
	}
	st, err := e.c.ShellStatus(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("shell: %s (%s), snapshot %s, cwd %s", st.Shell.Path, st.Shell.Kind, st.Snapshot.State, st.Cwd)
}
