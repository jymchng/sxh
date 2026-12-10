package main

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// LAUNCH-23: print mode refuses to resume a session that began with
// another API key (owner decision 2026-12-10, after Claude Code 2.1.341's
// account check), with Claude Code's text adapted to keys; the same key,
// --allow-account-switch or CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG=1 goes on,
// and an allowed switch clears the record for the next turn.
func TestKeySwitchRefusal(t *testing.T) {
	caps := daemonlink.Capabilities{Features: map[string]bool{"api_key_fingerprint": true}}
	noEnv := func(string) (string, bool) { return "", false }
	for _, c := range []struct {
		name       string
		start, now string
		allow      bool
		env        func(string) (string, bool)
		refused    bool
	}{
		{"same key", "aaa", "aaa", false, noEnv, false},
		{"other key", "aaa", "bbb", false, noEnv, true},
		{"other key, allowed", "aaa", "bbb", true, noEnv, false},
		{"other key, dialog off", "aaa", "bbb", false, func(k string) (string, bool) {
			return "1", k == "CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG"
		}, false},
		{"no record", "", "bbb", false, noEnv, false},
		{"helper key", "aaa", "", false, noEnv, false},
	} {
		f := daemonlink.NewFake()
		f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
		f.Respond("model.list", map[string]any{"session": map[string]any{"provider": "anthropic", "model": "m",
			"key_fingerprint": c.now, "key_fingerprint_at_start": c.start}})
		msg := keySwitchRefusal(context.Background(), f, caps, "ses-1", c.allow, c.env)
		if (msg != "") != c.refused {
			t.Errorf("%s: refusal %q", c.name, msg)
		}
		if c.refused && msg != "Nothing was sent: this session can't continue on your current API key. To continue it here, use the API key it began with. To keep your current API key, start a new session. To continue on the current API key, add --allow-account-switch (same session)" {
			t.Errorf("%s: text %q", c.name, msg)
		}
		cleared := len(f.CallsTo("session.configure")) > 0
		if want := !c.refused && c.start != "" && c.now != "" && c.start != c.now; cleared != want {
			t.Errorf("%s: record cleared %v, want %v (%v)", c.name, cleared, want, f.Calls())
		}
	}
}

// HEADLESS: -p "/compact" with nothing to compact prints Claude Code
// 2.1.341's error as the command's output (2.1.339 printed a blank line).
func TestHeadlessCompactNothing(t *testing.T) {
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	f.Handle("session.compact", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Method: "session.compact", Code: -32000, Message: "nothing_to_compact"}
	})
	var out bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &bytes.Buffer{}}
	if code := r.run(context.Background(), "/compact", make(chan os.Signal)); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if out.String() != "Error: No messages to compact\n" {
		t.Fatalf("out %q", out.String())
	}
}
