package tools

import (
	"context"
	"testing"
)

// TOOL-138: the room of reads with allow_large is 70% of what is left
// before compaction, rounded down, and the reads of one response share
// it (Claude Code 2.1.358, live: 366883 tokens left give "room for
// 256818 tokens"; after a read of 100468 tokens in the same response
// the next one has 186490).
func TestReadRoom(t *testing.T) {
	r := &ReadRoom{Left: 367000 - 117}
	if got := r.Tokens(); got != 256818 {
		t.Fatalf("room = %d, want 256818", got)
	}
	if room, ok := r.Take(300000); ok || room != 256818 || r.Tokens() != 256818 {
		t.Fatalf("a read over the room: room %d, taken %v, left %d", room, ok, r.Tokens())
	}
	if room, ok := r.Take(100468); !ok || room != 256818 {
		t.Fatalf("a read within the room: room %d, taken %v", room, ok)
	}
	if got := r.Tokens(); got != 186490 {
		t.Fatalf("room after a read of 100468 = %d, want 186490", got)
	}
	if got := (&ReadRoom{Left: -5}).Tokens(); got != 0 {
		t.Fatalf("no room left = %d", got)
	}
	var none *ReadRoom
	if _, ok := none.Take(1); ok || none.Tokens() != 0 {
		t.Fatal("a nil room takes a read")
	}
	if ReadRoomFrom(context.Background()) != nil || ReadRoomFrom(WithReadRoom(context.Background(), r)) != r {
		t.Fatal("the room of a context")
	}
}
