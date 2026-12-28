package history_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// session.context {count: true} (feature context_count_tokens) counts
// as Claude Code 2.1.351's /context does (parity run
// slash/context-json): a baseline, the loaded tools together, each
// piece of the system prompt, the Skill tool alone, the conversation
// ("foo" while empty) and each deferred tool alone; System prompt is
// the pieces' sum, System tools the loaded tools' count (2.1.358),
// each deferred tool's count less 500.
func TestContextCountedAsClaudeCode(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	c := d.Client(t)
	bg := context.Background()
	created, err := c.SessionCreate(bg, "count", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	var mu sync.Mutex
	type call struct {
		text  string
		tools []string
	}
	var calls []call
	d.Fake().SetCounter(func(_, text string, tools []providers.ToolDef) (int, error) {
		var names []string
		for _, t := range tools {
			names = append(names, t.Name)
		}
		mu.Lock()
		calls = append(calls, call{text, names})
		mu.Unlock()
		return 1000 + len(text), nil
	})
	var est, rep struct {
		Counted   bool             `json:"counted"`
		Estimated bool             `json:"estimated"`
		Total     int64            `json:"estimated_tokens"`
		Breakdown map[string]int64 `json:"breakdown"`
	}
	if err := c.Do(bg, "session.context", map[string]any{"session_id": sid}, &est); err != nil {
		t.Fatal(err)
	}
	if est.Counted || len(calls) != 0 {
		t.Fatalf("an estimate counted: %+v %d", est, len(calls))
	}
	if err := c.Do(bg, "session.context", map[string]any{"session_id": sid, "count": true}, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.Counted || rep.Estimated {
		t.Fatalf("not counted: %+v", rep)
	}
	var sections, foo, deferred, listing int64
	var all, fooCalls int
	var listed, deferredNames []string
	for _, k := range calls {
		if k.text == "foo" && len(k.tools) == 1 && k.tools[0] != "Skill" {
			deferredNames = append(deferredNames, k.tools[0])
		}
		switch {
		case len(k.tools) == 0 && strings.Contains(k.text, "\ngeneral-purpose\n"):
			// Claude Code 2.1.353: what the first message announces,
			// the deferred tools' names (sorted) and each agent type's
			// name and description, a line each.
			if listing != 0 {
				t.Fatalf("two listings counted: %+v", calls)
			}
			listing = int64(1000 + len(k.text))
			lines := strings.Split(k.text, "\n")
			var names []string
			for _, l := range lines {
				if l == "claude" || l == "Explore" {
					break
				}
				names = append(names, l)
			}
			listed = names
			if i := slices.Index(lines, "statusline-setup"); i < 0 || i+2 != len(lines) || strings.Contains(lines[i+1], "(Tools:") || lines[i+1] == "" {
				t.Fatalf("agent types of the listing: %q", lines[len(names):])
			}
		case k.text == "foo" && len(k.tools) == 0:
			fooCalls++ // the baseline and the empty conversation
			foo = 1003
		case k.text == "foo" && len(k.tools) > 1:
			all = 1003
		case k.text == "foo" && len(k.tools) == 1 && k.tools[0] != "Skill":
			deferred += 1003 - 500
		case k.text != "foo":
			sections += int64(1000 + len(k.text))
		}
	}
	sort.Strings(deferredNames)
	if !slices.Equal(listed, deferredNames) {
		t.Fatalf("deferred names of the listing: %q, want %q", listed, deferredNames)
	}
	if fooCalls != 2 || all == 0 || sections == 0 || listing == 0 {
		t.Fatalf("counts: %d foo, all %d, sections %d: %+v", fooCalls, all, sections, calls)
	}
	b := rep.Breakdown
	if b["system"] != sections || b["memory"] != 0 || b["messages"] != foo+listing || b["system_tools_deferred"] != deferred ||
		b["tools"] != int64(all) { // 2.1.358: the count as it is (2.1.351: less Skills)
		t.Fatalf("figures: %v (sections %d, deferred %d)", b, sections, deferred)
	}
	if rep.Total != b["system"]+b["tools"]+b["skills"]+b["messages"]+b["instructions"]+b["mcp_tools"]+b["mcp_instructions"]+b["custom_agents"] {
		t.Fatalf("total %d: %v", rep.Total, b)
	}
	for _, k := range calls {
		if strings.HasPrefix(k.text, "You are") {
			t.Fatalf("the identity line was counted: %q", k.text[:40])
		}
	}
}
