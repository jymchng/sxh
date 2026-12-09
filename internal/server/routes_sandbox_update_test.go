package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// sandbox.update (/sandbox), as Claude Code 2.1.337: the mode, the
// overrides and an exclusion go to the project's local settings, which
// the session's sandbox reads at once; project settings carry sandbox
// keys too; a managed sandbox mode locks them, and under the strict
// sandbox only trusted scopes' exclusions count.
func TestSandboxUpdate(t *testing.T) {
	user := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv(settings.EnvUserFile, user)
	e := startE1(t, nil)
	ctx := context.Background()
	if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.ws, ".sxh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, ".sxh", "settings.json"), []byte(`{"sandbox":{"excludedCommands":["docker *"],"network":{"allowedDomains":["github.com"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	type result struct {
		Path    string `json:"path"`
		Changed bool   `json:"changed"`
		Status  struct {
			Enabled          bool     `json:"enabled"`
			AutoAllow        bool     `json:"auto_allow"`
			AllowUnsandboxed bool     `json:"allow_unsandboxed_commands"`
			Excluded         []string `json:"excluded_commands"`
			Network          struct {
				Allowed []string `json:"allowed_domains"`
			} `json:"network"`
		} `json:"status"`
	}
	var res result
	on, off := true, false
	if err := e.c.Do(ctx, "sandbox.update", map[string]any{"session_id": e.sid, "enabled": on, "auto_allow": on, "allow_unsandboxed_commands": off}, &res); err != nil {
		t.Fatal(err)
	}
	local := settings.LocalPath(e.ws)
	if res.Path != local || !res.Changed || !res.Status.Enabled || !res.Status.AutoAllow || res.Status.AllowUnsandboxed {
		t.Fatalf("mode: %+v", res)
	}
	waitFor(t, "the project settings' network", func() bool {
		var st struct {
			Network struct {
				Allowed []string `json:"allowed_domains"`
			} `json:"network"`
		}
		return e.c.Do(ctx, "sandbox.status", map[string]any{"session_id": e.sid}, &st) == nil && strings.Join(st.Network.Allowed, ",") == "github.com"
	})
	for range 2 {
		if err := e.c.Do(ctx, "sandbox.update", map[string]any{"session_id": e.sid, "exclude": "npm run test:*"}, &res); err != nil {
			t.Fatal(err)
		}
	}
	if res.Path != local || strings.Join(res.Status.Excluded, ",") != "docker *,npm run test:*" {
		t.Fatalf("exclude: %+v", res)
	}
	raw, _ := os.ReadFile(local)
	var doc struct {
		Sandbox map[string]any `json:"sandbox"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if doc.Sandbox["enabled"] != true || doc.Sandbox["autoAllowBashIfSandboxed"] != true || doc.Sandbox["allowUnsandboxedCommands"] != false ||
		len(doc.Sandbox["excludedCommands"].([]any)) != 1 {
		t.Fatalf("settings.local.json: %s", raw)
	}
	if _, err := os.Stat(user); !os.IsNotExist(err) {
		raw, _ := os.ReadFile(user)
		t.Fatalf("the user settings were written: %s", raw)
	}

	// The strict sandbox (managed allowUnsandboxedCommands false):
	// exclusions count only from trusted scopes and go to the user file.
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(managed, []byte(`{"sandbox":{"allowUnsandboxedCommands":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvManagedFile, managed)
	e2 := startE1(t, nil)
	if _, err := e2.c.SessionAttach(ctx, e2.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e2.ws, ".sxh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e2.ws, ".sxh", "settings.json"), []byte(`{"sandbox":{"excludedCommands":["docker *"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e2.c.WorkspaceTrustSet(ctx, e2.ws, true); err != nil {
		t.Fatal(err)
	}
	for _, params := range []map[string]any{{"enabled": off}, {"exclude": "make *"}} {
		params["session_id"] = e2.sid
		err := e2.c.Do(ctx, "sandbox.update", params, &res)
		if err == nil || !strings.Contains(err.Error(), "Sandbox settings can't be changed here. Higher-priority settings override them.") {
			t.Fatalf("managed %v: %v", params, err)
		}
	}
	var st struct {
		Excluded []string `json:"excluded_commands"`
	}
	if err := e2.c.Do(ctx, "sandbox.status", map[string]any{"session_id": e2.sid}, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Excluded) != 0 {
		t.Fatalf("a project exclusion counts under the strict sandbox: %v", st.Excluded)
	}
}
