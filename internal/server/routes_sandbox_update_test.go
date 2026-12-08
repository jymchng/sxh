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

// sandbox.update (/sandbox): the keys go to the user settings, the file
// the daemon reads the sandbox from, and apply without a restart; a
// managed "sandbox" key locks them.
func TestSandboxUpdate(t *testing.T) {
	user := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv(settings.EnvUserFile, user)
	e := startE1(t, nil)
	ctx := context.Background()
	if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Path    string `json:"path"`
		Changed bool   `json:"changed"`
		Status  struct {
			Enabled          bool     `json:"enabled"`
			AutoAllow        bool     `json:"auto_allow"`
			AllowUnsandboxed bool     `json:"allow_unsandboxed_commands"`
			Excluded         []string `json:"excluded_commands"`
		} `json:"status"`
	}
	on, off := true, false
	if err := e.c.Do(ctx, "sandbox.update", map[string]any{"session_id": e.sid, "enabled": on, "auto_allow": on, "allow_unsandboxed_commands": off}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Path != user || !res.Changed || !res.Status.Enabled || !res.Status.AutoAllow || res.Status.AllowUnsandboxed {
		t.Fatalf("mode: %+v", res)
	}
	for range 2 {
		if err := e.c.Do(ctx, "sandbox.update", map[string]any{"session_id": e.sid, "exclude": "npm run test:*"}, &res); err != nil {
			t.Fatal(err)
		}
	}
	if len(res.Status.Excluded) != 1 || res.Status.Excluded[0] != "npm run test:*" {
		t.Fatalf("exclude: %+v", res.Status)
	}
	raw, _ := os.ReadFile(user)
	var doc struct {
		Sandbox map[string]any `json:"sandbox"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if doc.Sandbox["enabled"] != true || doc.Sandbox["autoAllowBashIfSandboxed"] != true || doc.Sandbox["allowUnsandboxedCommands"] != false ||
		len(doc.Sandbox["excludedCommands"].([]any)) != 1 {
		t.Fatalf("settings.json: %s", raw)
	}

	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(managed, []byte(`{"sandbox":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvManagedFile, managed)
	e2 := startE1(t, nil)
	if _, err := e2.c.SessionAttach(ctx, e2.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	err := e2.c.Do(ctx, "sandbox.update", map[string]any{"session_id": e2.sid, "enabled": off}, &res)
	if err == nil || !strings.Contains(err.Error(), "Sandbox settings can't be changed here. Higher-priority settings override them.") {
		t.Fatalf("managed: %v", err)
	}
}
