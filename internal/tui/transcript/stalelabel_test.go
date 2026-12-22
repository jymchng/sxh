package transcript

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// The rows of a cancelled or interrupted turn read the other items of
// the turn: its "∷ Interrupted" row shows only when no call showed the
// interruption (turnShowedInterrupt), and a denial stops the turn (the
// call reads "Interrupted", not "Not run · rejected") only when the
// model did not go on after the call (lastStepOfTurn). Their cached
// renders must follow those items in any order of events, as a fresh
// render (a resume, a redraw) does: Claude Code draws these rows from
// the recorded messages alone, so it never shows a label that a redraw
// would change (docs/cc-parity/knowledge/14-tui.md, 2.1.346).

// freshDiff compares every cached block render of m with a fresh render.
func freshDiff(m *Model) string {
	for i := range m.blocks {
		b := &m.blocks[i]
		if b.kind == blockStream {
			continue
		}
		got := strings.Join(m.renderCached(b, m.key(b)), "\n")
		if want := strings.Join(m.rendered(b), "\n"); got != want {
			return fmt.Sprintf("block %s renders from its cache\n%s\na fresh render draws\n%s", b.key, got, want)
		}
	}
	return ""
}

func checkFresh(t *testing.T, m *Model, f *fx, o Options, what string) {
	t.Helper()
	m.View(f.s, 120, 40, o)
	if d := freshDiff(m); d != "" {
		t.Fatalf("after %s: %s", what, d)
	}
}

// TestStoppedTurnRowsFollowLateEvents: a denial, a result or an item
// that comes after the turn ended, and a rewind that takes the turn's
// calls away.
func TestStoppedTurnRowsFollowLateEvents(t *testing.T) {
	args := map[string]any{"file_path": "a.go", "old_string": "a", "new_string": "b", "command": "touch a.go"}
	type late struct {
		name string
		do   func(f *fx)
	}
	lates := []late{
		{"denied", func(f *fx) { f.permission("permission.denied", "a1", "T1", "", "c1", "") }},
		{"denied by Esc", func(f *fx) { f.permission("permission.denied", "a1", "T1", "", "c1", "cancelled by user") }},
		{"denied with a comment", func(f *fx) { f.permission("permission.denied", "a1", "T1", "", "c1", "no") }},
		{"error result", func(f *fx) { f.result("T1", "c1", "boom", true) }},
		{"cancelled result", func(f *fx) { f.result("T1", "c1", "context canceled", true) }},
		{"result", func(f *fx) { f.result("T1", "c1", "ok", false) }},
	}
	for _, c := range [][2]string{{state.TurnCancelled, "Edit"}, {state.TurnInterrupted, "Edit"}, {state.TurnCancelled, "Bash"}, {state.TurnInterrupted, "Bash"}} {
		status, tool := c[0], c[1]
		for _, l := range lates {
			for _, perm := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/%s/prompt=%v", tool, status, l.name, perm), func(t *testing.T) {
					m := New()
					f := newFx(t).withModel(m)
					f.equiv = newEquiv()
					o := opts()
					f.startTurn("T1", "edit it")
					f.call("T1", "c1", tool, args)
					if perm {
						f.permission("permission.requested", "a1", "T1", tool, "c1", "")
					} else {
						f.toolStarted("T1", "c1", tool)
					}
					checkFresh(t, m, f, o, "the call")
					f.finish("T1", status, "")
					checkFresh(t, m, f, o, "the turn's end")
					l.do(f)
					checkFresh(t, m, f, o, l.name+" after the turn's end")
					// The model's text after the call, later still: the
					// denial no longer stopped the turn.
					f.assistant("T1", "I stopped.")
					checkFresh(t, m, f, o, "a late answer")
				})
			}
		}
	}
}

// TestStoppedTurnRowAfterRewind: a rewind takes away the call that
// showed the interruption and leaves the turn with a local notice; the
// turn's own Interrupted row shows (found by the randomized guard, seed
// 60, once it compared cached renders with fresh ones).
func TestStoppedTurnRowAfterRewind(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.equiv = newEquiv()
	o := opts()
	f.startTurn("T1", "first")
	f.assistant("T1", "Done.")
	f.finish("T1", state.TurnCompleted, "")
	boundary := f.s.Items()[len(f.s.Items())-1].Seq
	f.startTurn("T2", "edit it")
	f.call("T2", "c1", "Bash", map[string]any{"command": "ls"})
	f.sync(f.s.PutLocalItem(&state.Item{ID: "local-1", Type: state.ItemSystem, TurnID: "T2",
		Content: mustJSON(t, map[string]any{"text": "a notice"}), CreatedAt: f.at}))
	f.finish("T2", state.TurnInterrupted, "")
	checkFresh(t, m, f, o, "the turn's end")
	f.durable("session.rewound", map[string]any{"mode": "conversation", "boundary_seq": boundary})
	checkFresh(t, m, f, o, "the rewind")
}

// TestStoppedTurnRowsRandomOrders drives short random sequences where
// results and denials reach calls of any turn, ended or not.
func TestStoppedTurnRowsRandomOrders(t *testing.T) {
	for seed := int64(1); seed <= 40; seed++ {
		r := rand.New(rand.NewSource(seed))
		m := New()
		f := newFx(t).withModel(m)
		o := opts()
		m.View(f.s, 120, 40, o)
		var log []string
		calls, turn, ap := 0, 0, 0
		active := ""
		var all [][2]string // turn, call
		for step := 0; step < 40; step++ {
			what := ""
			switch k := r.Intn(12); {
			case active == "" && k < 3:
				turn++
				active = fmt.Sprintf("T%d", turn)
				f.startTurn(active, "p")
				what = "start " + active
			case active != "" && k < 3:
				calls++
				id := fmt.Sprintf("c%d", calls)
				name := []string{"Read", "Edit", "Bash", "Grep"}[r.Intn(4)]
				f.call(active, id, name, map[string]any{"file_path": "a.go", "path": "a.go", "command": "ls", "pattern": "x", "old_string": "a", "new_string": "b"})
				if r.Intn(2) == 0 {
					f.toolStarted(active, id, name)
				}
				all = append(all, [2]string{active, id})
				what = "call " + id + " " + name
			case active != "" && k < 4:
				f.assistant(active, "text")
				what = "assistant"
			case active != "" && k < 6:
				f.finish(active, []string{state.TurnCompleted, state.TurnCancelled, state.TurnInterrupted}[r.Intn(3)], "")
				what = "finish " + active
				active = ""
			case k < 9 && len(all) > 0:
				x := all[r.Intn(len(all))]
				out := []string{"boom", "context canceled", "ok"}[r.Intn(3)]
				f.result(x[0], x[1], out, out != "ok")
				what = "result " + x[1] + " " + out
			case len(all) > 0:
				x := all[r.Intn(len(all))]
				ap++
				id := fmt.Sprintf("a%d", ap)
				f.permission("permission.requested", id, x[0], "Bash", x[1], "")
				what = "ask " + x[1]
				if r.Intn(4) > 0 {
					note := []string{"", "no", "cancelled by user"}[r.Intn(3)]
					f.permission("permission.denied", id, x[0], "Bash", x[1], note)
					what = "deny " + x[1] + " " + note
				}
			}
			if what == "" {
				continue
			}
			log = append(log, what)
			m.View(f.s, 120, 40, o)
			if d := freshDiff(m); d != "" {
				t.Fatalf("seed %d: %s\n%s", seed, strings.Join(log, "\n"), d)
			}
		}
	}
}
