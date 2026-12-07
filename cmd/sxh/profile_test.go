package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// --profile, --settings and --setting-sources (CFG-15): parsing, Claude
// Code's value forms, and the session.configure call.

func TestSettingsFlagValues(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.json")
	if err := os.WriteFile(file, []byte(`  {"model": "from-file"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		`{"model": "inline"}`: `{"model": "inline"}`,
		` {"a": {"b": 1}} `:   `{"a": {"b": 1}}`,
		file:                  `{"model": "from-file"}`,
	} {
		got, err := resolveSettings(in)
		if err != nil || string(got) != want {
			t.Errorf("resolveSettings(%q) = %s, %v; want %s", in, got, err, want)
		}
	}
	// Claude Code 2.1.337 (study 2.1): inline JSON only when the trimmed
	// value starts with "{" and ends with "}"; anything else is a path.
	for in, want := range map[string]string{
		`{"model": }`:                  "Error: Invalid JSON provided to --settings",
		`{"model": `:                   "Error: Settings file not found: ",
		filepath.Join(dir, "missing"): "Error: Settings file not found: " + filepath.Join(dir, "missing"),
		`[1, 2]`:                       "Error: Settings file not found: ",
		`null`:                         "Error: Settings file not found: ",
	} {
		if _, err := resolveSettings(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("resolveSettings(%q): %v, want %q", in, err, want)
		}
	}
	// A file that is not a settings object is ignored without a message.
	arr := filepath.Join(dir, "arr.json")
	_ = os.WriteFile(arr, []byte(`[1]`), 0o600)
	if got, err := resolveSettings(arr); err != nil || got != nil {
		t.Errorf("array file: %s, %v", got, err)
	}

	for in, want := range map[string]string{
		"user,project,local": "", "local, user ,project": "", "": "none", " , ": "none",
		"user": "user", "local,user": "user,local", "project,project": "project",
	} {
		if got, err := normalizeSources(in); err != nil || got != want {
			t.Errorf("normalizeSources(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := normalizeSources("user,policy"); err == nil || err.Error() != "Error processing --setting-sources: Invalid setting source: policy. Valid options are: user, project, local" {
		t.Errorf("unknown source: %v", err)
	}
}

func TestSettingsFlagsParseAndEnv(t *testing.T) {
	o, err := parseFlags([]string{"--profile", "review", "--settings", `{"model":"m"}`, "--setting-sources", "project,user"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	env := func(string) string { return "from-env" }
	ch, err := o.settingsFlags.changes(true, env)
	if err != nil || ch["profile"] != "review" || ch["setting_sources"] != "user,project" || string(ch["settings"].(json.RawMessage)) != `{"model":"m"}` {
		t.Fatalf("changes %v %v", ch, err)
	}
	// SXH_PROFILE applies to new sessions only; --profile "" overrides it.
	none, _ := parseFlags(nil, &bytes.Buffer{})
	if ch, _ := none.settingsFlags.changes(true, env); ch["profile"] != "from-env" {
		t.Fatalf("SXH_PROFILE for a new session: %v", ch)
	}
	if ch, _ := none.settingsFlags.changes(false, env); len(ch) != 0 {
		t.Fatalf("SXH_PROFILE on resume: %v", ch)
	}
	cleared, _ := parseFlags([]string{"--profile="}, &bytes.Buffer{})
	if ch, _ := cleared.settingsFlags.changes(true, env); ch["profile"] != "" {
		t.Fatalf("--profile \"\": %v", ch)
	}
	// --setting-sources "" loads none of the three files.
	empty, _ := parseFlags([]string{"--setting-sources", ""}, &bytes.Buffer{})
	if ch, _ := empty.settingsFlags.changes(false, env); ch["setting_sources"] != "none" {
		t.Fatalf("--setting-sources \"\": %v", ch)
	}
}

func TestApplySettingsFlags(t *testing.T) {
	t.Setenv(EnvProfile, "")
	o, _ := parseFlags([]string{"--profile", "review", "--setting-sources", "user"}, &bytes.Buffer{})
	f := daemonlink.NewFake()
	f.Caps = daemonlink.CapabilitiesFrom("1", []string{"session.configure", "profiles.list"}, nil)
	var stderr bytes.Buffer
	if code := applySettingsFlags(context.Background(), f, f.Caps, "ses-1", o, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	all := f.Calls()
	if len(all) != 2 || all[0].Method != "session.attach" || all[0].Args[1] != daemonlink.RoleApprover {
		t.Fatalf("calls %+v: attach as approver, then configure", all)
	}
	ch := f.CallsTo("session.configure")[0].Args[1].(map[string]any)
	if ch["profile"] != "review" || ch["setting_sources"] != "user" || ch["settings"] != nil {
		t.Fatalf("configure %v", ch)
	}

	// No flags: no call.
	g := daemonlink.NewFake()
	plain, _ := parseFlags(nil, &bytes.Buffer{})
	if code := applySettingsFlags(context.Background(), g, f.Caps, "ses-1", plain, &stderr); code != 0 || len(g.Calls()) != 0 {
		t.Fatalf("no flags: exit %d calls %v", code, g.Calls())
	}

	// An old daemon, a refused profile and a bad --settings end the launch.
	old := daemonlink.CapabilitiesFrom("1", []string{"session.configure"}, nil)
	stderr.Reset()
	if code := applySettingsFlags(context.Background(), g, old, "ses-1", o, &stderr); code != exitError || !strings.Contains(stderr.String(), "too old") {
		t.Fatalf("old daemon: exit %d %q", code, stderr.String())
	}
	h := daemonlink.NewFake()
	h.SetError(errors.New("unknown profile \"review\""))
	stderr.Reset()
	if code := applySettingsFlags(context.Background(), h, f.Caps, "ses-1", o, &stderr); code != exitError || !strings.Contains(stderr.String(), `--profile "review", --setting-sources: `) {
		t.Fatalf("refused: exit %d %q", code, stderr.String())
	}
	h.SetError(nil)
	h.Respond("session.archive", map[string]any{})
	h.Respond("session.delete", map[string]any{})
	stderr.Reset()
	// The fake has no session.configure: "method not found".
	if code := applySettingsFlags(context.Background(), h, f.Caps, "ses-1", o, &stderr); code != exitError || !strings.Contains(stderr.String(), "sxh profile list") {
		t.Fatalf("unknown profile: exit %d %q", code, stderr.String())
	}
	if n, d := len(h.CallsTo("session.archive")), len(h.CallsTo("session.delete")); n != 1 || d != 1 {
		t.Fatalf("the new session was not discarded: %d archive, %d delete calls", n, d)
	}
	resumed, _ := parseFlags([]string{"--resume", "ses-1", "--profile", "review"}, &bytes.Buffer{})
	if code := applySettingsFlags(context.Background(), h, f.Caps, "ses-1", resumed, &stderr); code != exitError || len(h.CallsTo("session.archive")) != 1 {
		t.Fatalf("a resumed session was discarded: exit %d", code)
	}
	// A missing --settings file is refused before any session exists.
	if _, err := parseFlags([]string{"--settings", "/nonexistent/s.json"}, &bytes.Buffer{}); err == nil || err.Error() != "Error: Settings file not found: /nonexistent/s.json" {
		t.Fatalf("bad --settings: %v", err)
	}
	// SXH_PROFILE is named as such in errors.
	t.Setenv(EnvProfile, "envprof")
	stderr.Reset()
	if code := applySettingsFlags(context.Background(), h, f.Caps, "ses-1", plain, &stderr); code != exitError || !strings.Contains(stderr.String(), EnvProfile+` "envprof": `) {
		t.Fatalf("SXH_PROFILE refused: exit %d %q", code, stderr.String())
	}
}
