package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

type profileEnv struct {
	t    *testing.T
	d    *daemontest.Daemon
	c    *client.Client
	ws   string
	user string
}

func startProfiles(t *testing.T) *profileEnv {
	t.Helper()
	dir := t.TempDir()
	e := &profileEnv{t: t, user: filepath.Join(dir, "config", "sxh", "settings.json")}
	t.Setenv(settings.EnvUserFile, e.user)
	t.Setenv(settings.EnvManagedFile, filepath.Join(dir, "etc", "managed-settings.json"))
	e.d = daemontest.Start(t, daemontest.Options{})
	e.ws = filepath.Join(e.d.Dir, "ws")
	if err := os.MkdirAll(e.ws, 0o755); err != nil {
		t.Fatal(err)
	}
	e.c = e.d.Client(t)
	return e
}

func (e *profileEnv) run(stdin string, args ...string) (string, string, error) {
	e.t.Helper()
	var out, errb bytes.Buffer
	err := runProfile(context.Background(), e.c, e.ws, args, strings.NewReader(stdin), &out, &errb)
	return out.String(), errb.String(), err
}

func (e *profileEnv) profilePath(name string) string {
	return filepath.Join(filepath.Dir(e.user), "profiles", name+".json")
}

func (e *profileEnv) sessions() int {
	e.t.Helper()
	list, err := e.c.SessionList(context.Background(), client.SessionListOptions{})
	if err != nil {
		e.t.Fatal(err)
	}
	return len(list)
}

