package application

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// Claude Code 2.1.351's print mode in a folder nobody trusted (live,
// docs/cc-parity/captures/cc-2.1.351/sdkctl/sdk3-allow): the allow
// entries of .claude/settings.local.json apply, those of
// .claude/settings.json are ignored with a warning, and a prompt offers
// to save a rule in the local settings (permission_suggestions addRules,
// destination localSettings). --ignore-persisted-trust reads neither.
func TestPrintModeLoadsLocalAllowRules(t *testing.T) {
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	work := t.TempDir()
	dir := filepath.Join(work, ".sxh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("settings.json", `{"permissions": {"allow": ["Bash(make *)"]}}`)
	write("settings.local.json", `{"permissions": {"allow": ["Bash(touch *)"]}}`)
	allows := func(cfg map[string]string) (rules map[string]bool, noLocal bool, warned bool, id string) {
		t.Helper()
		sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "p", WorkspacePath: work, AllowUntrusted: true, Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		snap, err := s.SettingsForSession(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		rules = map[string]bool{}
		for _, r := range snap.Rules {
			rules[r.Text] = true
		}
		for _, d := range snap.Diagnostics {
			if strings.Contains(d.Message, "permissions.allow") && strings.Contains(d.Message, "has not been trusted") {
				warned = true
			}
		}
		return rules, s.settingsMod().policy(ctx, sess.ID, work).NoLocalRules, warned, sess.ID
	}
	rules, noLocal, warned, id := allows(map[string]string{ConfigNonInteractive: "true"})
	if !rules["Bash(touch *)"] || rules["Bash(make *)"] || noLocal || !warned {
		t.Fatalf("print mode: rules %v, NoLocalRules %v, warned %v", rules, noLocal, warned)
	}
	// The answer that keeps a rule writes the local file.
	raw, _ := json.Marshal([]string{"Bash(npm test *)"})
	if _, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: id, Scope: string(settings.ScopeLocal), Key: settings.KeyAllow, Op: string(settings.OpAdd), Value: raw, By: "test"}); err != nil {
		t.Fatalf("save a local rule from a print session: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.local.json")); !strings.Contains(string(b), "npm test") {
		t.Errorf("local settings after the save: %s", b)
	}
	if _, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: id, Scope: string(settings.ScopeProject), Key: settings.KeyAllow, Op: string(settings.OpAdd), Value: raw, By: "test"}); err == nil {
		t.Error("a print session wrote the project settings of an undecided folder")
	}
	// --ignore-persisted-trust: no allow entry of either file, no local rule offered.
	rules, noLocal, _, _ = allows(map[string]string{ConfigNonInteractive: "true", ConfigIgnoreTrust: "true"})
	if rules["Bash(touch *)"] || rules["Bash(make *)"] || !noLocal {
		t.Errorf("ignore persisted trust: rules %v, NoLocalRules %v", rules, noLocal)
	}
}

// The selection a permission check read just before `sxh -p` marked the
// session non-interactive must not outlive the mark: CI's fast runner
// asked can_use_tool within the selection cache's 200 ms and lost
// Claude Code's addRules (localSettings) suggestion (v0.1.109 ci).
func TestNonInteractiveMarkDropsTheCachedSelection(t *testing.T) {
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	work := t.TempDir()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "p", WorkspacePath: work, AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	if !s.settingsMod().policy(ctx, sess.ID, work).NoLocalRules {
		t.Fatal("an untrusted interactive session loads its local settings")
	}
	if _, err := s.SessionConfigure(ctx, sess.ID, map[string]string{ConfigNonInteractive: "true"}, "test"); err != nil {
		t.Fatal(err)
	}
	if s.settingsMod().policy(ctx, sess.ID, work).NoLocalRules {
		t.Fatal("right after the non-interactive mark the session still reads as untrusted (stale selection)")
	}
}
