package homestore_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/homestore"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// randomIDs are the ids a pass makes for rows that are no conversation
// item (row_…) and for request records (req_…): each view draws its own.
var randomIDs = regexp.MustCompile(`\b(row|req)_[0-9A-Za-z]+`)

// normalized replaces every random id by its order of first appearance,
// so two files with the same rows in the same places compare equal.
func normalized(b []byte) string {
	seen := map[string]string{}
	return randomIDs.ReplaceAllStringFunc(string(b), func(id string) string {
		if n, ok := seen[id]; ok {
			return n
		}
		n := id[:4] + strings.Repeat("#", len(seen)+1)
		seen[id] = n
		return n
	})
}

// PERF-DMN-14: the transcript files the incremental passes write are the
// files a full pass after every event wrote, byte for byte (row and
// request ids aside: they are random). The module writes, beside the
// daemon's view, a reference view that does every query and every hash
// of a pass as before PERF-DMN-14, from the same database state, over
// turns with tool calls, file edits, hooks, a queued prompt, a rename, a
// compaction, a rewind, a fork, a removed transcript and a deleted
// session.
func TestTranscriptMatchesFullSync(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
		c.Hooks.PostToolUse = config.HookList{{Command: `echo '{"systemMessage":"post hook ran"}'`}}
	}})
	m := homestore.FromServices(d.App)
	m.EnableReference()
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"CLAUDE.md": "Answer briefly.\n", "f.txt": "v1\n"} {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := d.Client(t)
	created, err := c.SessionCreate(ctx(t), "golden", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	e := &env{d: d, ws: ws, c: c, m: m, sid: created["id"].(string)}
	if _, err := c.SessionAttach(ctx(t), e.sid, "admin"); err != nil {
		t.Fatal(err)
	}
	usage := providers.Usage{InputTokens: 120, OutputTokens: 30}

	// Turn 1: tool calls (a read, two edits, a command), hooks after each.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"f.txt"}`), Usage: usage},
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: json.RawMessage(`{"file_path":"f.txt","content":"v2\n"}`), Usage: usage},
		fake.ToolCallStep{CallID: "n1", Tool: "Write", Args: json.RawMessage(`{"file_path":"new.txt","content":"new\n"}`), Usage: usage},
		fake.ToolCallStep{CallID: "s1", Tool: "Bash", Args: json.RawMessage(`{"command":"sleep 1"}`), Usage: usage},
		fake.TextStep{Chunks: []string{"first done"}, Usage: usage},
		fake.TextStep{Chunks: []string{"second done"}, Usage: usage},
	)
	first, err := e.c.TurnSubmitWith(ctx(t), e.sid, "rewrite f.txt", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Turn 2 is queued behind it.
	eventually(t, "the command runs", func() bool {
		items, err := e.d.App.ConversationList(context.Background(), e.sid, 0, 200)
		if err != nil {
			return false
		}
		for _, it := range items {
			if strings.Contains(string(it.Content), `"s1"`) {
				return true
			}
		}
		return false
	})
	second, err := e.c.TurnSubmitWith(ctx(t), e.sid, "and then?", client.SubmitOptions{Queue: true, Delivery: "turn_end"})
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(t, first.ID)
	e.waitTurn(t, second.ID)

	// A rename, a third turn, a compaction.
	if _, err := e.d.App.SessionUpdate(ctx(t), e.sid, "Golden work", nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "w2", Tool: "Write", Args: json.RawMessage(`{"file_path":"f.txt","content":"v3\n"}`), Usage: usage},
		fake.TextStep{Chunks: []string{"third done"}, Usage: usage},
	)
	third := e.submit(t, "more")
	e.waitTurn(t, third)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"summary of the work"}, Usage: usage})
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(t, ct.ID)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"after compaction"}, Usage: usage})
	fourth := e.submit(t, "after the summary")
	e.waitTurn(t, fourth)

	// A rewind to the fourth turn, then a turn on the new branch.
	if _, err := e.c.SessionRewind(ctx(t), e.sid, fourth, client.RewindOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"another branch"}, Usage: usage})
	fifth := e.submit(t, "branch off")
	e.waitTurn(t, fifth)

	// A fork, with a turn of its own.
	fork, err := e.c.SessionFork(ctx(t), e.sid, client.ForkOptions{Name: "forked"})
	if err != nil {
		t.Fatal(err)
	}
	fe := &env{d: d, ws: ws, c: c, m: m, sid: fork.ID}
	if _, err := c.SessionAttach(ctx(t), fe.sid, "admin"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"in the fork"}, Usage: usage})
	fe.waitTurn(t, fe.submit(t, "fork turn"))

	compare(t, d.Dir, ws, e.sid, "before the transcript is removed")

	// The user removes the transcript: the next turn writes it again
	// from the start.
	path := filepath.Join(d.Dir, "projects", sxhhome.ProjectSlug(ws), e.sid+".jsonl")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path + ".ref"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"rewritten"}, Usage: usage})
	e.waitTurn(t, e.submit(t, "once more"))

	// A deleted session: its events stop, the others go on.
	other, err := c.SessionCreate(ctx(t), "doomed", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	oe := &env{d: d, ws: ws, c: c, m: m, sid: other["id"].(string)}
	if _, err := c.SessionAttach(ctx(t), oe.sid, "admin"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"doomed reply"}, Usage: usage})
	oe.waitTurn(t, oe.submit(t, "short-lived"))
	if _, err := c.SessionArchive(ctx(t), oe.sid, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionDelete(ctx(t), oe.sid); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"last"}, Usage: usage})
	e.waitTurn(t, e.submit(t, "the end"))

	compare(t, d.Dir, ws, e.sid, "at the end")
}

