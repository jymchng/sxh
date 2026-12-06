package history_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

type editContent struct {
	IsError bool `json:"is_error"`
	Edit    *struct {
		Path         string `json:"path"`
		Replacements int    `json:"replacements"`
		Hunks        []struct {
			OldStart int      `json:"old_start"`
			NewStart int      `json:"new_start"`
			OldLines []string `json:"old_lines"`
			NewLines []string `json:"new_lines"`
		} `json:"hunks"`
	} `json:"edit"`
}

// Edit hunks over the socket: tool.preview arrives before the permission
// prompt, a denied edit keeps its hunks in the tool_result, an applied
// edit reports them, and usage.estimated streams with the response
// (features edit_hunks, usage_estimates, provider_retry_events).
func TestL3EditHunksPreviewAndEstimates(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"edit_file"}, Effect: "ask"}}
	}})
	var caps struct {
		Features []string `json:"features"`
	}
	if err := e.c.Do(ctx(t), "runtime.capabilities", nil, &caps); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"edit_hunks", "usage_estimates", "provider_retry_events"} {
		if !contains(caps.Features, f) {
			t.Errorf("feature %s not advertised", f)
		}
	}
	if _, err := e.c.SessionAttach(ctx(t), e.sid, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, "calc.py"), []byte("l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := json.RawMessage(`{"path":"calc.py","old_string":"l6","new_string":"six\nand a half"}`)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "rd1", Tool: "read_file", Args: json.RawMessage(`{"path":"calc.py"}`)},
		fake.ToolCallStep{CallID: "ed1", Tool: "edit_file", Args: args},
		fake.ToolCallStep{CallID: "ed2", Tool: "edit_file", Args: args},
		fake.TextStep{Chunks: []string{"done"}},
	)
	latest, _, _ := e.d.App.EventsLatest(context.Background(), e.sid)
	stream, err := e.c.Subscribe(ctx(t), e.sid, latest, 256)
	if err != nil {
		t.Fatal(err)
	}
	pending := func() string {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			list, err := e.c.PermissionList(context.Background(), client.ApprovalListOptions{SessionID: e.sid, State: "PENDING"})
			if err == nil && len(list) == 1 {
				return list[0].ID
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("no pending approval")
		return ""
	}

	first := e.submit(t, "edit it")
	id := pending()
	// The preview was published before the prompt opened.
	var preview editContent
	sawPreview := false
	timeout := time.After(10 * time.Second)
	for !sawPreview {
		select {
		case ev, ok := <-stream.C:
			if !ok {
				t.Fatal("stream closed")
			}
			if ev.Type != "tool.preview" {
				continue
			}
			var p struct {
				CallID  string      `json:"call_id"`
				Tool    string      `json:"tool"`
				Preview editContent `json:"preview"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err != nil || p.CallID != "ed1" || p.Tool != "edit_file" {
				t.Fatalf("tool.preview = %s (%v)", ev.Payload, err)
			}
			preview, sawPreview = p.Preview, true
		case <-timeout:
			t.Fatal("no tool.preview before the approval")
		}
	}
	if preview.Edit == nil || len(preview.Edit.Hunks) != 1 || preview.Edit.Hunks[0].OldStart != 3 {
		t.Fatalf("preview = %+v", preview.Edit)
	}
	if _, err := e.c.PermissionDeny(ctx(t), id, "not like this"); err != nil {
		t.Fatal(err)
	}
	// The denial lets the turn go on (the model answers), so the second
	// call asks again; approve it.
	id2 := pending()
	if _, err := e.c.PermissionApprove(ctx(t), id2, client.ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	e.wait(t, first, "COMPLETED")

	results := map[string]editContent{}
	for _, it := range e.items(t, false) {
		if it.Type != "tool_result" {
			continue
		}
		var c struct {
			CallID string `json:"call_id"`
			editContent
		}
		if err := json.Unmarshal(it.Content, &c); err != nil {
			t.Fatal(err)
		}
		results[c.CallID] = c.editContent
	}
	denied, applied := results["ed1"], results["ed2"]
	if !denied.IsError || denied.Edit == nil || len(denied.Edit.Hunks) != 1 {
		t.Fatalf("denied edit result = %+v", denied)
	}
	if applied.IsError || applied.Edit == nil || applied.Edit.Path != "calc.py" || applied.Edit.Replacements != 1 || len(applied.Edit.Hunks) != 1 {
		t.Fatalf("applied edit result = %+v", applied)
	}
	h := applied.Edit.Hunks[0]
	if h.OldStart != 3 || h.NewStart != 3 || len(h.OldLines) != 7 || len(h.NewLines) != 8 || h.OldLines[3] != "l6" || h.NewLines[3] != "six" || h.NewLines[4] != "and a half" {
		t.Fatalf("hunk = %+v", h)
	}

	// usage.estimated streamed with the responses.
	sawEstimate := false
	timeout = time.After(10 * time.Second)
	for !sawEstimate {
		select {
		case ev, ok := <-stream.C:
			if !ok {
				t.Fatal("stream closed")
			}
			if ev.Type != "usage.estimated" {
				continue
			}
			var p struct {
				TurnID       string `json:"turn_id"`
				OutputTokens int    `json:"output_tokens"`
				Approximate  bool   `json:"approximate"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err != nil || p.TurnID != first || p.OutputTokens <= 0 || !p.Approximate {
				t.Fatalf("usage.estimated = %s (%v)", ev.Payload, err)
			}
			sawEstimate = true
		case <-timeout:
			t.Fatal("no usage.estimated")
		}
	}
}

// The execute_shell result data a client renders (docs/protocol/shell.md,
// "Client rendering of shell calls") is in the durable tool_result item:
// a command that leaves the workspace roots reports cwd_reset and the
// directory it was reset to, the timeout that applied, and whether it
// ran in the sandbox.
func TestL3ShellResultDataInItem(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"execute_shell"}, Effect: "allow"}}
	}})
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "sh", Tool: "execute_shell", Args: json.RawMessage(`{"command":"cd / && echo hi","timeout":30000,"description":"Leave the workspace"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	e.run(t, "leave")
	var c struct {
		Output        string `json:"output"`
		Cwd           string `json:"cwd"`
		CwdReset      bool   `json:"cwd_reset"`
		TimeoutMs     int64  `json:"timeout_ms"`
		TimedOut      *bool  `json:"timed_out"`
		Sandboxed     bool   `json:"sandboxed"`
		SandboxNote   string `json:"sandbox_note"`
		ExitCode      *int   `json:"exit_code"`
		Interrupted   bool   `json:"interrupted"`
		TimeoutCapped bool   `json:"timeout_clamped"`
	}
	found := false
	for _, it := range e.items(t, false) {
		if it.Type != "tool_result" {
			continue
		}
		found = true
		if err := json.Unmarshal(it.Content, &c); err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatal("no tool_result")
	}
	ws, _ := filepath.EvalSymlinks(e.ws)
	if !c.CwdReset || (c.Cwd != e.ws && c.Cwd != ws) || c.TimeoutMs != 30000 || c.TimedOut == nil || *c.TimedOut || c.ExitCode == nil || *c.ExitCode != 0 || c.TimeoutCapped {
		t.Fatalf("shell result data = %+v", c)
	}
	if c.Sandboxed && c.SandboxNote != "" {
		t.Fatalf("sandboxed with a note: %+v", c)
	}
}
