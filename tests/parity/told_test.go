package parity

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/parity/stub"
)

// TestTold replays the scenarios of told/ with sxh alone and compares
// every text its models are told, block by block, with Claude Code
// 2.1.354's (testdata/told, recorded by scripts/parity/run.sh --told).
// Nothing is classified away: a difference is fixed in sxh, or is an
// owner's decision that toldRules states.
func TestTold(t *testing.T) {
	if testing.Short() {
		t.Skip("builds sxh and runs it: not in -short mode")
	}
	scs, err := LoadScenarios("told")
	if err != nil {
		t.Fatal(err)
	}
	sxh := sxhBinary(t)
	_, noTmux := exec.LookPath("tmux")
	sem := make(chan struct{}, 4) // each run starts its own sxh-daemon
	n := 0
	for _, s := range scs {
		for _, r := range s.Runs() {
			n++
			t.Run(r.ID(), func(t *testing.T) {
				if r.Mode == ModeTUI && noTmux != nil {
					t.Skip("needs tmux")
				}
				b, err := os.ReadFile(filepath.Join("testdata", "told", r.FileID()+".json"))
				if err != nil {
					t.Fatalf("%v: record it with scripts/parity/run.sh --told", err)
				}
				var cc Told
				if err := json.Unmarshal(b, &cc); err != nil {
					t.Fatal(err)
				}
				t.Parallel()
				sem <- struct{}{}
				defer func() { <-sem }()
				res, err := Exec(context.Background(), Program{Name: Sxh, Bin: sxh}, r, filepath.Join(t.TempDir(), "run"))
				if err != nil {
					t.Fatal(err)
				}
				if res.Error != "" {
					t.Fatalf("sxh run: %s\nstderr:\n%s", res.Error, res.Stderr)
				}
				if ds := CompareTold(&cc, ToldOf(res).Clip()); len(ds) > 0 {
					t.Errorf("%d difference(s) in what the models are told (whole texts: scripts/parity/run.sh --told --run '^%s$'):\n%s",
						len(ds), r.ID(), strings.Join(ds, "\n"))
				}
			})
		}
	}
	if n == 0 {
		t.Fatal("no scenario")
	}
}

// A text more on one side is one difference, wherever it stands, and
// two conversations of a run are told apart by their opening text.
func TestCompareTold(t *testing.T) {
	res := func(bodies ...string) *Told {
		r := &Result{Run: "r.text", Workspace: "/w/ws", Home: "/w/home"}
		for _, b := range bodies {
			r.Records = append(r.Records, stub.Record{Path: "/v1/messages", Body: json.RawMessage(b)})
		}
		return ToldOf(r)
	}
	main := `{"model":"m","tools":[{"name":"Bash"}],"system":[{"type":"text","text":"S"}],"messages":[{"role":"user","content":[`
	cc := res(main+`{"type":"text","text":"hi"}]}]}`,
		`{"model":"small","messages":[{"role":"user","content":"title"}]}`,
		main+`{"type":"text","text":"hi"}]},{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"ls >a"}}]},{"role":"user","content":[{"type":"tool_result","content":"ok"}]}]}`)
	want := []ToldTexts{
		{Opening: "falsetext title", Model: "small", Requests: 1, Tools: []string{}, Texts: []string{"user text title"}},
		{Opening: "truetext hi", Model: "m", Requests: 2, Tools: []string{"Bash"}, Texts: []string{"prompt text S", "user text hi", `assistant call Bash {"command":"ls >a"}`, "user result text ok"}},
	}
	if !reflect.DeepEqual(cc.Conversations, want) {
		t.Fatalf("got %+v", cc.Conversations)
	}
	if ds := CompareTold(cc, cc); len(ds) != 0 {
		t.Fatalf("the same run differs: %v", ds)
	}
	sx := res(main + `{"type":"text","text":"note"},{"type":"text","text":"hi"}]}]}`)
	ds := CompareTold(cc, sx)
	// The opening text of a conversation is its first typed one.
	if len(ds) != 3 || !strings.Contains(ds[0], "only Claude Code: falsetext title") || !strings.Contains(ds[2], "a conversation only sxh has") {
		t.Fatalf("%d: %q", len(ds), ds)
	}
	sx = res(main+`{"type":"text","text":"hi"},{"type":"text","text":"more"}]}]}`, `{"model":"small","messages":[{"role":"user","content":"title"}]}`)
	ds = CompareTold(cc, sx)
	if len(ds) != 3 || ds[1] != "conversation 2, text 3:\n\tClaude Code: \"assistant call Bash {\\\"command\\\":\\\"ls >a\\\"}\"\n\tsxh:         \"user text more\"" || !strings.Contains(ds[2], "text 4, only Claude Code: user result text ok") {
		t.Fatalf("%d: %q", len(ds), ds)
	}
}
