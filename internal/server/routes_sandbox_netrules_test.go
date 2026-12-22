package server_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// sandbox.network.deny (Claude Code 2.1.354, live: docs/cc-parity/captures/
// cc-2.1.354/sandbox-network) refuses its domains whichever file it is in,
// also written without its list; a project's allow opens nothing.
func TestSandboxNetworkDenyFromEveryFile(t *testing.T) {
	b := startClosed(t, `{"sandbox": {"network": {"allowedDomains": ["a.test", "b.test"], "deny": [{"domain": "a.test"}]}}}`)
	putFile(b.t, filepath.Join(b.ws, ".sxh", "settings.json"),
		`{"sandbox": {"excludedCommands": ["markn"], "network": {"deny": "b.test", "allow": ["c.test"]}}}`)
	var st *client.SandboxStatus
	waitUntil(t, 30*time.Second, "the project's settings", func() bool {
		var err error
		st, err = b.c.SandboxStatus(context.Background(), b.sid)
		return err == nil && strings.Contains(strings.Join(st.ExcludedCommands, " "), "markn")
	})
	for _, h := range []string{"a.test", "b.test"} {
		if !slices.Contains(st.Network.DeniedDomains, h) {
			t.Errorf("%s is not denied: %v", h, st.Network.DeniedDomains)
		}
	}
	if slices.Contains(st.Network.AllowedDomains, "c.test") {
		t.Errorf("a project's allow opens c.test: %v", st.Network.AllowedDomains)
	}
}
