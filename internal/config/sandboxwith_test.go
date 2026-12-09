package config

import (
	"strings"
	"testing"
)

// SandboxWith: the merged settings' sandbox object over the daemon's: a
// scalar there wins, lists add up.
func TestSandboxWith(t *testing.T) {
	base := Sandbox{ExcludedCommands: []string{"git *"}, AutoAllow: true}
	got, err := SandboxWith(base, []byte(`{"enabled":true,"autoAllowBashIfSandboxed":false,"allowUnsandboxedCommands":false,"excludedCommands":["docker *","git *"],"network":{"allowedDomains":["github.com"]},"filesystem":{"allowWrite":["~/x"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.AutoAllow || got.AllowsUnsandboxed() || strings.Join(got.ExcludedCommands, ",") != "git *,docker *" ||
		strings.Join(got.Network.AllowedDomains, ",") != "github.com" || strings.Join(got.Filesystem.AllowWrite, ",") != "~/x" {
		t.Fatalf("got %+v", got)
	}
	if len(base.ExcludedCommands) != 1 || !base.AutoAllow {
		t.Fatalf("base changed: %+v", base)
	}
}
