package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// OWN-129: the agents view's "@rev task" runs the launch of
// `sxh --agent rev` on the session it made (startAsAgent). The one
// change it sends is the flag setting {"agent":"rev"}, as an approver:
// nothing of what this sxh was started with (SXH_PROFILE aside, which
// `sxh --agent rev` typed in the same shell reads too) and no
// permission rule, mode or managed setting. A refusal by the daemon and
// a name no agent has both remove the session.
func TestStartAsAgentIsTheAgentFlagAlone(t *testing.T) {
	t.Setenv(EnvProfile, "")
	newLink := func() *daemonlink.FakeLink {
		f := daemonlink.NewFake()
		f.Caps = daemonlink.CapabilitiesFrom("1", []string{"session.configure", "session.create", "profiles.list"}, []string{"profiles"})
		f.CallFn = func(method string, params, result any) error {
			if method == "agent.definitions.list" {
				return json.Unmarshal([]byte(`{"definitions":[{"name":"Explore"},{"name":"rev"}]}`), result)
			}
			return nil
		}
		return f
	}
	t.Run("known", func(t *testing.T) {
		f := newLink()
		if err := startAsAgent(context.Background(), f, f.Caps, "ses-new", "rev"); err != nil {
			t.Fatal(err)
		}
		cfg := f.CallsTo("session.configure")
		if len(cfg) != 1 || cfg[0].Args[0] != "ses-new" {
			t.Fatalf("configure calls: %+v", cfg)
		}
		changes := cfg[0].Args[1].(map[string]any)
		if len(changes) != 1 {
			t.Fatalf("more than the settings changed: %v", changes)
		}
		var got map[string]any
		if err := json.Unmarshal(changes["settings"].(json.RawMessage), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, map[string]any{"agent": "rev"}) {
			t.Fatalf("flag settings %v, want the agent alone", got)
		}
		for _, a := range f.CallsTo("session.attach") {
			if a.Args[1] != daemonlink.RoleApprover {
				t.Fatalf("attached as %v", a.Args[1])
			}
		}
		if len(f.CallsTo("session.delete")) != 0 {
			t.Fatal("the session was removed")
		}
	})
	t.Run("refused", func(t *testing.T) {
		f := newLink()
		f.ConfigureErr = errors.New("approver role required to set session settings")
		err := startAsAgent(context.Background(), f, f.Caps, "ses-new", "rev")
		if err == nil || !strings.Contains(err.Error(), "approver role required") {
			t.Fatalf("err = %v", err)
		}
		if len(f.CallsTo("session.delete")) != 1 {
			t.Fatalf("the session of a refused start stays: %+v", f.Calls())
		}
	})
	t.Run("unknown", func(t *testing.T) {
		f := newLink()
		err := startAsAgent(context.Background(), f, f.Caps, "ses-new", "nosuch")
		if err == nil || !strings.Contains(err.Error(), "--agent 'nosuch' not found") {
			t.Fatalf("err = %v", err)
		}
		if len(f.CallsTo("session.delete")) != 1 {
			t.Fatalf("the session of an unknown agent stays: %+v", f.Calls())
		}
	})
}
