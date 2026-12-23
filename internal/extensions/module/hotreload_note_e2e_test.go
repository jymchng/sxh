package extmodule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A typed /plugin-authoring under -p, where nobody can be asked about
// hot-reloading, tells the model so in its first request, once (Claude
// Code 2.1.354, live, xslash_plugin-authoring).
func TestTypedPluginAuthoringHotReloadNote(t *testing.T) {
	t.Parallel()
	const note = "Mod hot-reloading is off in this session (nobody could be asked)"
	e := fullEnv(t, nil, nil)
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "main", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}}})
	for _, headless := range []bool{true, false} {
		sid := e.session(e.c, "admin")
		if headless {
			sid = e.headless(e.c, "admin")
		}
		var r struct {
			Prompt string `json:"prompt"`
		}
		if err := e.c.Do(context.Background(), "commands.render", map[string]any{"session_id": sid, "name": "plugin-authoring", "invocation": true}, &r); err != nil {
			t.Fatal(err)
		}
		for i, want := range []int{1, 1} {
			if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
				t.Fatalf("turn = %+v", tr)
			}
			if !headless {
				want = 0
			}
			reqs := e.d.Fake().RequestsFor("main")
			txt := reqText(reqs[len(reqs)-1])
			if got := strings.Count(txt, note); got != want {
				t.Errorf("headless %v, turn %d: %d notes, want %d", headless, i+1, got, want)
			}
			if at := strings.Index(txt, note); want == 1 && at > strings.LastIndex(txt, "Today's date is") {
				t.Error("the note stands after the date")
			}
		}
	}
}
