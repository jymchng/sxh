package memory

import (
	"strings"
	"testing"
	"time"
)

// Claude Code 2.1.337: the age sentence of a memory older than a day
// (ZJt, eZt, iQ).
func TestAgeReminderAsClaudeCode(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if got := AgeReminder(now.Add(-47*time.Hour), now); got != "" {
		t.Fatalf("a memory one day old: %q", got)
	}
	want := "<system-reminder>This memory is 3 days old. Memories are point-in-time observations, not live state — claims about code behavior or file:line citations may be outdated. Verify against current code before asserting as fact.</system-reminder>\n"
	if got := AgeReminder(now.Add(-73*time.Hour), now); got != want {
		t.Fatalf("got %q", got)
	}
	if got := RecallHeader("/m/a.md", now, now); got != "Memory: /m/a.md:" {
		t.Fatalf("got %q", got)
	}
	if got := RecallHeader("/m/a.md", now.Add(-49*time.Hour), now); !strings.HasPrefix(got, "This memory is 2 days old. ") || !strings.HasSuffix(got, "\n\nMemory: /m/a.md:") {
		t.Fatalf("got %q", got)
	}
}

// Claude Code 2.1.337 (ZHe): the index is checked after a write.
func TestIndexSizeNoticeAsClaudeCode(t *testing.T) {
	lines := func(n int) string { return strings.TrimSuffix(strings.Repeat("- [a](a.md) — b\n", n), "\n") }
	if text, _ := IndexSizeNotice(lines(159)); text != "" {
		t.Fatalf("below 80%%: %q", text)
	}
	text, over := IndexSizeNotice(lines(160))
	if over || text != "The memory index at MEMORY.md is 160 lines, approaching the 200-line read limit. Compact it to under 140 lines now: keep one line per entry, move detail into topic files, and merge or drop stale entries." {
		t.Fatalf("near: %v %q", over, text)
	}
	text, over = IndexSizeNotice(lines(201))
	if !over || text != "Error: this write left the memory index at MEMORY.md at 201 lines, over its 200-line read limit. The write succeeded, but everything past the limit is silently dropped each time the index is loaded — entries at the end are already invisible to readers. Rewrite it to under 140 lines now: keep one line per entry, move detail into topic files, and merge or drop stale entries." {
		t.Fatalf("over: %v %q", over, text)
	}
	text, over = IndexSizeNotice(strings.Repeat("x", 26000))
	if !over || !strings.Contains(text, "at 25.4KB, over its 24.4KB read limit") || !strings.Contains(text, "to under 17.1KB now") {
		t.Fatalf("bytes: %v %q", over, text)
	}
}

// Claude Code 2.1.337 (stampNewMemoryContent, Ryi): provenance in the
// frontmatter of a memory file.
func TestStampAsClaudeCode(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 30, 1, 5e6, time.UTC)
	in := "---\nname: Build Rule\ndescription: how to build\nmetadata:\n  type: feedback\n---\n\n\nUse make.\n"
	want := "---\nname: build-rule\ndescription: how to build\nmetadata:\n  node_type: memory\n  type: feedback\n  originSessionId: s1\n  modified: 2026-12-09T12:30:01.005Z\n---\n\nUse make.\n"
	got := Stamp(in, "s1", now)
	if got != want {
		t.Fatalf("first write:\n%s", got)
	}
	// A later write by another session keeps the origin and moves the date.
	later := Stamp(got, "s2", now.Add(time.Hour))
	if !strings.Contains(later, "originSessionId: s1\n  modified: 2026-12-09T13:30:01.005Z\n") || strings.Count(later, "modified:") != 1 {
		t.Fatalf("later write:\n%s", later)
	}
	// A top-level key Claude Code does not know joins the metadata.
	got = Stamp("---\nname: a\ntype: user\n---\nbody", "s1", now)
	if got != "---\nname: a\nmetadata:\n  node_type: memory\n  type: user\n  originSessionId: s1\n  modified: 2026-12-09T12:30:01.005Z\n---\n\nbody" {
		t.Fatalf("top-level key:\n%s", got)
	}
	// No frontmatter (the index), or one that is not plain: untouched or
	// only dated.
	for _, same := range []string{"- [a](a.md) — b\n", "---\n---\nbody\n", "---\nname: a\ntags:\n  - x\n---\nbody\n"} {
		if got := Stamp(same, "s1", now); got != same {
			t.Fatalf("changed %q into %q", same, got)
		}
	}
	got = Stamp("---\nname: a\ntags:\n  - x\nmetadata:\n  type: user\n---\nbody\n", "s1", now)
	if got != "---\nname: a\ntags:\n  - x\nmetadata:\n  type: user\n  modified: 2026-12-09T12:30:01.005Z\n---\nbody\n" {
		t.Fatalf("dated only:\n%s", got)
	}
	// CRLF files keep their line ends.
	if got := Stamp("---\r\nname: a\r\n---\r\nbody\r\n", "s1", now); !strings.HasPrefix(got, "---\r\nname: a\r\nmetadata:\r\n  node_type: memory\r\n") || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("crlf:\n%q", got)
	}
}
