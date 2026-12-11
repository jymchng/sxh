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
		// PERM-27: auto is a mode; "manual" is Claude Code's name of
		// the default one.
		{[]string{"--permission-mode", "auto"}, "auto"},
		{[]string{"--permission-mode", "manual"}, "default"},
		// Claude Code 2.1.339 still accepts "default" (not listed in
		// help or the error text) and starts in manual mode.
		{[]string{"--permission-mode", "default"}, "default"},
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

// PERM-27: --permission-mode auto where auto mode is turned off starts
// in the default mode without an error, as Claude Code does; the other
// launch changes still apply.
func TestRefusedAutoModeFallsBackSilently(t *testing.T) {
	o, err := parseFlags([]string{"--permission-mode", "auto", "--model", "m1"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	f := daemonlink.NewFake()
	f.Caps = daemonlink.CapabilitiesFrom("1", []string{"session.configure"}, nil)
	f.SetError(&daemonlink.RPCError{Method: "session.configure", Code: daemonlink.CodeDenied, Message: "denied"})
	// The fake refuses every call: the launch still goes on (exit 0),
	// and what is retried no longer asks for a mode.
	if code := applySessionFlags(context.Background(), f, f.Caps, "ses-1", o); code != 0 {
		t.Fatalf("exit %d, want 0: a refused auto mode must not stop the launch", code)
	}
	calls := f.CallsTo("session.configure")
	if len(calls) == 0 {
		t.Fatal("the other launch changes were not retried")
	}
	last := calls[len(calls)-1].Args[1].(map[string]any)
	if _, has := last["permission_mode"]; has || last["model"] != "m1" {
		t.Fatalf("the retry = %+v, want the model without a mode", last)
	}
}

// PERM-19, D14: the approval alert is off unless the settings turn it on
// (sxhTui.approvalNotify).
func TestNotifyConfig(t *testing.T) {
	if c := configFrom(prefsOf(t, ""), noEnv); c.notify() != (app.NotifyOptions{}) {
		t.Fatalf("default notify = %+v, want off", c.notify())
	}
	c := configFrom(prefsOf(t, `{"sxhTui":{"approvalNotify":"osc9","approvalTitleBadge":true}}`), noEnv)
	if c.notify() != (app.NotifyOptions{Mode: app.NotifyOSC9, TitleBadge: true}) {
		t.Fatalf("got %+v", c.notify())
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

// TOOL-82: the linear interface (a screen reader) has no dialogs, so it
// asks the trust question on a line; only "yes" trusts, and the home
// folder's Yes is not recorded (TOOL-84).
func TestLinearTrustQuestion(t *testing.T) {
	ctx := context.Background()
	lin := term.Caps{Linear: true, Home: "/home/dev"}
	prev := trustLine
	t.Cleanup(func() { trustLine = prev })
	ask := func(answer string, home bool) (*daemonlink.FakeLink, bool, int, string) {
		t.Helper()
		f := daemonlink.NewFake()
		f.Caps = daemonlink.CapabilitiesFrom("1", nil, []string{"workspace_trust"})
		f.CallFn = func(method string, params, result any) error {
			if method != "workspace.trust.get" {
				return nil
			}
			b, _ := json.Marshal(dialogs.TrustInfo{Path: "/w/calc", Required: true, Home: home,
				Loads: []dialogs.TrustLoad{{Kind: "hooks", Path: "/w/calc/.sxh/hooks.json"}}})
			return json.Unmarshal(b, result)
		}
		trustLine = func() io.Reader { return strings.NewReader(answer) }
		var out bytes.Buffer
		ok, code := workspaceTrust(ctx, f, f.Caps, "/w/calc", lin, false, false, &out)
		return f, ok, code, out.String()
	}
	f, ok, code, out := ask("yes\nnext line", false)
	if !ok || code != exitOK || len(f.CallsTo("workspace.trust.set")) != 1 {
		t.Fatalf("yes: ok=%v code=%d calls=%v", ok, code, f.Calls())
	}
	for _, want := range []string{"Accessing workspace:", "/w/calc", "Quick safety check: Is this a project you created or one you trust?",
		"sxh'll be able to read, edit, and execute files here.", "configures hooks that can run commands without asking",
		"Trusting this folder loads .sxh/hooks.json (runs commands).", "Type yes to trust it, or press Enter to exit: "} {
		if !strings.Contains(out, want) {
			t.Fatalf("question lacks %q:\n%s", want, out)
		}
	}
	for _, no := range []string{"\n", "no\n", "", "yes please\n"} {
		if f, ok, code, out := ask(no, false); ok || code != exitOK || len(f.CallsTo("workspace.trust.set")) != 0 ||
			!strings.HasSuffix(out, "\nsxh didn't start because this folder isn't trusted.\nRun sxh again and choose Yes, or run it in another folder.\n") {
			t.Fatalf("answer %q: ok=%v code=%d calls=%v\n%s", no, ok, code, f.Calls(), out)
		}
	}
	f, ok, _, out = ask("y\n", true)
	if !ok || len(f.CallsTo("workspace.trust.set")) != 0 || len(f.CallsTo("allow_untrusted")) == 0 ||
		!strings.Contains(out, "This is your home folder, so Yes lasts for this session only.") {
		t.Fatalf("home folder: ok=%v calls=%v\n%s", ok, f.Calls(), out)
	}
	// Nobody at the keyboard: the old refusal.
	trustLine = func() io.Reader { return nil }
	var errw bytes.Buffer
	f = daemonlink.NewFake()
	f.Caps = daemonlink.CapabilitiesFrom("1", nil, []string{"workspace_trust"})
	f.CallFn = func(method string, params, result any) error {
		b, _ := json.Marshal(dialogs.TrustInfo{Path: "/w/calc", Required: true})
		return json.Unmarshal(b, result)
	}
	if ok, code := workspaceTrust(ctx, f, f.Caps, "/w/calc", lin, false, false, &errw); ok || code != exitError || !strings.Contains(errw.String(), "is not trusted yet") {
		t.Fatalf("no terminal: ok=%v code=%d %q", ok, code, errw.String())
	}
}

// PERM-30: bypassPermissions at launch as Claude Code 2.1.337: refused
// for the superuser outside a sandbox (IS_SANDBOX=1 says it is one), and
// the warning shows only for a launch that starts in the mode.
func TestBypassLaunchRules(t *testing.T) {
	parse := func(args ...string) *options {
		o, err := parseFlags(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	for _, c := range []struct {
		args          []string
		wants, starts bool
	}{
		{nil, false, false},
		{[]string{"--dangerously-skip-permissions"}, true, true},
		{[]string{"--permission-mode", "bypassPermissions"}, true, true},
		{[]string{"--allow-dangerously-skip-permissions"}, true, false},
		{[]string{"--dangerously-skip-permissions", "--permission-mode", "acceptEdits"}, true, false},
		{[]string{"--permission-mode", "auto"}, false, false},
	} {
		o := parse(c.args...)
		if wantsBypass(o) != c.wants || startsInBypass(o) != c.starts {
			t.Errorf("%v: wants %v starts %v", c.args, wantsBypass(o), startsInBypass(o))
		}
	}
	if os.Geteuid() == 0 {
		t.Setenv("IS_SANDBOX", "")
		if !rootOutsideSandbox() {
			t.Error("root without IS_SANDBOX is not refused")
		}
	}
	t.Setenv("IS_SANDBOX", "1")
	if rootOutsideSandbox() {
		t.Error("IS_SANDBOX=1 is refused")
	}
	t.Setenv("IS_SANDBOX", "")
	t.Setenv("CLAUDE_CODE_BUBBLEWRAP", "1")
	if rootOutsideSandbox() {
		t.Error("CLAUDE_CODE_BUBBLEWRAP is refused")
	}
	t.Setenv("CLAUDE_CODE_BUBBLEWRAP", "")
	t.Setenv("SXH_BUBBLEWRAP", "1")
	if rootOutsideSandbox() {
		t.Error("SXH_BUBBLEWRAP is refused")
	}
}

// Owner decision 2026-12-08: daemon.permissions.allowBypass is the
// explicit opt-in that also lifts the refusal under root.
func TestDaemonAllowsBypassLiftsRootRefusal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("SXH_CONFIG_DIR", filepath.Join(dir, ".sxh"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, ".claude"))
	off := filepath.Join(dir, "off.json")
	on := filepath.Join(dir, "on.json")
	if err := os.WriteFile(off, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(on, []byte(`{"daemon":{"permissions":{"allowBypass":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if daemonAllowsBypass(off) {
		t.Error("allowBypass off reads as on")
	}
	if !daemonAllowsBypass(on) {
		t.Error("allowBypass on is not read")
	}
}
