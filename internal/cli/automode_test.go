package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/permissions/automode"
	"github.com/sxh-io/sxh/internal/settings"
)

func autoMode(t *testing.T, stdin string, args ...string) (out string, code int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code = autoModeCmd(context.Background(), args, strings.NewReader(stdin), &stdout, &stderr)
	if stderr.Len() > 0 {
		t.Logf("stderr: %s", stderr.String())
	}
	return stdout.String(), code
}

// PERM-31: `sxh auto-mode` as `claude auto-mode` in Claude Code 2.1.337:
// defaults and config print the four lists as JSON, reset removes the
// autoMode section of the user settings after a confirmation, critique
// says when there is nothing to review.
func TestAutoModeCommand(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "settings.json")
	t.Setenv(settings.EnvUserFile, user)
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"data_dir": "`+dir+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SXH_CONFIG", cfg)

	var rules map[string][]string
	out, code := autoMode(t, "", "defaults")
	if err := json.Unmarshal([]byte(out), &rules); err != nil || code != 0 {
		t.Fatalf("defaults: %v (exit %d)\n%s", err, code, out)
	}
	d := automode.Defaults()
	if len(rules["allow"]) != len(d.Allow) || len(rules["soft_deny"]) != len(d.SoftDeny) ||
		len(rules["hard_deny"]) != len(d.HardDeny) || len(rules["environment"]) != len(d.Environment) {
		t.Fatalf("defaults: %d allow, %d soft_deny, %d hard_deny, %d environment", len(rules["allow"]), len(rules["soft_deny"]), len(rules["hard_deny"]), len(rules["environment"]))
	}
	if i, j := strings.Index(out, `"allow"`), strings.Index(out, `"soft_deny"`); i < 0 || j < i ||
		strings.Index(out, `"hard_deny"`) < j || strings.Index(out, `"environment"`) < strings.Index(out, `"hard_deny"`) {
		t.Fatalf("member order:\n%.300s", out)
	}
	out, _ = autoMode(t, "", "defaults", "--label", "git")
	rules = nil
	if err := json.Unmarshal([]byte(out), &rules); err != nil || len(rules["soft_deny"]) == 0 || len(rules["soft_deny"]) >= len(d.SoftDeny) || len(rules["environment"]) != 0 {
		t.Fatalf("defaults --label git: %v\n%s", err, out)
	}
	for _, r := range rules["soft_deny"] {
		if !strings.HasPrefix(strings.ToLower(r), "git") {
			t.Fatalf("--label git kept %q", r)
		}
	}

	// Nothing configured.
	if out, code := autoMode(t, "", "reset"); code != 0 ||
		out != "Auto mode configuration is already at defaults — "+user+" has no autoMode section.\n" {
		t.Fatalf("reset at defaults (exit %d): %q", code, out)
	}
	if out, _ := autoMode(t, "", "critique"); out != "No custom auto mode rules found.\n\n"+
		"Add rules to your settings file under autoMode.{allow, soft_deny, hard_deny, environment}.\n"+
		"Run `sxh auto-mode defaults` to see the default rules for reference.\n" {
		t.Fatalf("critique without rules: %q", out)
	}

	// The user's rules.
	if err := os.WriteFile(user, []byte(`{"model": "m", "autoMode": {"soft_deny": ["$defaults", "Never touch files under /srv/prod"]}, "env": {"A": "b"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _ = autoMode(t, "", "config")
	rules = nil
	if err := json.Unmarshal([]byte(out), &rules); err != nil || len(rules["soft_deny"]) != len(d.SoftDeny)+1 ||
		rules["soft_deny"][len(d.SoftDeny)] != "Never touch files under /srv/prod" || len(rules["allow"]) != len(d.Allow) {
		t.Fatalf("config: %v\n%.400s", err, out)
	}
	prev := autoModeCritiquer
	t.Cleanup(func() { autoModeCritiquer = prev })
	autoModeCritiquer = func(_ context.Context, model string) (bool, string, error) {
		return true, "- **Never touch**: say which operations.\n", nil
	}
	if out, _ := autoMode(t, "", "critique", "--model", "m2"); out != "Analyzing your auto mode rules…\n\n- **Never touch**: say which operations.\n" {
		t.Fatalf("critique: %q", out)
	}
	head := "This resets auto mode to its defaults by removing the autoMode section from " + user + ":\n  - soft_deny (2 entries)\n"
	if out, code := autoMode(t, "n\n", "reset"); code != 0 || out != head+"Reset auto mode configuration to defaults? [y/N] Aborted.\n" {
		t.Fatalf("reset declined (exit %d): %q", code, out)
	}
	if _, ok, _ := settings.Member(user, "autoMode"); !ok {
		t.Fatal("a declined reset removed the section")
	}
	if out, code := autoMode(t, "", "reset", "-y"); code != 0 || out != head+
		"Auto mode configuration reset to defaults — autoMode section removed from "+user+".\nRun `sxh auto-mode config` to see the effective rules.\n" {
		t.Fatalf("reset -y (exit %d): %q", code, out)
	}
	data, _ := os.ReadFile(user)
	if s := string(data); strings.Contains(s, "autoMode") || !strings.Contains(s, `"model": "m"`) || !strings.Contains(s, `"A": "b"`) {
		t.Fatalf("the file after reset:\n%s", s)
	}
	if out, code := autoMode(t, "", "help"); code != 0 || !strings.Contains(out, "Inspect or reset auto mode configuration") {
		t.Fatalf("help (exit %d): %q", code, out)
	}
}
