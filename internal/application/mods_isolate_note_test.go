package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// $.agent.limits with no configuration loaded answers the default spawn
// bound (64 from Claude Code 2.1.353), not the old 20.
func TestModsAgentLimitsDefault(t *testing.T) {
	if n, _, _ := (&Services{}).ModsAgentLimits(context.Background(), ""); n != config.DefaultAgentsMaxParallel {
		t.Fatalf("concurrent = %d, want %d", n, config.DefaultAgentsMaxParallel)
	}
}
