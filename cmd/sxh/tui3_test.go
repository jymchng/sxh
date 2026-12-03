package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// LAUNCH-09, PERM-07: --permission-mode and --dangerously-skip-permissions
// reach session.configure; bypass only when asked for explicitly.
func TestPermissionModeFlags(t *testing.T) {
	cases := []struct {
		args []string
		want string // permission_mode sent ("" = none)
	}{
		{nil, ""},
		{[]string{"--permission-mode", "plan"}, "plan"},
		{[]string{"--dangerously-skip-permissions"}, "bypassPermissions"},
		{[]string{"--dangerously-skip-permissions", "--permission-mode", "acceptEdits"}, "acceptEdits"},
		{[]string{"--allow-dangerously-skip-permissions"}, ""},
	}
	for _, c := range cases {
		o, err := parseFlags(c.args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		f := daemonlink.NewFake()
		f.Caps = daemonlink.CapabilitiesFrom("1", []string{"session.configure"}, nil)
		if code := applySessionFlags(context.Background(), f, f.Caps, "ses-1", o); code != 0 {
			t.Fatalf("%v: exit %d", c.args, code)
		}
		calls := f.CallsTo("session.configure")
		got := ""
		if len(calls) == 1 {
			got, _ = calls[0].Args[1].(map[string]any)["permission_mode"].(string)
		}
		if got != c.want {
			t.Fatalf("%v: permission_mode %q, want %q", c.args, got, c.want)
		}
		// session.configure needs a controller attachment (the daemon
		// answers "unauthorized" otherwise): attach comes first.
		if c.want != "" {
			all := f.Calls()
			if len(all) < 2 || all[0].Method != "session.attach" || all[0].Args[1] != daemonlink.RoleController {
				t.Fatalf("%v: calls %+v, want attach as controller before configure", c.args, all)
			}
		}
	}
}

// A permission mode the daemon refuses stops the launch with an error
// instead of running in another mode than the user asked for.
func TestRefusedPermissionModeExits(t *testing.T) {
	o, err := parseFlags([]string{"--dangerously-skip-permissions"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	f := daemonlink.NewFake()
	f.Caps = daemonlink.CapabilitiesFrom("1", nil, nil) // no session.configure
	if code := applySessionFlags(context.Background(), f, f.Caps, "ses-1", o); code != exitError {
		t.Fatalf("exit %d, want %d", code, exitError)
	}
}

// PERM-19, D14: the approval alert is off unless tui.json turns it on.
func TestNotifyConfig(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "tui.json")
	if c, _ := loadTUIConfig(p); c.notify() != (app.NotifyOptions{}) {
		t.Fatalf("default notify = %+v, want off", c.notify())
	}
	if err := os.WriteFile(p, []byte(`{"approvalNotify":"osc9","approvalTitleBadge":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := loadTUIConfig(p)
	if err != nil || c.notify() != (app.NotifyOptions{Mode: app.NotifyOSC9, TitleBadge: true}) {
		t.Fatalf("got %+v %v", c.notify(), err)
	}
}

// LAUNCH-05: the trust prompt runs only when sxh-daemon needs a decision; a
// non-interactive launch explains instead of hanging.
func TestWorkspaceTrustGate(t *testing.T) {
	ctx := context.Background()
	f := daemonlink.NewFake()
	var errw bytes.Buffer
	if ok, _ := workspaceTrust(ctx, f, f.Caps, "/w/calc", term.Caps{}, false, false, &errw); !ok {
		t.Fatal("gate closed: the launch must go on")
	}
	if len(f.CallsTo("workspace.trust.get")) != 0 {
		t.Fatal("workspace.trust.get called without the workspace_trust gate")
	}

	f.Caps = daemonlink.CapabilitiesFrom("1", nil, []string{"workspace_trust"})
	trusted := true
	f.CallFn = func(method string, params, result any) error {
		info := dialogs.TrustInfo{Path: "/w/calc", Trusted: trusted, Required: true}
		b, _ := json.Marshal(info)
		return json.Unmarshal(b, result)
	}
	if ok, _ := workspaceTrust(ctx, f, f.Caps, "/w/calc", term.Caps{}, false, false, &errw); !ok {
		t.Fatal("trusted workspace: the launch must go on")
	}
	trusted = false
	ok, code := workspaceTrust(ctx, f, f.Caps, "/w/calc", term.Caps{}, false, false, &errw)
	if ok || code != exitError || !strings.Contains(errw.String(), "/w/calc is not trusted yet") {
		t.Fatalf("untrusted, non-interactive: ok=%v code=%d stderr=%q", ok, code, errw.String())
	}
	if !untrusted(&daemonlink.RPCError{Code: daemonlink.CodeUntrusted}) || untrusted(nil) {
		t.Fatal("untrusted() does not match -32006")
	}
}
