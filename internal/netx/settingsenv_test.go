package netx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// NET-ENV-01: network variables of settings files' "env" objects become
// the daemon's environment; later files win, other keys are ignored,
// a broken file is a warning.
func TestApplySettingsEnv(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cc := write("cc.json", `{"env":{"HTTPS_PROXY":"http://cc:1","NO_PROXY":"a.example","API_TIMEOUT_MS":600000,"FOO":"x"}}`)
	user := write("user.json", `{"env":{"HTTPS_PROXY":"http://sxh:2"}}`)
	bad := write("bad.json", `{"env":`)
	got := map[string]string{}
	applied, warns := ApplySettingsEnv([]SettingsEnvSource{
		{Path: cc, Label: "claude-user"}, {Path: user, Label: "user"},
		{Path: filepath.Join(dir, "missing.json"), Label: "claude-managed"}, {Path: bad, Label: "managed"},
	}, func(k, v string) error { got[k] = v; return nil })
	if got["HTTPS_PROXY"] != "http://sxh:2" || got["NO_PROXY"] != "a.example" || got["API_TIMEOUT_MS"] != "600000" {
		t.Errorf("env = %v", got)
	}
	if _, ok := got["FOO"]; ok {
		t.Errorf("non-network key applied: %v", got)
	}
	if len(applied) != 3 || applied[1].Name != "HTTPS_PROXY" || applied[1].Source != "user" {
		t.Errorf("applied = %+v", applied)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "bad.json") {
		t.Errorf("warnings = %v", warns)
	}
}
