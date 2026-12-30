package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
)

// aliveSDK is kidSDK with Bash allowed and the model's steps for "go".
func aliveSDK(t *testing.T, steps ...fake.ScriptStep) (*sdkHost, chan int, func()) {
	t.Helper()
	user := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(user, []byte(`{"permissions":{"allow":["Bash","EnterWorktree"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvUserFile, user)
	h, done, closeIn := kidSDK(t)
	h.fake.SetScript(&fake.Script{Rules: append([]fake.Rule{{Name: "go", Match: "^go$", Steps: steps}}, kidScript("", true, 0).Rules...)})
	return h, done, closeIn
}

func (h *sdkHost) count(is func(map[string]any) bool) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, m := range h.lines {
		if is(m) {
			n++
		}
	}
	return n
}

// Claude Code 2.1.358 (live, 2026-12-30): keep_alive lines come only
// once the host has closed its input, while background work goes on; one
// that fell due before is written at once.
func TestSDKKeepAlive(t *testing.T) {
	old := keepAliveEvery
	keepAliveEvery = time.Second
	t.Cleanup(func() { keepAliveEvery = old })
	h, done, closeIn := aliveSDK(t,
		fake.ScriptStep{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Bash", Args: json.RawMessage(`{"command":"sleep 5","run_in_background":true}`)}}},
		fake.ScriptStep{Text: []string{"started"}})
	alive := func(m map[string]any) bool { return m["type"] == "keep_alive" }
	h.send(foldUser("go", foldU1, nil))
	h.wait(lifecycleOf(foldU1, "completed"))
	time.Sleep(1500 * time.Millisecond)
	if n := h.count(alive); n != 0 {
		t.Errorf("%d keep_alive lines while the input is open", n)
	}
	closed := time.Now()
	closeIn()
	if m := h.wait(alive); len(m) != 1 {
		t.Errorf("the line has more than its type: %v", m)
	}
	if d := time.Since(closed); d > 700*time.Millisecond {
		t.Errorf("the line that was due came %v after the input's end", d)
	}
	if code := <-done; code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if n := h.count(alive); n < 2 || n > 5 {
		t.Errorf("%d keep_alive lines in all", n)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ended := false
	for _, m := range h.lines {
		ended = ended || m["subtype"] == "task_notification"
		if ended && alive(m) {
			t.Error("a keep_alive line after the work had ended")
		}
	}
}

// Claude Code 2.1.358 (live, 2026-12-30): without a uuid on the message
// that starts the turn the result has no diagnostics of its first
// request, also when a message with one joins the turn, which the lines
// then name.
func TestSDKMessageWithoutUUID(t *testing.T) {
	diag := []string{"first_request_input_tokens", "first_request_cache_read_input_tokens", "request_sent_wall_ms"}
	check := func(t *testing.T, res map[string]any, want bool) {
		t.Helper()
		for _, k := range diag {
			if _, has := res[k]; has != want {
				t.Errorf("%s present: %v, want %v", k, has, want)
			}
		}
	}
	noID := func(text string) map[string]any {
		m := foldUser(text, "", nil)
		delete(m, "uuid")
		return m
	}
	t.Run("alone", func(t *testing.T) {
		h, done, fk, _, closeIn := foldSDK(t)
		fk.SetSteps(fake.ScriptStep{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 7}})
		h.send(noID("go"))
		res := h.wait(isType("result", ""))
		check(t, res, false)
		if _, has := res["user_message_uuid"]; has {
			t.Errorf("result names a message: %v", res)
		}
		closeIn()
		<-done
	})
	t.Run("another with a uuid", func(t *testing.T) {
		h, done, fk, _, closeIn := foldSDK(t)
		fk.SetSteps(fake.ScriptStep{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 7}})
		h.send(foldUser("go", foldU1, nil))
		check(t, h.wait(isType("result", "")), true)
		closeIn()
		<-done
	})
	t.Run("joined by one with a uuid", func(t *testing.T) {
		h, done, fk, queued, closeIn := foldSDK(t)
		foldSteps(fk, fake.ScriptStep{Hold: "g2", Text: []string{"both done"}, Usage: &fake.UsageSpec{Input: 7}})
		h.send(noID("start the work"))
		if err := fk.WaitHeld(t.Context(), "g1"); err != nil {
			t.Fatal(err)
		}
		h.send(foldUser("second thought", foldU2, nil))
		foldWait(t, "the daemon's queue to hold the message", func() bool { return queued() == 1 })
		fk.Release("g1")
		h.wait(lifecycleOf(foldU2, "started"))
		if err := fk.WaitHeld(t.Context(), "g2"); err != nil {
			t.Fatal(err)
		}
		fk.Release("g2")
		as := h.wait(func(m map[string]any) bool { return m["type"] == "assistant" && m["user_message_uuid"] != nil })
		res := h.wait(isType("result", ""))
		for _, m := range []map[string]any{as, res} {
			if m["user_message_uuid"] != foldU2 || uuidsOf(m) != "7777" {
				t.Errorf("%v line names %v, %q", m["type"], m["user_message_uuid"], uuidsOf(m))
			}
		}
		check(t, res, false)
		closeIn()
		<-done
	})
}

// The refusals of an EnterWorktree path that Claude Code 2.1.358 makes
// in its permission check have a permission_denied line of type "other"
// and are not in the result's permission_denials (live, 2026-12-30).
func TestSDKWorktreePathRefusal(t *testing.T) {
	const why = "Cannot enter worktree: the current directory is not in a git repository."
	h, done, closeIn := aliveSDK(t,
		fake.ScriptStep{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "EnterWorktree", Args: json.RawMessage(`{"path":"/nowhere/x"}`)}}},
		fake.ScriptStep{Text: []string{"ok"}, Usage: &fake.UsageSpec{Input: 7}})
	h.send(foldUser("go", foldU1, nil))
	m := h.wait(isType("system", "permission_denied"))
	if m["decision_reason_type"] != "other" || m["decision_reason"] != why || m["message"] != why || m["tool_use_id"] != "c1" {
		t.Errorf("permission_denied: %v", m)
	}
	u := h.wait(isType("user", ""))
	meta, _ := json.Marshal(u["tool_result_meta"])
	if want := `[{"id":"c1","permission_decision":{"decision":"reject","source":"invalid_input"}}]`; string(meta) != want {
		t.Errorf("tool_result_meta %s, want %s", meta, want)
	}
	if d, _ := h.wait(isType("result", ""))["permission_denials"].([]any); len(d) != 0 {
		t.Errorf("permission_denials %v", d)
	}
	closeIn()
	<-done
}
