package application

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/permissions"
)

// TestCommandHosts: a Bash call's allowed_domains count in auto mode
// only (Claude Code 2.1.351's parameter: "Auto mode only: … in any other
// mode it is ignored"; live, the default mode refuses the host), and
// never where the allow list is closed.
func TestCommandHosts(t *testing.T) {
	hosts := []string{" registry.npmjs.org ", "*", "", "*.pythonhosted.org:443", strings.Repeat("a", 261)}
	want := []string{"registry.npmjs.org", "*.pythonhosted.org:443"}
	if got := commandHostsFor(permissions.ModeAuto, hosts, config.Sandbox{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("auto mode: %q", got)
	}
	for _, mode := range []permissions.Mode{permissions.ModeDefault, permissions.ModeAcceptEdits, permissions.ModeBypass, permissions.ModeDontAsk, permissions.ModePlan} {
		if got := commandHostsFor(mode, hosts, config.Sandbox{}); got != nil {
			t.Fatalf("%s: %q", mode, got)
		}
	}
	strict := config.Sandbox{}
	strict.Network.StrictAllowlist = true
	if got := commandHostsFor(permissions.ModeAuto, hosts, strict); got != nil {
		t.Fatalf("strict allow list: %q", got)
	}
	managed := config.Sandbox{}
	managed.Network.AllowManagedDomainsOnly = true
	if got := commandHostsFor(permissions.ModeAuto, hosts, managed); got != nil {
		t.Fatalf("managed domains only: %q", got)
	}
	var many []string
	for i := 0; i < 150; i++ {
		many = append(many, "h"+strings.Repeat("x", i%5)+".example")
	}
	if got := commandHostsFor(permissions.ModeAuto, many, config.Sandbox{}); len(got) != 100 {
		t.Fatalf("%d hosts kept", len(got))
	}
}

// TestSandboxPromptOf: the section's inputs follow the settings.
func TestSandboxPromptOf(t *testing.T) {
	cfg := config.Sandbox{Enabled: true}
	cfg.Network.DeniedDomains = []string{"bad.example"}
	cfg.IgnoreViolations = map[string][]string{"*": {"/x"}}
	l := sandboxLists{readDeny: []string{"/a"}, readAllow: []string{"/a/b"}, writeAllow: []string{".", "$TMPDIR"}, writeDeny: []string{"/c"}}
	p := sandboxPromptOf(cfg, l)
	if !p.AllowEscape || !p.PerCommandHosts || len(p.Credentials) == 0 || p.Credentials[0] != "SSH" || p.Credentials[len(p.Credentials)-1] != "sxh sign-in tokens" {
		t.Fatalf("defaults: %+v", p)
	}
	if !reflect.DeepEqual(p.DeniedHosts, []string{"bad.example"}) || !reflect.DeepEqual(p.ReadDeny, l.readDeny) || !reflect.DeepEqual(p.WriteAllow, l.writeAllow) || p.IgnoredViolations["*"][0] != "/x" {
		t.Fatalf("lists: %+v", p)
	}
	no := false
	cfg.AllowUnsandboxedCommands = &no
	cfg.Network.StrictAllowlist = true
	cfg.Credentials.Preset = "none"
	cfg.Filesystem.Disabled = true
	p = sandboxPromptOf(cfg, l)
	if p.AllowEscape || p.PerCommandHosts || p.Credentials != nil || !p.FSDisabled {
		t.Fatalf("closed settings: %+v", p)
	}
	if got := uniqueStrings([]string{"a", "b", "a"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("uniqueStrings: %q", got)
	}
}
