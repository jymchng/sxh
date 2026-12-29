package agent

import (
	"bytes"
	"reflect"
	"slices"
	"sort"
	"sync"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// MessageCache keeps the provider messages one session's viewed history
// maps to (PERF-DMN-12): the history only grows between two model calls,
// so the messages of the items mapped last time are carried on and only
// the items appended since are mapped. Anything else (a rewind, a
// compaction or a fork changing the view, a content rewrite, other item
// mappers) is seen by comparing the items with the ones mapped last
// time, and the mapping starts over. The result is always what
// HistoryToMessagesWith returns for the same items.
//
// A MessageCache belongs to one session; it is safe for concurrent use.
// The zero value is ready; a nil *MessageCache maps from scratch.
type MessageCache struct {
	mu sync.Mutex
	// keys identify the viewed items mapped last (their contents are
	// shared with the history, which never changes them in place).
	keys []itemKey
	// sig identifies the item mappers they were mapped with.
	sig string
	// state is the mapper after those items. Its message list is never
	// handed out (callers get copies of it); the blocks of every message
	// but the last are shared with those copies and never changed.
	state *historyMapper

	// stats, for tests and measurements.
	hits, misses, mapped int
}

// itemKey is what tells two viewed items apart.
type itemKey struct {
	id      string
	seq     int64
	typ     conversation.ItemType
	content []byte
}

func keyOf(it *conversation.Item) itemKey {
	return itemKey{id: it.ID, seq: it.Seq, typ: it.Type, content: it.Content}
}

// MessageCacheStats counts how a MessageCache was used: Hits carried a
// mapping on, Misses started over, Mapped is the number of items mapped.
type MessageCacheStats struct{ Hits, Misses, Mapped int }

// Stats returns the cache's counters.
func (c *MessageCache) Stats() MessageCacheStats {
	if c == nil {
		return MessageCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return MessageCacheStats{Hits: c.hits, Misses: c.misses, Mapped: c.mapped}
}

// Reset forgets the mapping (the next Map starts over).
func (c *MessageCache) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.keys, c.state, c.sig = nil, nil, ""
	c.mu.Unlock()
}

// Map returns HistoryToMessagesWith(items, mappers) and the state of the
// last announcement of each notice kind since the latest compaction
// (announcedSinceCompaction). The returned messages are the caller's:
// their block slices are not shared with what the cache changes later
// (appending to them or replacing a block does not change the cache).
func (c *MessageCache) Map(items []conversation.Item, mappers map[conversation.ItemType]ItemMapper) ([]providers.Message, map[string]string) {
	items = dateAfterCompaction(items)
	if c == nil {
		m := newHistoryMapper(mappers, len(items))
		for _, it := range items {
			m.add(it)
		}
		return applyRemovals(m.removed, m.out), m.announced()
	}
	sig := mapperSig(mappers)
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.state
	c.state = nil // taken: a panic while mapping leaves no half state
	from := 0
	if m != nil && c.sig == sig && len(c.keys) <= len(items) && c.samePrefix(items) {
		m.mappers = mappers
		if last := len(m.out) - 1; last >= 0 {
			// The only message mapping may change in place; copies
			// handed out share its blocks.
			m.out[last].Blocks = slices.Clone(m.out[last].Blocks)
		}
		from = len(c.keys)
		c.hits++
	} else {
		m = newHistoryMapper(mappers, len(items))
		c.keys = c.keys[:0]
		c.misses++
	}
	for i := from; i < len(items); i++ {
		m.add(items[i])
		c.keys = append(c.keys, keyOf(&items[i]))
	}
	c.mapped += len(items) - from
	c.sig, c.state = sig, m
	out := make([]providers.Message, len(m.out))
	for i, msg := range m.out {
		msg.Blocks = slices.Clip(msg.Blocks)
		out[i] = msg
	}
	return applyRemovals(m.removed, out), m.announced()
}

// samePrefix reports whether the items mapped last are a prefix of
// items: the same items (id, sequence, type and content) in the same
// order.
func (c *MessageCache) samePrefix(items []conversation.Item) bool {
	for i := range c.keys {
		a, b := &c.keys[i], &items[i]
		if a.id != b.ID || a.seq != b.Seq || a.typ != b.Type || !bytes.Equal(a.content, b.Content) {
			return false
		}
	}
	return true
}

// mapperSig identifies a set of item mappers (types and functions).
func mapperSig(mappers map[conversation.ItemType]ItemMapper) string {
	if len(mappers) == 0 {
		return ""
	}
	keys := make([]string, 0, len(mappers))
	for k := range mappers {
		keys = append(keys, string(k))
	}
	sort.Strings(keys)
	var b []byte
	for _, k := range keys {
		b = append(b, k...)
		b = append(b, '=')
		if f := mappers[conversation.ItemType(k)]; f != nil {
			b = appendUintptr(b, reflect.ValueOf(f).Pointer())
		}
		b = append(b, ';')
	}
	return string(b)
}

func appendUintptr(b []byte, p uintptr) []byte {
	const hex = "0123456789abcdef"
	for i := 60; i >= 0; i -= 4 {
		b = append(b, hex[(p>>uint(i))&0xf])
	}
	return b
}
