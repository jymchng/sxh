package agent

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
)

// PERF-DMN-12: the cached mapping of a growing history equals the
// mapping from scratch after every append, rewind, compaction view
// change, content rewrite and mapper change, and callers changing the
// messages they got never change the cache.

func testCompactionMapper(it conversation.Item) ([]providers.Message, bool) {
	var c struct {
		Summary string `json:"summary"`
	}
	if json.Unmarshal(it.Content, &c) != nil || c.Summary == "" {
		return nil, false
	}
	return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "summary: " + c.Summary}}}}, true
}

type histGen struct {
	r     *rand.Rand
	seq   int64
	open  []string // calls without a result
	resp  string
	calls int
}

func (g *histGen) item(typ conversation.ItemType, content any) conversation.Item {
	g.seq++
	raw, _ := json.Marshal(content)
	return conversation.Item{ID: fmt.Sprintf("itm_%d", g.seq), SessionID: "ses", TurnID: "trn", Type: typ, Content: raw, Seq: g.seq}
}

const testImage = "aW1hZ2UtZGF0YQ=="

func (g *histGen) next() conversation.Item {
	switch g.r.Intn(16) {
	case 0, 1:
		c := map[string]any{"text": fmt.Sprintf("prompt %d", g.seq)}
		switch g.r.Intn(6) {
		case 0:
			c["delivered"] = DeliveredMidTurn
		case 1:
			c["attachments"] = []string{"<system-reminder>a</system-reminder>", "b"}
			c["mention_notes"] = []string{"note"}
		case 2:
			c["images"] = []map[string]string{{"media_type": "image/png", "data": testImage}}
		case 3:
			c["slash_command"] = map[string]string{"name": "review", "args": "x"}
		}
		return g.item(conversation.UserMessage, c)
	case 2, 3:
		it := g.item(conversation.AssistantMessage, map[string]any{"text": fmt.Sprintf("answer %d", g.seq)})
		g.resp = it.ID
		return it
	case 4, 5, 6:
		g.calls++
		id := fmt.Sprintf("call_%d", g.calls)
		g.open = append(g.open, id)
		c := map[string]any{"call_id": id, "name": "Read", "arguments": json.RawMessage(`{"file_path":"/x"}`)}
		if g.resp != "" && g.r.Intn(4) > 0 {
			c["response_id"] = g.resp
		}
		if g.r.Intn(10) == 0 {
			c[ParentCallKey] = "call_parent"
		}
		return g.item(conversation.ToolCall, c)
	case 7, 8, 9:
		id := fmt.Sprintf("call_%d", g.r.Intn(g.calls+1))
		if len(g.open) > 0 && g.r.Intn(4) > 0 {
			id, g.open = g.open[0], g.open[1:]
		}
		c := map[string]any{"call_id": id, "output": map[string]any{"output": fmt.Sprintf("out %d", g.seq)}}
		switch g.r.Intn(6) {
		case 0:
			c["is_error"], c["output"], c["exit_code"] = true, map[string]any{"output": ""}, 2
		case 1:
			c["parts"] = []tools.Part{{Type: "image", MediaType: "image/png", Data: testImage}}
		}
		return g.item(conversation.ToolResult, c)
	case 10:
		srcs := []string{"", ContextSourceCommand, ContextSourceInterrupt, ContextSourceFollowup, ContextSourceReminder}
		return g.item(conversation.Context, map[string]any{"text": fmt.Sprintf("context %d", g.seq), "source": srcs[g.r.Intn(len(srcs))]})
	case 11, 12:
		kinds := []string{"", "env", "model", "skills"}
		return g.item(conversation.APISystem, map[string]any{"text": fmt.Sprintf("notice %d", g.seq), "kind": kinds[g.r.Intn(len(kinds))], "state": fmt.Sprint(g.seq)})
	case 13:
		if g.r.Intn(3) == 0 {
			return g.item(conversation.System, map[string]any{"media_removed": []mediaRemoval{{Kind: "image", SHA256: mediaHash(testImage), Reason: "bad"}}})
		}
		return g.item(conversation.System, map[string]any{"text": "status"})
	case 14:
		return g.item(conversation.Compaction, map[string]any{"summary": fmt.Sprintf("sum %d", g.seq)})
	default:
		return g.item(conversation.Reasoning, map[string]any{"text": "hm"})
	}
}

