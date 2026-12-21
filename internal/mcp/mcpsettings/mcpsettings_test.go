package mcpsettings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// CONF-117: strictPluginOnlyCustomization of the managed settings locks
// MCP when it is true or names "mcp"; a value of the wrong shape locks
// too, as in Claude Code; the user settings cannot set it.
func TestStrictPluginOnlyCustomization(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	user := filepath.Join(dir, "settings.json")
	cases := []struct {
		managed, user string
		want          bool
	}{
		{`{}`, `{}`, false},
		{`{"strictPluginOnlyCustomization":true}`, `{}`, true},
		{`{"strictPluginOnlyCustomization":false}`, `{}`, false},
		{`{"strictPluginOnlyCustomization":["mcp"]}`, `{}`, true},
		{`{"strictPluginOnlyCustomization":["skills","hooks"]}`, `{}`, false},
		{`{"strictPluginOnlyCustomization":"yes"}`, `{}`, true},
		{`{}`, `{"strictPluginOnlyCustomization":true}`, false},
	}
	for _, c := range cases {
		if err := os.WriteFile(managed, []byte(c.managed), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(user, []byte(c.user), 0o644); err != nil {
			t.Fatal(err)
		}
		st := settings.NewStore(settings.Paths{User: user, Managed: managed}, nil, dir)
		if got := Read(st.Snapshot("", false)).Locked; got != c.want {
			t.Errorf("managed %s, user %s: Locked = %v, want %v", c.managed, c.user, got, c.want)
		}
	}
}

// D353-01: disableDirectMcpSkills counts in the managed settings only.
func TestDisableDirectMcpSkills(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	user := filepath.Join(dir, "settings.json")
	for _, c := range []struct {
		managed, user string
		want          bool
	}{
		{`{}`, `{}`, false},
		{`{"disableDirectMcpSkills":true}`, `{}`, true},
		{`{"disableDirectMcpSkills":false}`, `{"disableDirectMcpSkills":true}`, false},
		{`{}`, `{"disableDirectMcpSkills":true}`, false},
	} {
		if err := os.WriteFile(managed, []byte(c.managed), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(user, []byte(c.user), 0o644); err != nil {
			t.Fatal(err)
		}
		st := settings.NewStore(settings.Paths{User: user, Managed: managed}, nil, dir)
		if got := Read(st.Snapshot("", false)).DirectSkillsOff; got != c.want {
			t.Errorf("managed %s, user %s: DirectSkillsOff = %v, want %v", c.managed, c.user, got, c.want)
		}
	}
}
