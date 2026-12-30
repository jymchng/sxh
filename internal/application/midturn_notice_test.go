package application

import (
	"testing"

	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/procs"
)

// The end of an MCP call moved to the background reads as an automated
// event, as the other background work's does (Claude Code 2.1.358, live,
// parity run oddend/mcp). Another message of the system does not.
func TestMCPTaskEndIsATaskNotice(t *testing.T) {
	for name, c := range map[string]struct {
		meta map[string]string
		want bool
	}{
		"an MCP task":       {map[string]string{turn.MetaSource: SourceSystem, MetaTrigger: TriggerMCPTask}, true},
		"a process":         {map[string]string{turn.MetaSource: SourceSystem, procs.MetaKind: procs.KindProcessExit}, true},
		"another message":   {map[string]string{turn.MetaSource: SourceSystem}, false},
		"the user's prompt": {map[string]string{turn.MetaSource: SourceUser, MetaTrigger: TriggerMCPTask}, false},
	} {
		if got := isTaskNotice(&turn.Turn{Metadata: c.meta}); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