func checkMap(t *testing.T, step string, c *MessageCache, items []conversation.Item, mappers map[conversation.ItemType]ItemMapper) {
	t.Helper()
	got, gotAnn := c.Map(items, mappers)
	want := HistoryToMessagesWith(items, mappers)
	wantAnn := announcedSinceCompaction(items)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: cached messages differ from a full mapping\n got %#v\nwant %#v", step, got, want)
	}
	if !reflect.DeepEqual(gotAnn, wantAnn) {
		t.Fatalf("%s: announced %v, want %v", step, gotAnn, wantAnn)
	}
	// The caller owns what it got: appending to and replacing blocks
	// must not reach the cache.
	for i := range got {
		got[i].Blocks = append(got[i].Blocks, providers.TextBlock{Text: "caller"})
		if len(got[i].Blocks) > 1 {
			got[i].Blocks[0] = providers.TextBlock{Text: "replaced"}
		}
	}
}

func TestMessageCacheEqualsFullMapping(t *testing.T) {
	mappers := map[conversation.ItemType]ItemMapper{conversation.Compaction: testCompactionMapper}
	for seed := int64(1); seed <= 40; seed++ {
		g := &histGen{r: rand.New(rand.NewSource(seed))}
		var c MessageCache
		var items []conversation.Item
		for step := 0; step < 120; step++ {
			name := fmt.Sprintf("seed %d step %d", seed, step)
			switch g.r.Intn(20) {
			case 0: // rewind
				if len(items) > 2 {
					items = items[:g.r.Intn(len(items))]
				}
			case 1: // a view that drops a range (compaction) or a content rewrite
				if len(items) > 4 {
					i := g.r.Intn(len(items) - 2)
					if g.r.Intn(2) == 0 {
						items = append(append([]conversation.Item(nil), items[:i]...), items[i+2:]...)
					} else {
						items = append([]conversation.Item(nil), items...)
						items[i].Content = json.RawMessage(`{"text":"rewritten"}`)
					}
				}
			case 2: // other mappers
				checkMap(t, name+" (no mappers)", &c, items, nil)
			}
			for n := g.r.Intn(4); n >= 0; n-- {
				items = append(items, g.next())
			}
			checkMap(t, name, &c, items, mappers)
			// A second call with nothing new hits the cache too.
			checkMap(t, name+" (again)", &c, items, mappers)
		}
		if st := c.Stats(); st.Hits == 0 || st.Misses == 0 {
			t.Fatalf("seed %d: stats %+v: both paths should run", seed, st)
		}
	}
}

// TestMessageCacheMapsOnlyAppended: a growing history maps each item
// once (PERF-DMN-12: the cost of a model call does not grow with the
// session).
func TestMessageCacheMapsOnlyAppended(t *testing.T) {
	g := &histGen{r: rand.New(rand.NewSource(7))}
	var c MessageCache
	var items []conversation.Item
	for i := 0; i < 500; i++ {
		items = append(items, g.next())
		c.Map(items, nil)
	}
	if st := c.Stats(); st.Mapped != len(items) || st.Misses != 1 {
		t.Fatalf("stats %+v: want every item mapped once (%d) and one miss", st, len(items))
	}
}

func BenchmarkMessageCache(b *testing.B) {
	for _, rounds := range []int{100, 500} {
		items := benchHistory(b, rounds, 2000)
		b.Run(fmt.Sprintf("items=%d", len(items)), func(b *testing.B) {
			// Each call maps one round (8 items) appended since the
			// last one, from half the history to all of it.
			var c MessageCache
			half := len(items) / 2
			c.Map(items[:half], nil)
			k := half
			b.ReportAllocs()
			for b.Loop() {
				if k += 8; k > len(items) {
					b.StopTimer()
					c.Reset()
					k = half
					c.Map(items[:k], nil)
					b.StartTimer()
					continue
				}
				if msgs, _ := c.Map(items[:k], nil); len(msgs) == 0 {
					b.Fatal("no messages")
				}
			}
		})
	}
}
