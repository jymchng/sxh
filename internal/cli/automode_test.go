package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/permissions/automode"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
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
// says when there is nothing to review. The command asks sxh-daemon for
// all of it (ARCH-01: a client links no daemon package).
func TestAutoModeCommand(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "settings.json")
	t.Setenv(settings.EnvUserFile, user)
	t.Setenv(settings.EnvManagedFile, filepath.Join(dir, "managed-settings.json"))
	d := daemontest.Start(t, daemontest.Options{})
	c := d.Client(t)
	prev := autoModeCall
	t.Cleanup(func() { autoModeCall = prev })
	autoModeCall = func(ctx context.Context, method string, params, out any) error { return c.Do(ctx, method, params, out) }

	var rules map[string][]string
	out, code := autoMode(t, "", "defaults")
	if err := json.Unmarshal([]byte(out), &rules); err != nil || code != 0 {
		t.Fatalf("defaults: %v (exit %d)\n%s", err, code, out)
	}
	def := automode.Defaults()
	if len(rules["allow"]) != len(def.Allow) || len(rules["soft_deny"]) != len(def.SoftDeny) ||
		len(rules["hard_deny"]) != len(def.HardDeny) || len(rules["environment"]) != len(def.Environment) {
		t.Fatalf("defaults: %d allow, %d soft_deny, %d hard_deny, %d environment", len(rules["allow"]), len(rules["soft_deny"]), len(rules["hard_deny"]), len(rules["environment"]))
	}
	if i, j := strings.Index(out, `"allow"`), strings.Index(out, `"soft_deny"`); i < 0 || j < i ||
		strings.Index(out, `"hard_deny"`) < j || strings.Index(out, `"environment"`) < strings.Index(out, `"hard_deny"`) {
		t.Fatalf("member order:\n%.300s", out)
	}
	out, _ = autoMode(t, "", "defaults", "--label", "git")
	rules = nil
	if err := json.Unmarshal([]byte(out), &rules); err != nil || len(rules["soft_deny"]) == 0 || len(rules["soft_deny"]) >= len(def.SoftDeny) || len(rules["environment"]) != 0 {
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
	// sxh-daemon notices the edit of the file within its poll interval.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		out, _ = autoMode(t, "", "config")
		if strings.Contains(out, "/srv/prod") || time.Now().After(deadline) {
			break
		}
	}
	rules = nil
	if err := json.Unmarshal([]byte(out), &rules); err != nil || len(rules["soft_deny"]) != len(def.SoftDeny)+1 ||
		rules["soft_deny"][len(def.SoftDeny)] != "Never touch files under /srv/prod" || len(rules["allow"]) != len(def.Allow) {
		t.Fatalf("config: %v\n%.400s", err, out)
	}
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"- **Never touch**: say which operations.\n"}})
	if out, _ := autoMode(t, "", "critique", "--model", "m2"); out != "Analyzing your auto mode rules…\n\n- **Never touch**: say which operations.\n" {
		t.Fatalf("critique: %q", out)
	}
	if reqs := d.Fake().Requests(); len(reqs) != 1 || reqs[0].Model != "m2" {
		t.Fatalf("critique requests: %+v", reqs)
	}
	head := "This resets auto mode to its defaults by removing the autoMode section from " + user + ":\n  - soft_deny (2 entries)\n"
	// Claude Code 2.1.358: a declined reset says "Aborted." on stderr
	// and exits with status 1 (an answer of "n" and an empty stdin).
	for _, answer := range []string{"n\n", ""} {
		var stdout, stderr bytes.Buffer
		code := autoModeCmd(context.Background(), []string{"reset"}, strings.NewReader(answer), &stdout, &stderr)
		if code != 1 || stdout.String() != head+"Reset auto mode configuration to defaults? [y/N] " || stderr.String() != "Aborted.\n" {
			t.Fatalf("reset declined with %q (exit %d): stdout %q stderr %q", answer, code, stdout.String(), stderr.String())
		}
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

// Claude Code 2.1.358: when the model cannot be asked, `auto-mode
// critique` leaves a blank line on stdout, says why on stderr and exits
// with status 1.
func TestAutoModeCritiqueFailure(t *testing.T) {
	prev := autoModeCall
	t.Cleanup(func() { autoModeCall = prev })
	autoModeCall = func(_ context.Context, method string, _, out any) error {
		if method == "permission.auto_mode.rules" {
			return json.Unmarshal([]byte(`{"custom":true}`), out)
		}
		return errors.New("Connection error.")
	}
	var stdout, stderr bytes.Buffer
	code := autoModeCmd(context.Background(), []string{"critique"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 || stdout.String() != "Analyzing your auto mode rules…\n\n\n" || stderr.String() != "Couldn't analyze rules: Connection error.\n" {
		t.Fatalf("exit %d: stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
}

// `sxh auto-mode` and `sxh purge` start sxh-daemon when none answers
// (Claude Code needs nothing running for them), unless the user turned
// autostart off.
func TestConnectStartingStartsTheDaemon(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(settings.EnvUserFile, filepath.Join(dir, "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(dir, "managed-settings.json"))
	sock := filepath.Join(dir, "none.sock")
	t.Setenv("SXH_SOCKET_PATH", sock)
	prevStart, prevAllowed := ensureDaemon, AutostartAllowed
	t.Cleanup(func() { ensureDaemon, AutostartAllowed = prevStart, prevAllowed })

	started := 0
	ensureDaemon = func(context.Context) error { started++; return errors.New("no binary") }
	AutostartAllowed = func() bool { return false }
	if _, err := connectStarting(context.Background()); err == nil || started != 0 || !strings.Contains(err.Error(), "sxh daemon start") {
		t.Fatalf("autostart off: started %d, err %v", started, err)
	}
	AutostartAllowed = func() bool { return true }
	if _, err := connectStarting(context.Background()); err == nil || started != 1 || !strings.Contains(err.Error(), "sxh daemon start") {
		t.Fatalf("a start that fails: started %d, err %v", started, err)
	}
	// A start that works: the second dial reaches the daemon.
	d := daemontest.Start(t, daemontest.Options{})
	ensureDaemon = func(context.Context) error {
		started++
		t.Setenv("SXH_SOCKET_PATH", d.Socket)
		return nil
	}
	c, err := connectStarting(context.Background())
	if err != nil || started != 2 {
		t.Fatalf("after a start: started %d, err %v", started, err)
	}
	c.Close()
}
