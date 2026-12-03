package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// REND-07: an expanded call whose result is an excerpt asks for its full
// output once; the view shows the fetch's progress, the fetched text in
// place of the excerpt, and where the client cut it.
func TestFullOutputStates(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "execute_shell", map[string]any{"command": "seq 1 40"})
	f.toolStarted("T1", "c1", "execute_shell")
	f.resultWith("T1", "c1", "1\n2\n[truncated]", false, map[string]any{"truncated": true, "full_size": 111, "artifact": map[string]any{"id": "art_1"}})
	f.toolEnded("T1", "c1", "execute_shell", false)
	view := func(detailed bool) string {
		o := opts()
		o.Detailed = detailed
		m.Bottom()
		return strings.Join(strip(m.View(f.s, 80, 40, o)), "\n")
	}
	view(false)
	if rq := m.WantFullOutputs(f.s); len(rq) != 0 {
		t.Fatalf("collapsed view asks for %v", rq)
	}
	view(true)
	rq := m.WantFullOutputs(f.s)
	if len(rq) != 1 || rq[0].CallID != "c1" || rq[0].ArtifactID != "art_1" || rq[0].Size != 111 {
		t.Fatalf("requests %+v", rq)
	}
	m.Sync(f.s, f.s.SetToolFull("c1", state.FullLoading, "", "", false))
	if v := view(true); !strings.Contains(v, "[truncated]") || !strings.Contains(v, "Loading the full output…") {
		t.Fatalf("loading:\n%s", v)
	}
	if rq := m.WantFullOutputs(f.s); len(rq) != 0 {
		t.Fatalf("asked again while loading: %v", rq)
	}
	m.Sync(f.s, f.s.SetToolFull("c1", state.FullLoaded, "alpha\nbeta\ngamma\n", "", true))
	v := view(true)
	if strings.Contains(v, "[truncated]") || !strings.Contains(v, "gamma") || !strings.Contains(v, "… output cut at 17 B") {
		t.Fatalf("loaded and cut:\n%s", v)
	}
	if v := view(false); strings.Contains(v, "gamma") {
		t.Fatalf("the collapsed view keeps the excerpt:\n%s", v)
	}
}
