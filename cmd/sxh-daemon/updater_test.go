package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// CONF-158: updater-settings reads autoUpdatesChannel and
// minimumVersion from any settings file and the required versions and
// the mirror from the managed file only; --save-channel writes the
// user's autoUpdatesChannel. OWN-101: DISABLE_AUTOUPDATER of the
// settings' env is passed on, no other variable.
func TestUpdaterSettingsCommand(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "user.json")
	managed := filepath.Join(dir, "managed.json")
	_ = os.WriteFile(user, []byte(`{"minimumVersion":"1.0.0","requiredMinimumVersion":"9.9.9","env":{"DISABLE_AUTOUPDATER":"1","OTHER":"x"}}`), 0o644)
	_ = os.WriteFile(managed, []byte(`{"requiredMaximumVersion":"2.0.0","downloadsMirrorUrl":"https://m.example"}`), 0o644)
	t.Setenv(settings.EnvUserFile, user)
	t.Setenv(settings.EnvManagedFile, managed)
	var out, errb bytes.Buffer
	if code := updaterSettings([]string{"--save-channel", "stable"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var got updaterOutput
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := updaterOutput{AutoUpdatesChannel: "stable", MinimumVersion: "1.0.0", RequiredMaximumVersion: "2.0.0", DownloadsMirrorURL: "https://m.example",
		Env: map[string]string{"DISABLE_AUTOUPDATER": "1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if b, _ := os.ReadFile(user); !strings.Contains(string(b), `"autoUpdatesChannel": "stable"`) && !strings.Contains(string(b), `"autoUpdatesChannel":"stable"`) {
		t.Fatalf("user file: %s", b)
	}
}
