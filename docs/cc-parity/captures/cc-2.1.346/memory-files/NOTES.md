# Notices after a write to the memory folder (02:47)

`-p "remember"`, the stub answers the first main call with one `Write`
into the project memory folder; the second request shows what the model
is told.

- `index-260-lines.json`: `MEMORY.md` with 260 lines. A `system` message
  follows the tool result: "PostToolUse:Write hook additional context:
  Error: this write left the memory index at MEMORY.md at 260 lines, over
  its 200-line read limit. The write succeeded, but everything past the
  limit is silently dropped each time the index is loaded — entries at the
  end are already invisible to readers. Rewrite it to under 140 lines now:
  keep one line per entry, move detail into topic files, and merge or drop
  stale entries."
- Topic files: `topic-30k.json` (a 30,000-character file with
  frontmatter; 100,000 characters gave the same), `topic-no-frontmatter.json`,
  `topic-continuation.json` (`retry-small-2.md` beside `retry-small.md`),
  `topic-long-description.json` (a 700-character `description`). **None
  got a notice**: the request ends with the plain tool result. The
  topic-file texts of the binary ("… recall limit …", "This memory file
  has no frontmatter `description` …", "… looks like a continuation of …")
  are not sent by a session with default flags and no Anthropic feature
  flags; they belong to memory recall, which is off there.
