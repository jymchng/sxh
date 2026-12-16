package facts_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/workspace/facts"
	"github.com/sxh-io/sxh/pkg/client"
)

// Budgets of PERF-GUARD-09: the stat and open calls that reach the file
// system through the workspace fact cache's seam (facts.FS) per tool
// call, per turn and per attach, once the workspace's facts are known.
// Before PERF-DMN-15 every request walked the instruction folders, the
// settings files, the trust state and the repository again: about 870
// file system calls per tool call on a daemon under load
// (docs/perf/results/phase1-ws.md), most of them through what is now
// the seam.
//
// The global state file (~/.sxh.json) is rewritten at every turn, after
// the turn ends, and trust reads it again: about 2 calls (the lstat of
// its name, the lstat of the file to watch it), which fall in whichever
// window is open when the write lands: this turn's, the next one's, or
// the attach measured after the last turn.
const (
	globalStateReread = 3

	budgetPerToolCall = 0
	budgetPerTurn     = 2 * globalStateReread
	budgetPerAttach   = 0 + globalStateReread
)

// PERF-GUARD-09: stat and open calls through the fact cache's seam per
// tool call and per attach. A turn of 20 tool calls (reads and edits of
// a workspace file, which instruction discovery, settings, trust and the
// transcript's git branch all look around) against a turn without tool
// calls, then a second client attaching. Any call the seam lets through
// beyond the budget is a regression (a cached fact dropped too often, or
// a question asked of a path the cache cannot hold).
func TestFactCacheCallBudget(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the fact cache watches on Linux only; elsewhere every question reaches the file system, as before")
	}
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Write"}, Effect: "allow"}}
	}})
	ws := filepath.Join(d.Dir, "ws")
	for name, body := range map[string]string{
		"CLAUDE.md":              "Answer briefly.\n",
		".claude/rules/style.md": "Use tabs.\n",
		".claude/rules/go.md":    "---\npaths: [\"**/*.go\"]\n---\nGo rules.\n",
		"sub/CLAUDE.md":          "Nested instructions.\n",
		"sub/f.txt":              "v0\n",
		".git/HEAD":              "ref: refs/heads/main\n",
		".claude/settings.json":  "{}\n",
		"f.txt":                  "v0\n",
	} {
		p := filepath.Join(ws, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c := d.Client(t)
	created, err := c.SessionCreate(ctx, "budget", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "admin"); err != nil {
		t.Fatal(err)
	}
	turn := func(input string, steps ...fake.Step) facts.Counts {
		t.Helper()
		d.Fake().SetSteps(append(steps, fake.TextStep{Chunks: []string{"done"}})...)
		before := facts.ReadCounts()
		tr, err := c.TurnSubmitWith(ctx, sid, input, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for {
			got, err := d.App.TurnGet(ctx, sid, tr.ID)
			if err == nil && got.Status.Terminal() {
				break
			}
			if ctx.Err() != nil {
				t.Fatalf("turn %s did not finish", tr.ID)
			}
			time.Sleep(5 * time.Millisecond)
		}
		return facts.ReadCounts().Sub(before)
	}
	calls := func(n int, round int) []fake.Step {
		var out []fake.Step
		for i := 0; i < n; i++ {
			file := []string{"f.txt", "sub/f.txt"}[i%2]
			if i%4 < 2 {
				out = append(out, fake.ToolCallStep{CallID: fmt.Sprintf("r%d_%d", round, i), Tool: "Read",
					Args: json.RawMessage(fmt.Sprintf(`{"file_path":%q}`, file))})
			} else {
				out = append(out, fake.ToolCallStep{CallID: fmt.Sprintf("w%d_%d", round, i), Tool: "Write",
					Args: json.RawMessage(fmt.Sprintf(`{"file_path":%q,"content":"v%d_%d\n"}`, file, round, i))})
			}
		}
		return out
	}
	// The workspace's facts become known.
	turn("warm up", calls(4, 0)...)
	turn("warm up again", calls(4, 1)...)

	none := turn("no tools")
	twenty := turn("twenty tools", calls(20, 2)...)
	t.Logf("seam calls: turn without tools %+v, turn with 20 tool calls %+v", none, twenty)
	if none.Total() > budgetPerTurn {
		t.Errorf("a turn without tool calls let %+v through the fact cache (budget %d)", none, budgetPerTurn)
	}
	if twenty.Total() > budgetPerTurn+20*budgetPerToolCall {
		t.Errorf("a turn with 20 tool calls let %+v through the fact cache (budget %d per turn + %d per tool call)",
			twenty, budgetPerTurn, budgetPerToolCall)
	}

	c2 := d.Client(t)
	before := facts.ReadCounts()
	if _, err := c2.SessionAttach(ctx, sid, "observer"); err != nil {
		t.Fatal(err)
	}
	attach := facts.ReadCounts().Sub(before)
	t.Logf("seam calls per attach: %+v", attach)
	if attach.Total() > budgetPerAttach {
		t.Errorf("an attach let %+v through the fact cache (budget %d)", attach, budgetPerAttach)
	}
}
