package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// TOOL-116: Read with allow_large in the room of its response, as
// Claude Code 2.1.358 (live, probes of 2026-12-29 on the recording
// stub, whose count_tokens says 1000 + a quarter of the request body):
// the text is counted with its line numbers; a file within the room
// comes whole and is charged to the room; one over it comes as the
// usual first page, the banner naming the room; a range over it is
// refused with the room as the limit; the size limit is 9 bytes a
// token of room; a room no larger than the usual limit changes nothing.
func TestReadAllowLargeRoom(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	seq := func(n int) []byte {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "%d\n", i)
		}
		return []byte(b.String())
	}
	many := putFile(t, root, "many.txt", seq(30000))
	huge := putFile(t, root, "huge.txt", seq(60000))
	putFile(t, root, "big.txt", seq(400000))
	// The stub's count: a quarter of the JSON text, the wrapper of the
	// request being 80 characters.
	var counted []string
	count := func(_ context.Context, text string) (int, bool) {
		counted = append(counted, text[:min(len(text), 8)])
		js, _ := json.Marshal(text)
		return 1000 + (len(js)-2+80)/4, true
	}
	read := func(room *tools.ReadRoom, input string) tools.Result {
		t.Helper()
		ctx := tools.WithTokenCounter(context.Background(), count)
		ctx = tools.WithReadRoom(ctx, room)
		res, err := regGet(reg, "Read").Execute(ctx, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	const hint = " Even with allow_large, this is more than fits in the context you have left this turn (other large reads in the same turn share that room)."

	// 366883 tokens left: a room of 256818.
	room := &tools.ReadRoom{Left: 366883}
	res := read(room, `{"path":"many.txt","allow_large":true}`)
	if res.IsError || res.SystemNote != "" || !strings.HasSuffix(res.Output, "30000\t30000\n30001\t") {
		t.Fatalf("within the room: %.80q, note %q", res.Output, res.SystemNote)
	}
	if counted[len(counted)-1] != "1\t1\n2\t2\n" {
		t.Fatalf("counted %q, want the numbered text", counted[len(counted)-1])
	}
	// The read took its 100468 tokens: the next has 186490.
	if got := room.Tokens(); got != 186490 {
		t.Fatalf("room after the read = %d, want 186490", got)
	}
	res = read(room, `{"path":"huge.txt","allow_large":true}`)
	wantNote := "[Truncated: PARTIAL view — " + huge + ": showing lines 1-6205 of 60001 total (205468 tokens, allow_large had room for 186490 tokens this turn). Call Read with offset=6206 limit=6205 for the next page, or Grep to find a specific section." + hint + " Do NOT answer from this page alone if the answer may be further in the file.]"
	if res.IsError || res.SystemNote != wantNote || !strings.HasSuffix(res.Output, "\n6205\t6205") {
		t.Fatalf("over the room:\n got %q\nwant %q\n(%.40q)", res.SystemNote, wantNote, res.Output[max(0, len(res.Output)-40):])
	}
	if rd, _ := res.Data["read"].(map[string]any); rd["partial"] != true || rd["total_lines"] != 60001 {
		t.Fatalf("over the room: data %v", res.Data["read"])
	}
	// A page is not charged.
	if got := room.Tokens(); got != 186490 {
		t.Fatalf("room after a page = %d", got)
	}

	// A range over the room: refused, the room as the limit, the lines
	// that fit the usual limit.
	room = &tools.ReadRoom{Left: 366883}
	res = read(room, `{"path":"big.txt","offset":1,"limit":90000,"allow_large":true}`)
	want := "File content (310466 tokens) exceeds maximum allowed tokens (256818). That count is for the range asked for. With this offset, set limit to 7461 or less, or search for specific content." + hint
	if !res.IsError || res.Output != want {
		t.Fatalf("range over the room:\n got %q\nwant %q", res.Output, want)
	}
	// Without allow_large the hint says it would fit.
	res = read(room, `{"path":"big.txt","offset":1,"limit":90000}`)
	want = "File content (155743 tokens) exceeds maximum allowed tokens (25000). That count is for the range asked for. With this offset, set limit to 13878 or less, or search for specific content. To read it anyway, up to what still fits in your context, call Read again with allow_large: true — only if you genuinely need all of it or the user asked for the whole file."
	if !res.IsError || res.Output != want {
		t.Fatalf("range without allow_large:\n got %q\nwant %q", res.Output, want)
	}
	// The size limit: 9 bytes a token of room, never under 256KB.
	for _, c := range []struct {
		left int64
		max  string
	}{{366883, "2.2MB"}, {140623, "865.2KB"}, {20000, "256KB"}, {0, "256KB"}} {
		res = read(&tools.ReadRoom{Left: c.left}, `{"path":"big.txt","allow_large":true}`)
		want = "File content (2.6MB) exceeds maximum allowed size (" + c.max + "). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file." + hint
		if !res.IsError || res.Output != want {
			t.Fatalf("size limit with %d left:\n got %q\nwant %q", c.left, res.Output, want)
		}
	}
	// A room no larger than the usual limit: the usual first page, the
	// text counted without its numbers.
	res = read(&tools.ReadRoom{Left: 26983}, `{"path":"many.txt","allow_large":true}`)
	wantNote = "[Truncated: PARTIAL view — " + many + ": showing lines 1-12563 of 30001 total (50743 tokens, cap 25000). Call Read with offset=12564 limit=12563 for the next page, or Grep to find a specific section." + hint + " Do NOT answer from this page alone if the answer may be further in the file.]"
	if res.IsError || res.SystemNote != wantNote {
		t.Fatalf("no room:\n got %q\nwant %q", res.SystemNote, wantNote)
	}
	// No room on the call (outside a response): a fixed 100000 tokens.
	putFile(t, root, "f20.txt", seq(20000))
	res = read(nil, `{"path":"f20.txt","allow_large":true}`)
	if res.IsError || res.SystemNote != "" {
		t.Fatalf("without a room: note %q", res.SystemNote)
	}
}