// compare waits until the transcript files stop changing (every
// listener caught up), then compares each with its reference.
func compare(t *testing.T, dataDir, ws, sid, when string) {
	t.Helper()
	dir := filepath.Join(dataDir, "projects", sxhhome.ProjectSlug(ws))
	files := func() map[string]string {
		out := map[string]string{}
		_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() && (strings.HasSuffix(p, ".jsonl") || strings.HasSuffix(p, ".jsonl.ref")) {
				b, _ := os.ReadFile(p)
				out[p] = string(b)
			}
			return nil
		})
		return out
	}
	var last map[string]string
	stable := 0
	for i := 0; i < 400 && stable < 5; i++ {
		cur := files()
		if equalMaps(cur, last) {
			stable++
		} else {
			stable = 0
		}
		last = cur
		time.Sleep(50 * time.Millisecond)
	}
	compared := 0
	for p, b := range last {
		if !strings.HasSuffix(p, ".jsonl") {
			continue
		}
		ref, ok := last[p+".ref"]
		if !ok {
			t.Errorf("%s: no reference file", p)
			continue
		}
		if got, want := normalized([]byte(b)), normalized([]byte(ref)); got != want {
			gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
			for i := 0; i < max(len(gl), len(wl)); i++ {
				g, w := "", ""
				if i < len(gl) {
					g = gl[i]
				}
				if i < len(wl) {
					w = wl[i]
				}
				if g != w {
					t.Errorf("%s differs from the full sync %s at line %d:\n got %s\nwant %s", p, when, i+1, g, w)
					break
				}
			}
			continue
		}
		compared++
		if strings.HasSuffix(p, sid+".jsonl") && (!strings.Contains(b, `"compact_boundary"`) || !strings.Contains(b, `"type":"api-request"`)) {
			t.Errorf("%s: no compaction row or request record (the scenario did not run as meant)", p)
		}
	}
	if compared < 2 {
		t.Fatalf("compared %d transcripts (want the session and its fork): %v", compared, keys(last))
	}
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// submit submits a prompt and returns the turn's id.
func (e *env) submit(t *testing.T, input string) string {
	t.Helper()
	tr, err := e.c.TurnSubmitWith(ctx(t), e.sid, input, client.SubmitOptions{})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	return tr.ID
}
