package main

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// PROMPT-27: "sxh -p /fast on" runs /fast as Claude Code's print mode
// does (a local command, no turn), the choice kept to the session.
func TestHeadlessFastCommand(t *testing.T) {
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	f.Respond("session.fast_mode", map[string]any{"enabled": true, "changed": true, "text": "↯ Fast mode ON · faster output"})
	var out bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &bytes.Buffer{}}
	if code := r.run(context.Background(), "/fast on", make(chan os.Signal)); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if out.String() != "↯ Fast mode ON · faster output (this session only)\n" || len(f.CallsTo("turn.submit")) != 0 {
		t.Fatalf("out %q, submits %d", out.String(), len(f.CallsTo("turn.submit")))
	}
	if name, _, ok := slashLine("/fastest"); !ok || name != "fastest" {
		t.Fatal("/fastest is not /fast")
	}
}

// The init and result messages carry sxh-daemon's fast mode state
// (OWN-106); an older one leaves print mode's own answer.
func TestFastModeStateOfMessages(t *testing.T) {
	f := daemonlink.NewFake()
	for _, c := range []struct {
		session     map[string]any
		state, note string
	}{
		{map[string]any{"fast_mode_state": "on"}, "on", ""},
		{map[string]any{"fast_mode_state": "off", "fast_mode_disabled_reason": "disabled_by_env"}, "off", "disabled_by_env"},
		{map[string]any{"model": "m"}, "off", "sdk_opt_in_required"},
	} {
		f.Respond("model.list", map[string]any{"session": c.session})
		if state, note := fastModeState(f, "ses-1"); state != c.state || note != c.note {
			t.Errorf("%v: %s %s", c.session, state, note)
		}
		var res ccResult
		headlessRun{link: f, sid: "ses-1"}.ccResultExtras(&res, nil)
		if res.FastModeState != c.state || res.FastModeDisabledReason != c.note {
			t.Errorf("%v: result %s %s", c.session, res.FastModeState, res.FastModeDisabledReason)
		}
	}
}
