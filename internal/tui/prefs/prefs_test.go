package prefs_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/prefs/prefstest"
)

func newStore(t *testing.T) (*prefs.Store, *prefstest.Daemon) {
	t.Helper()
	root := t.TempDir()
	d := prefstest.New(t, filepath.Join(root, "home", ".sxh"), filepath.Join(root, "proj"))
	return &prefs.Store{Link: d, SessionID: d.SessionID, Home: d.Layout()}, d
}

// TestEachPlaceWritesItsFile (CONF-120, CONF-121, CONF-122): a preference
// of the user settings goes to ~/.sxh/settings.json through
// settings.update, one of the local settings to .sxh/settings.local.json,
// one of the global state file to ~/.sxh.json, each under Claude Code's
// key.
func TestEachPlaceWritesItsFile(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	for _, c := range []prefs.Change{
		{Pref: prefs.Verbose, Value: true},
		{Pref: prefs.EditorMode, Value: "vim"},
		{Pref: prefs.NotifChannel, Value: "iterm2"},
		{Pref: prefs.AutoCompact, Value: false},
		{Pref: prefs.SpinnerTips, Value: false},
		{Pref: prefs.Theme, Value: "auto"},
		{Pref: prefs.DefaultMode, Value: "plan"},
		{Pref: prefs.WorktreeBaseRef, Value: "head"},
		{Pref: prefs.OutputStyle, Value: "Explanatory"},
		{Pref: prefs.DefaultView, Value: "chat"},
		{Pref: prefs.RespectGitignore, Value: false},
		{Pref: prefs.CopyOnSelect, Value: false},
		{Pref: prefs.CopyFullResponse, Value: true},
		{Pref: prefs.Motion, Value: "off"},
		{Pref: prefs.Mouse, Value: false},
	} {
		if _, err := s.Set(ctx, c.Pref, c.Value); err != nil {
			t.Fatalf("%s: %v", c.Pref.Name(), err)
		}
	}
	user := prefstest.ReadJSON(t, d.UserFile())
	wantUser := map[string]any{
		"verbose": true, "editorMode": "vim", "preferredNotifChannel": "iterm2", "autoCompactEnabled": false,
		"spinnerTipsEnabled": false, "theme": "auto",
		"permissions": map[string]any{"defaultMode": "plan"},
		"worktree":    map[string]any{"baseRef": "head"},
		"sxhTui":      map[string]any{"motion": "off", "mouse": false},
	}
	if !reflect.DeepEqual(user, wantUser) {
		t.Fatalf("user settings\n got %v\nwant %v", user, wantUser)
	}
	local := prefstest.ReadJSON(t, d.LocalFile())
	if !reflect.DeepEqual(local, map[string]any{"outputStyle": "Explanatory", "defaultView": "chat"}) {
		t.Fatalf("local settings %v", local)
	}
	global := prefstest.ReadJSON(t, d.GlobalFile())
	if !reflect.DeepEqual(global, map[string]any{"numStartups": float64(0), "respectGitignore": false, "copyOnSelect": false, "copyFullResponse": true}) {
		t.Fatalf("global state %v", global)
	}
	// Every settings write was a settings.update of the right scope.
	for _, u := range d.Updates {
		want := "user"
		if u.Key == "outputStyle" || u.Key == "defaultView" {
			want = "local"
		}
		if u.Scope != want {
			t.Fatalf("%s written to scope %s", u.Key, u.Scope)
		}
	}

	// Reading back: the snapshot has every value, with its source.
	v, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Bool(prefs.Verbose, false) || v.String(prefs.EditorMode) != "vim" || v.String(prefs.DefaultMode) != "plan" ||
		v.String(prefs.WorktreeBaseRef) != "head" || v.String(prefs.Motion) != "off" || v.Bool(prefs.Mouse, true) ||
		v.String(prefs.OutputStyle) != "Explanatory" || v.Bool(prefs.RespectGitignore, true) || !v.Bool(prefs.CopyFullResponse, false) {
		t.Fatalf("snapshot does not read back what was written")
	}
	if v.Source(prefs.Verbose) != "user" || v.Source(prefs.OutputStyle) != "local" || v.Source(prefs.CopyOnSelect) != "global" || v.Source(prefs.Motion) != "user" {
		t.Fatalf("sources: %s %s %s %s", v.Source(prefs.Verbose), v.Source(prefs.OutputStyle), v.Source(prefs.CopyOnSelect), v.Source(prefs.Motion))
	}
	if v.IsSet(prefs.IdleCompaction) || !v.Bool(prefs.IdleCompaction, true) {
		t.Fatal("an unset preference must give its default")
	}

	// Removing: the key leaves the file; an emptied object leaves too.
	for _, p := range []prefs.Pref{prefs.Verbose, prefs.Motion, prefs.Mouse, prefs.WorktreeBaseRef, prefs.CopyOnSelect, prefs.DefaultView} {
		if _, err := s.Set(ctx, p, nil); err != nil {
			t.Fatalf("unset %s: %v", p.Name(), err)
		}
	}
	user = prefstest.ReadJSON(t, d.UserFile())
	for _, k := range []string{"verbose", "sxhTui", "worktree"} {
		if _, ok := user[k]; ok {
			t.Fatalf("%s still in the user settings: %v", k, user)
		}
	}
	if g := prefstest.ReadJSON(t, d.GlobalFile()); g["copyOnSelect"] != nil || g["respectGitignore"] != false {
		t.Fatalf("global after unset: %v", g)
	}
	if l := prefstest.ReadJSON(t, d.LocalFile()); l["defaultView"] != nil || l["outputStyle"] != "Explanatory" {
		t.Fatalf("local after unset: %v", l)
	}
}

