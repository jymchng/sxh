package transcript

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// The detailed view has the summary of an automatic compaction before
// the messages it kept (Claude Code 2.1.358, live, probes dt2, dt3 and
// rf9 of 2026-12-30), a turn's closing row staying above it; one that
// kept nothing, or that a /compact made, stays where it is stored.
func TestSummariesInPlace(t *testing.T) {
	item := func(seq int64, typ, content string) block {
		id := fmt.Sprint(seq)
		return block{key: id, kind: blockItem, item: &state.Item{ID: id, Seq: seq, Type: typ, Content: []byte(content)}}
	}
	row := block{key: "row", kind: blockKind(200)}
	comp := func(seq int64, c string) block { return item(seq, "compaction", c) }
	keys := func(bs []block) string {
		var out []string
		for _, b := range bs {
			out = append(out, b.key)
		}
		return strings.Join(out, " ")
	}
	group := func(items ...block) block { return block{key: "g" + items[0].key, kind: blockGroup, members: items} }
	for name, c := range map[string]struct {
		blocks []block
		want   string
	}{
		"kept prompt":  {[]block{item(1, "user_message", ""), item(5, "assistant_message", ""), row, item(7, "user_message", ""), comp(9, `{"automatic":true,"kept":true,"through_seq":6}`), item(12, "assistant_message", "")}, "1 5 row 9 7 12"},
		"twice":        {[]block{item(1, "user_message", ""), item(3, "tool_call", ""), comp(5, `{"automatic":true,"kept":true,"through_seq":2}`), item(6, "tool_call", ""), comp(8, `{"automatic":true,"kept":true,"through_seq":5}`)}, "1 5 3 8 6"},
		"in a group":   {[]block{item(1, "user_message", ""), group(item(2, "tool_call", ""), item(5, "tool_call", "")), comp(7, `{"automatic":true,"kept":true,"through_seq":4}`), item(9, "assistant_message", "")}, "1 g2 7 kept:5 9"},
		"nothing kept": {[]block{item(1, "user_message", ""), comp(5, `{"automatic":true,"through_seq":4}`)}, "1 5"},
		"asked for":    {[]block{item(1, "user_message", ""), item(3, "assistant_message", ""), comp(5, `{"kept":true,"through_seq":2}`)}, "1 3 5"},
	} {
		before := keys(c.blocks)
		if got := keys(summariesInPlace(c.blocks)); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
		if got := keys(c.blocks); got != before {
			t.Errorf("%s: the block list was changed: %s", name, got)
		}
	}
}
