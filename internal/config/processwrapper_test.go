package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// OWN-040: processWrapper is honoured from managed settings, the
// --settings value and user settings, in that order, and an empty value
// is passed over (Claude Code 2.1.337 processWrapperKeyAbove); project
// and local settings are never read for it.
func TestProcessWrapperPrecedence(t *testing.T) {
	doc := func(v any) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"processWrapper": v})
		return b
	}
	for name, c := range map[string]struct {
		sources []Source
		want    string
	}{
		"none":             {nil, ""},
		"user":             {[]Source{{Label: SourceUser, Doc: doc("/u")}}, "/u"},
		"flag over user":   {[]Source{{Label: SourceUser, Doc: doc("/u")}, {Label: SourceFlag, Doc: doc("/f")}}, "/f"},
		"managed over all": {[]Source{{Label: SourceUser, Doc: doc("/u")}, {Label: SourceFlag, Doc: doc("/f")}, {Label: SourceManaged, Doc: doc("/m")}}, "/m"},
		"drop-in last":     {[]Source{{Label: SourceManaged, Doc: doc("/m")}, {Label: SourceManaged, Doc: doc("/d")}}, "/d"},
		"empty passed":     {[]Source{{Label: SourceUser, Doc: doc("/u")}, {Label: SourceFlag, Doc: doc("")}, {Label: SourceManaged, Doc: doc("")}}, "/u"},
		"not a string":     {[]Source{{Label: SourceUser, Doc: doc("/u")}, {Label: SourceManaged, Doc: doc(7)}}, "/u"},
	} {
		if got := processWrapperOf(c.sources); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The client reads the setting from the files, and the daemon's
// configuration carries it.
func TestProcessWrapperSettingFromFiles(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "user.json")
	managed := filepath.Join(dir, "managed-settings.json")
	flag := filepath.Join(dir, "flag.json")
	write := func(p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(user, `{"processWrapper": "/opt/user-launch"}`)
	t.Setenv(EnvUserFile, user)
	t.Setenv(EnvManagedFile, managed)
	if got := ProcessWrapperSetting(""); got != "/opt/user-launch" {
		t.Fatalf("user file: %q", got)
	}
	write(flag, `{"processWrapper": "/opt/flag-launch --x"}`)
	if got := ProcessWrapperSetting(flag); got != "/opt/flag-launch --x" {
		t.Fatalf("flag file: %q", got)
	}
	if got := ProcessWrapperSetting(`{"processWrapper": "/opt/inline"}`); got != "/opt/inline" {
		t.Fatalf("inline flag: %q", got)
	}
	write(managed, `{"processWrapper": "/opt/corp-launch"}`)
	if got := ProcessWrapperSetting(flag); got != "/opt/corp-launch" {
		t.Fatalf("managed file: %q", got)
	}
	// A broken file sets nothing and is no error for the client.
	write(managed, `{broken`)
	if got := ProcessWrapperSetting(flag); got != "/opt/flag-launch --x" {
		t.Fatalf("broken managed file: %q", got)
	}
	write(managed, `{"processWrapper": "/opt/corp-launch"}`)
	cfg, err := LoadRuntime(flag, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProcessWrapper != "/opt/corp-launch" {
		t.Fatalf("daemon configuration: %q", cfg.ProcessWrapper)
	}
}

// OWN-120: under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG the user
// settings' processWrapper is passed over (Claude Code 2.1.337
// processWrapperKeyFrom: `e==="userSettings"&&gg()`); the managed and
// --settings values stay.
func TestProcessWrapperRestrictPersonal(t *testing.T) {
	doc := func(v string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"processWrapper": v})
		return b
	}
	user := []Source{{Label: SourceUser, Doc: doc("/u")}}
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "1")
	if got := processWrapperOf(user); got != "" {
		t.Errorf("the user's processWrapper under the restriction: %q", got)
	}
	if got := processWrapperOf(append(user, Source{Label: SourceFlag, Doc: doc("/f")})); got != "/f" {
		t.Errorf("--settings under the restriction: %q", got)
	}
	if got := processWrapperOf(append(user, Source{Label: SourceManaged, Doc: doc("/m")})); got != "/m" {
		t.Errorf("managed under the restriction: %q", got)
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "0")
	if got := processWrapperOf(user); got != "/u" {
		t.Errorf("without the restriction: %q", got)
	}
}