// TestModelSettingsMember (CONF-131): the effort of a model is one member
// of modelSettings, written as the whole object and keeping the other
// models and the members sxh does not know; model ids may contain dots.
func TestModelSettingsMember(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	if err := os.WriteFile(d.UserFile(), []byte(`{"modelSettings":{"other-model":{"effortLevel":"low","future":1}},"keep":"me"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(ctx, prefs.ModelEffort("gpt-6.1-luna"), "high"); err != nil {
		t.Fatal(err)
	}
	if len(d.Updates) != 1 || d.Updates[0].Key != "modelSettings" || d.Updates[0].Op != "set" {
		t.Fatalf("updates %+v", d.Updates)
	}
	var sent map[string]map[string]any
	if err := json.Unmarshal(d.Updates[0].Value, &sent); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{"other-model": {"effortLevel": "low", "future": float64(1)}, "gpt-6.1-luna": {"effortLevel": "high"}}
	if !reflect.DeepEqual(sent, want) {
		t.Fatalf("sent %v", sent)
	}
	user := prefstest.ReadJSON(t, d.UserFile())
	if user["keep"] != "me" {
		t.Fatalf("an unknown key was lost: %v", user)
	}
	v, _ := s.Load(ctx)
	if v.String(prefs.ModelEffort("gpt-6.1-luna")) != "high" || v.String(prefs.ModelEffort("other-model")) != "low" {
		t.Fatal("effort does not read back")
	}
	// Removing the last member of a model removes the model.
	if _, err := s.Set(ctx, prefs.ModelEffort("gpt-6.1-luna"), nil); err != nil {
		t.Fatal(err)
	}
	ms := prefstest.ReadJSON(t, d.UserFile())["modelSettings"].(map[string]any)
	if _, ok := ms["gpt-6.1-luna"]; ok || len(ms) != 1 {
		t.Fatalf("modelSettings %v", ms)
	}
}

// TestMergedValueWins (CONF-123): a preference is read as the daemon
// merged it, so the project's value overrides the user's; a member of the
// sxh object is taken from the highest scope that sets it.
func TestMergedValueWins(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(d.UserFile(), `{"verbose":false,"sxhTui":{"motion":"reduced","mouse":false}}`)
	write(filepath.Join(d.Workspace, ".sxh", "settings.json"), `{"verbose":true,"sxhTui":{"motion":"off"}}`)
	v, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Bool(prefs.Verbose, false) || v.Source(prefs.Verbose) != "project" {
		t.Fatalf("verbose %v from %s", v.Bool(prefs.Verbose, false), v.Source(prefs.Verbose))
	}
	if v.String(prefs.Motion) != "off" || v.Source(prefs.Motion) != "project" || v.Bool(prefs.Mouse, true) || v.Source(prefs.Mouse) != "user" {
		t.Fatalf("motion %s (%s), mouse %v (%s)", v.String(prefs.Motion), v.Source(prefs.Motion), v.Bool(prefs.Mouse, true), v.Source(prefs.Mouse))
	}
	if raw, ok := v.In(prefs.Verbose, "user"); !ok || string(raw) != "false" {
		t.Fatalf("user scope value %s %v", raw, ok)
	}
}

// TestFailures (CONF-124): an invalid value, an unknown key and a missing
// store are errors, and nothing is written.
func TestFailures(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	if _, err := s.Set(ctx, prefs.EditorMode, "emacs"); err == nil {
		t.Fatal("an invalid enum value was accepted")
	}
	if _, err := s.Set(ctx, prefs.TUI("noSuchKey"), true); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("unknown member: %v", err)
	}
	if _, err := s.Set(ctx, prefs.U("noSuchSetting"), true); !errors.Is(err, prefs.ErrUnknownKey) {
		t.Fatalf("unknown key: %v", err)
	}
	if _, err := os.Stat(d.UserFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused write created the file")
	}
	var none *prefs.Store
	if _, err := none.Set(ctx, prefs.Verbose, true); !errors.Is(err, prefs.ErrNoStore) {
		t.Fatalf("nil store: %v", err)
	}
	noSession := &prefs.Store{Link: d}
	if _, err := noSession.Set(ctx, prefs.Verbose, true); !errors.Is(err, prefs.ErrNoStore) {
		t.Fatalf("no session: %v", err)
	}
	// Without a daemon the global preferences still work.
	offline := &prefs.Store{Home: d.Layout()}
	v, err := offline.Set(ctx, prefs.CopyOnSelect, false)
	if err != nil || v.Bool(prefs.CopyOnSelect, true) {
		t.Fatalf("offline global: %v", err)
	}
}

// TestOptimisticOverride: With shows a value before its write finished;
// Carry keeps it across a snapshot that does not have it yet.
func TestOptimisticOverride(t *testing.T) {
	var v *prefs.Values
	v2 := v.With(prefs.Verbose, true).With(prefs.CopyOnSelect, false)
	if !v2.Bool(prefs.Verbose, false) || v2.Bool(prefs.CopyOnSelect, true) {
		t.Fatal("override not visible")
	}
	fresh := (&prefs.Values{}).Carry(v2, []prefs.Pref{prefs.Verbose})
	if !fresh.Bool(prefs.Verbose, false) || !fresh.Bool(prefs.CopyOnSelect, true) {
		t.Fatal("Carry must keep only the pending override")
	}
	if v3 := v2.With(prefs.Verbose, nil); v3.IsSet(prefs.Verbose) {
		t.Fatal("a removed override still reads as set")
	}
}