func TestProfileCommandLifecycle(t *testing.T) {
	e := startProfiles(t)
	if out, _, err := e.run("", "list"); err != nil || !strings.Contains(out, "No profiles") {
		t.Fatalf("empty list: %q %v", out, err)
	}
	out, _, err := e.run("", "create", "review", "--description", "Review only")
	if err != nil || !strings.Contains(out, "Created user profile review") {
		t.Fatalf("create: %q %v", out, err)
	}
	data, err := os.ReadFile(e.profilePath("review"))
	if err != nil || !strings.Contains(string(data), `"description": "Review only"`) {
		t.Fatalf("profile file: %q %v", data, err)
	}
	if n := e.sessions(); n != 0 {
		t.Fatalf("the temporary session was left behind: %d sessions", n)
	}
	if _, _, err := e.run("", "create", "review"); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("second create: %v", err)
	}
	if _, _, err := e.run("", "create", "review", "--force", "--description", "Again"); err != nil {
		t.Fatalf("create --force: %v", err)
	}
	if _, _, err := e.run("", "create", "Bad"); err == nil {
		t.Fatal("created a profile with an invalid name")
	}
	if _, _, err := e.run("", "create", "team", "--scope", "project"); !client.IsUntrustedWorkspace(err) {
		t.Fatalf("project profile in an untrusted workspace: %v", err)
	}

	// edit: the editor rewrites the file; an invalid edit is refused and
	// offered again.
	editor := filepath.Join(t.TempDir(), "ed.sh")
	script := "#!/bin/sh\nprintf '%s' '{\"description\": \"Edited\", \"model\": \"m1\", \"env\": {\"TOKEN\": \"s3cret\"}}' > \"$1\"\n"
	if err := os.WriteFile(editor, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", editor)
	if out, _, err = e.run("", "edit", "review"); err != nil || !strings.Contains(out, "Saved user profile review") {
		t.Fatalf("edit: %q %v", out, err)
	}
	if data, _ = os.ReadFile(e.profilePath("review")); !strings.Contains(string(data), `"model": "m1"`) || !strings.Contains(string(data), "s3cret") {
		t.Fatalf("edited file: %s", data)
	}
	bad := filepath.Join(t.TempDir(), "bad.sh")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\nprintf '%s' '{\"model\": 5}' > \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", bad)
	_, errOut, err := e.run("n\n", "edit", "review")
	if err == nil || !strings.Contains(errOut, "not saved") || !strings.Contains(errOut, "model") {
		t.Fatalf("invalid edit: %q %v", errOut, err)
	}
	if data, _ = os.ReadFile(e.profilePath("review")); !strings.Contains(string(data), `"model": "m1"`) {
		t.Fatalf("an invalid edit changed the file: %s", data)
	}
	t.Setenv("VISUAL", "true") // an editor that changes nothing
	if out, _, err = e.run("", "edit", "review"); err != nil || !strings.Contains(out, "No changes") {
		t.Fatalf("edit without changes: %q %v", out, err)
	}

	// show and list.
	if out, _, err = e.run("", "show", "review", "--effective"); err != nil || !strings.Contains(out, "review (user profile)") ||
		!strings.Contains(out, `"model": "m1"`) || !strings.Contains(out, "Settings with this profile active") {
		t.Fatalf("show: %q %v", out, err)
	}
	if out, _, err = e.run("", "show", "--json", "review"); err != nil || !strings.Contains(out, `"scope": "user"`) || strings.Contains(out, `"effective": {`) {
		t.Fatalf("show --json: %q %v", out, err)
	}
	if _, _, err = e.run("", "show", "nope"); !client.IsNotFound(err) {
		t.Fatalf("show of a missing profile: %v", err)
	}
	if out, _, err = e.run("", "list"); err != nil || !strings.Contains(out, "review") || !strings.Contains(out, "Edited") || !strings.Contains(out, "user") {
		t.Fatalf("list: %q %v", out, err)
	}

	if out, _, err = e.run("", "delete", "review"); err != nil || !strings.Contains(out, "Deleted user profile review") {
		t.Fatalf("delete: %q %v", out, err)
	}
	if _, err := os.Stat(e.profilePath("review")); !os.IsNotExist(err) {
		t.Fatal("the profile file is still there")
	}
	if _, _, err = e.run("", "delete", "review"); !client.IsNotFound(err) {
		t.Fatalf("second delete: %v", err)
	}
	if n := e.sessions(); n != 0 {
		t.Fatalf("temporary sessions left behind: %d", n)
	}
	for _, args := range [][]string{{"frobnicate"}, {"show"}, {"list", "extra"}, {"create", "a", "b"}} {
		if _, _, err := e.run("", args...); !errors.Is(err, errUsage) {
			t.Errorf("%q: %v, want the usage", args, err)
		}
	}
	if _, _, err := e.run("", "create", "x", "--scope", "local"); err == nil {
		t.Error("--scope local accepted")
	}
}

func TestProfileCreateFromCurrent(t *testing.T) {
	e := startProfiles(t)
	ctx := context.Background()
	if _, _, err := e.run("", "create", "snap", "--from-current"); err == nil || !strings.Contains(err.Error(), "no session") {
		t.Fatalf("--from-current without a session: %v", err)
	}
	owner := e.d.Client(t)
	sess, err := owner.SessionCreateWith(ctx, client.CreateOptions{Name: "work", WorkspacePath: e.ws,
		Settings: map[string]any{"env": map[string]string{"A": "one"}, "permissions": map[string]any{"deny": []string{"Bash(rm:*)"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.SessionAttach(ctx, sess.ID, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.SessionConfigure(ctx, sess.ID, client.ConfigureOptions{
		Effort: client.String("high"), PermissionMode: client.String("plan")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.run("", "create", "snap", "--from-current", "--description", "Snapshot"); err != nil {
		t.Fatal(err)
	}
	d, err := owner.ProfilesGet(ctx, sess.ID, "snap", "user")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"effortLevel": "high"`, `"defaultMode": "plan"`, `"Bash(rm:*)"`, `"A": "one"`, `"description": "Snapshot"`} {
		if !strings.Contains(d.Text, want) {
			t.Errorf("profile from the session lacks %s:\n%s", want, d.Text)
		}
	}
	if !d.Profile.Valid {
		t.Fatalf("the created profile is invalid: %s", d.Profile.Error)
	}
}
