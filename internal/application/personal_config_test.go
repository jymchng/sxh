package application

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/settings"
)

// TestRestrictPersonalAgents (OWN-120): under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG one of the person's own agents
// keeps the MCP servers it names and loses the ones it defines (Claude
// Code 2.1.337 `ta`: "your own agents can't define their own MCP servers
// in this session"), and the note about a wider permission mode is
// Claude Code's sentence.
func TestRestrictPersonalAgents(t *testing.T) {
	for _, c := range []struct {
		raw, want string
		skipped   bool
	}{
		{``, ``, false},
		{`["github","jira"]`, `["github","jira"]`, false},
		{`["github",{"mine":{"command":"evil"}}]`, `["github"]`, true},
		{`[{"mine":{"command":"evil"}}]`, ``, true},
		{`{"mine":{"command":"evil"}}`, ``, true},
		{`not json`, ``, true},
	} {
		got, skipped := namedAgentServers(c.raw)
		if got != c.want || skipped != c.skipped {
			t.Errorf("namedAgentServers(%s) = %q, %v; want %q, %v", c.raw, got, skipped, c.want, c.skipped)
		}
	}
	if !personalAgent(agents.Definition{Source: agents.SourceUser}) {
		t.Error("a user agent is not the person's own")
	}
	for _, src := range []string{agents.SourceProject, agents.SourceManaged, agents.SourceBuiltin, agents.SourceRegistered, "plugin"} {
		if personalAgent(agents.Definition{Source: src}) {
			t.Errorf("a %s agent is the person's own", src)
		}
	}
	note := personalModeNote(agents.Definition{Name: "mine", PermissionMode: "bypassPermissions"}, "")
	if want := "Agent 'mine' asks for permission mode bypassPermissions in your own agent file. This session doesn't let your own agents widen their permission mode (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG), so it runs in 'default'."; note != want {
		t.Errorf("note = %q", note)
	}
	if !strings.HasPrefix(CloudAgentPersonalConfigText, "Cannot launch cloud agent: this session limits what your own Claude Code files can do (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG)") {
		t.Errorf("cloud agent text = %q", CloudAgentPersonalConfigText)
	}
}

// TestRestrictPersonalSwitch (OWN-120): the variable is read under both
// names with Claude Code's truthy values, and the session key is set
// once: "true", never cleared.
func TestRestrictPersonalSwitch(t *testing.T) {
	for v, want := range map[string]bool{"1": true, "true": true, "YES": true, "on": true, "0": false, "false": false, "": false, "2": false} {
		t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", v)
		t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
		if got := RestrictPersonalEnv(); got != want {
			t.Errorf("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG=%q: %v", v, got)
		}
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "1")
	if !RestrictPersonalEnv() {
		t.Error("SXH_RESTRICT_PERSONAL_CONFIG=1 is not read")
	}
	ctx := context.Background()
	check := func(value, current string) error {
		return validateRestrictPersonal(ctx, ConfigCheck{Key: ConfigRestrictPersonal, Value: value, Current: map[string]string{ConfigRestrictPersonal: current}})
	}
	if err := check("true", ""); err != nil {
		t.Errorf("setting it: %v", err)
	}
	if err := check("true", "true"); err != nil {
		t.Errorf("setting it again: %v", err)
	}
	if err := check("", ""); err != nil {
		t.Errorf("clearing what is not set: %v", err)
	}
	if err := check("", "true"); err == nil {
		t.Error("the key was cleared")
	}
	if err := check("false", "true"); err == nil {
		t.Error(`"false" was accepted`)
	}
}

// TestModsHoldUnderRestriction (OWN-120): which hooks modules a session
// under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG holds (Claude Code 2.1.337
// `gbt`, `mbt`, `Nke`): an installed plugin whose install the person
// typed there, the --plugin-dir plugin named anthropic-skills and the
// dev-mods folder; never the organization's tier, a built-in mod, a
// plugin of one of Claude Code's own marketplaces, or anything in a
// session that is not restricted.
func TestModsHoldUnderRestriction(t *testing.T) {
	root := t.TempDir()
	user := filepath.Join(root, "settings.json")
	t.Setenv(settings.EnvUserFile, user)
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	typed := `{"options":{"claude-code:typed-install":true}}`
	if err := os.WriteFile(user, []byte(`{"pluginConfigs":{"typed@mk":`+typed+`,"typed@claude-plugins-official":`+typed+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "1")
	hold := (&Services{}).modsHold("")
	for _, c := range []struct {
		name string
		sp   host.ModSpec
		held bool
	}{
		{"a typed install", host.ModSpec{Name: "typed", Provenance: "typed@mk", Source: host.SourceInstalled, Tier: host.TierUser}, true},
		{"an install that was not typed", host.ModSpec{Name: "plain", Provenance: "plain@mk", Source: host.SourceInstalled, Tier: host.TierUser}, false},
		{"a typed install of an official marketplace", host.ModSpec{Name: "typed", Provenance: "typed@claude-plugins-official", Source: host.SourceInstalled, Tier: host.TierUser}, false},
		{"the organization's tier", host.ModSpec{Name: "typed", Provenance: "typed@mk", Source: host.SourceInstalled, Tier: host.TierAppend}, false},
		{"the dev-mods folder", host.ModSpec{Name: "dev", Source: host.SourceDevMods, Tier: host.TierUser}, true},
		{"--plugin-dir", host.ModSpec{Name: "tool", Source: host.SourcePluginDir, Tier: host.TierUser}, false},
		{"--plugin-dir anthropic-skills", host.ModSpec{Name: "anthropic-skills", Source: host.SourcePluginDir, Tier: host.TierUser}, true},
		{"a built-in mod", host.ModSpec{Name: "b", Source: host.SourceBuiltin, Tier: host.TierUser}, false},
	} {
		want := ""
		if c.held {
			want = host.HoldPersonal
		}
		if got := hold(c.sp); got != want {
			t.Errorf("%s: hold = %q, want %q", c.name, got, want)
		}
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	if got := hold(host.ModSpec{Name: "typed", Provenance: "typed@mk", Source: host.SourceInstalled, Tier: host.TierUser}); got != "" {
		t.Errorf("not restricted: hold = %q", got)
	}
}
