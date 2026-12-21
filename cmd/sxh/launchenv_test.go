package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

func launchEnvFake() *daemonlink.FakeLink {
	f := daemonlink.NewFake()
	f.Caps = daemonlink.CapabilitiesFrom("1", []string{"session.env.set", "shell.status"}, []string{"shell_launch_env"})
	f.Handle("shell.status", func(any) (any, error) {
		return map[string]any{"env_allow": []string{"PATH", "VIRTUAL_ENV", "LC_*", "MY_SITE_VAR"}}, nil
	})
	f.Handle("session.attach", func(any) (any, error) { return map[string]any{}, nil })
	f.Handle("session.env.set", func(any) (any, error) { return map[string]any{"ignored": []string{}}, nil })
	return f
}

var testEnviron = []string{"PATH=/venv/bin:/usr/bin:.", "VIRTUAL_ENV=/venv", "MY_SITE_VAR=1", "LC_ALL=C.UTF-8",
	"LD_PRELOAD=/x.so", "SXH_AUTH_TOKEN=secret", "HOME=/home/u", "OPENAI_API_KEY=k"}

func TestLaunchEnvIsPassedToTheSession(t *testing.T) {
	o, err := parseFlags(nil, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	f := launchEnvFake()
	var warn bytes.Buffer
	applyLaunchEnv(context.Background(), f, f.Caps, "ses-1", o, testEnviron, &warn)
	if warn.Len() != 0 {
		t.Fatalf("warning: %s", warn.String())
	}
	var att struct {
		SessionID string `json:"session_id"`
		ClientID  string `json:"client_id"`
		Role      string `json:"role"`
	}
	if c := f.CallsTo("session.attach"); len(c) != 1 || daemonlink.Params(c[0], &att) != nil {
		t.Fatalf("attach calls: %+v", f.Calls())
	}
	if att.SessionID != "ses-1" || att.Role != "approver" || att.ClientID != f.ClientID() {
		t.Fatalf("attach: %+v", att)
	}
	var set struct {
		SessionID string            `json:"session_id"`
		Env       map[string]string `json:"env"`
	}
	if err := daemonlink.Params(f.CallsTo("session.env.set")[0], &set); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"PATH": "/venv/bin:/usr/bin", "VIRTUAL_ENV": "/venv", "MY_SITE_VAR": "1", "LC_ALL": "C.UTF-8"}
	if set.SessionID != "ses-1" || len(set.Env) != len(want) {
		t.Fatalf("env.set: %+v", set)
	}
	for k, v := range want {
		if set.Env[k] != v {
			t.Fatalf("%s = %q (all: %v)", k, set.Env[k], set.Env)
		}
	}
}

func TestLaunchEnvSkipped(t *testing.T) {
	for _, args := range [][]string{{"--no-shell-env"}, {"--role", "controller"}, {"--role", "observer"}} {
		o, err := parseFlags(args, &bytes.Buffer{})
		if err != nil {
			t.Fatal(err)
		}
		f := launchEnvFake()
		applyLaunchEnv(context.Background(), f, f.Caps, "ses-1", o, testEnviron, &bytes.Buffer{})
		if len(f.Calls()) != 0 {
			t.Fatalf("%v: calls %+v", args, f.Calls())
		}
	}
	// An older daemon without the feature: nothing is sent, no warning.
	o, _ := parseFlags(nil, &bytes.Buffer{})
	f := daemonlink.NewFake()
	var warn bytes.Buffer
	applyLaunchEnv(context.Background(), f, f.Caps, "ses-1", o, testEnviron, &warn)
	if len(f.Calls()) != 0 || warn.Len() != 0 {
		t.Fatalf("old daemon: %+v %q", f.Calls(), warn.String())
	}
	// A refusal is a warning; the session still starts.
	g := launchEnvFake()
	g.Handle("session.env.set", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Method: "session.env.set", Code: -32004, Message: "denied"}
	})
	warn.Reset()
	applyLaunchEnv(context.Background(), g, g.Caps, "ses-1", o, testEnviron, &warn)
	if !strings.Contains(warn.String(), "do not get this shell's environment") {
		t.Fatalf("warning: %q", warn.String())
	}
}

// OWN-100: with feature session_keys the launch also sends the provider
// key variables shell.status names (key_env), and only those; never from
// inside a session's environment; a refusal is its own warning.
func TestLaunchSendsShellKeys(t *testing.T) {
	o, _ := parseFlags(nil, &bytes.Buffer{})
	keysFake := func() *daemonlink.FakeLink {
		f := launchEnvFake()
		f.Caps = daemonlink.CapabilitiesFrom("1", []string{"session.env.set", "shell.status", "session.keys.set"}, []string{"shell_launch_env", "session_keys"})
		f.Handle("shell.status", func(any) (any, error) {
			return map[string]any{"env_allow": []string{"PATH"}, "key_env": []string{"OPENAI_API_KEY", "GW_KEY"}}, nil
		})
		f.Handle("session.keys.set", func(any) (any, error) { return map[string]any{"keys": []string{"OPENAI_API_KEY"}}, nil })
		return f
	}
	f := keysFake()
	var warn bytes.Buffer
	applyLaunchEnv(context.Background(), f, f.Caps, "ses-1", o, testEnviron, &warn)
	var set struct {
		SessionID string            `json:"session_id"`
		Keys      map[string]string `json:"keys"`
	}
	c := f.CallsTo("session.keys.set")
	if warn.Len() != 0 || len(c) != 1 || daemonlink.Params(c[0], &set) != nil {
		t.Fatalf("calls %+v, warning %q", f.Calls(), warn.String())
	}
	if set.SessionID != "ses-1" || len(set.Keys) != 1 || set.Keys["OPENAI_API_KEY"] != "k" {
		t.Fatalf("keys.set: %+v", set)
	}
	// Inside a session's environment: no keys.
	f = keysFake()
	applyLaunchEnv(context.Background(), f, f.Caps, "ses-1", o, append(append([]string(nil), testEnviron...), "SXH_SESSION_ID=ses-0"), &warn)
	if len(f.CallsTo("session.keys.set")) != 0 || len(f.CallsTo("session.env.set")) != 1 {
		t.Fatalf("inside a session: %+v", f.Calls())
	}
	// --no-shell-env: neither.
	nse, _ := parseFlags([]string{"--no-shell-env"}, &bytes.Buffer{})
	f = keysFake()
	applyLaunchEnv(context.Background(), f, f.Caps, "ses-1", nse, testEnviron, &warn)
	if len(f.Calls()) != 0 {
		t.Fatalf("--no-shell-env: %+v", f.Calls())
	}
	// A refusal (a detached client) is a warning of its own.
	f = keysFake()
	f.Handle("session.keys.set", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Method: "session.keys.set", Code: -32004, Message: "keys are refused from a detached process"}
	})
	warn.Reset()
	applyLaunchEnv(context.Background(), f, f.Caps, "ses-1", o, testEnviron, &warn)
	if !strings.Contains(warn.String(), "this shell's API keys are not used for the session") || strings.Contains(warn.String(), "do not get this shell's environment") {
		t.Fatalf("warning: %q", warn.String())
	}
}
