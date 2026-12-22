package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// D354-21: MEMORY.md over a load limit is named under the header at the
// start and in /status, with Claude Code 2.1.354's words.
func TestMemoryIndexOverItsLimit(t *testing.T) {
	for over, limit := range map[string]string{"lines": "200 lines", "size": "its size limit"} {
		f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
			l.Respond("memory.list", map[string]any{"entries": []any{}, "index_over": map[string]string{"project": over}})
		}, "memory", "memory_index_over")
		f.m.o.Header = transcript.Header{Version: "v1"}
		f.run(f.m.memoryOverAtStart(), 0)
		f.m.syncHeader()
		if got := f.m.o.Header.MemoryOver; got != limit {
			t.Fatalf("%s: header %q, want %q", over, got, limit)
		}
		f.command("/status")
		f.mustContain("⚠ Auto-memory’s MEMORY.md is over "+limit+", so the end won’t load", "    Ask Claude to move detail to topic files")
	}
	// Not over, and a daemon that does not say.
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("memory.list", map[string]any{"entries": []any{}})
	}, "memory")
	f.command("/status")
	f.lacks("Auto-memory")
}
