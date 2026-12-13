# `/changelog`: Claude Code 2.1.346 (D345-34)

Captured live on 2026-12-13 with Claude Code 2.1.346 (linux-x64 binary) in
tmux on a private socket (`tmux -S`), under `env -i` with HOME and
CLAUDE_CONFIG_DIR set to a copy of the onboarded parity home
(`lastReleaseNotesSeen: "2.1.339"`), a trusted scratch workspace
(`/tmp/gwp6-probe/proj`), `ANTHROPIC_BASE_URL` at a local stub and a dummy
key. The changelog is `<config>/cache/changelog.md`; the first group of
captures uses a copy of the real file, the `crafted-*` ones a made-up
file. `*.txt` is `capture-pane -p`, `*.ansi` is `capture-pane -e -p`.

## Files

- `start-updated-100x40.ansi`: the welcome after an update:
  `Updated: 30 features, 152 fixes, 88 other changes` / `/changelog for details`.
- `changelog-list-100x40`: the list right after an update.
- `changelog-everything-100x40`, `…-scrolled-…`: `Everything new`, and
  after 15 × Down.
- `changelog-version-100x120`, `changelog-version-end-100x40`: one
  version (2.1.346), and its end.
- `crafted-list-100x60`, `crafted-detail-100x60`: a made-up 2.1.346
  section that tests the sorting (one case per item), second start.
- `crafted-search-100x40`: the search `zeb`.

## Facts

- The command is `/changelog`; `/release-notes` is its alias (menu row
  `/changelog (release-notes)   View release notes`; an argument is
  ignored: `/release-notes` typed inside the open dialog is search text).
- At start, when `lastReleaseNotesSeen` is not the running version,
  Claude Code sets `versionBeforeUpdate` to it and `lastReleaseNotesSeen`
  to the running version (both in `.claude.json`), and the welcome shows
  `Updated: N features, N fixes, N other changes` / `/changelog for
  details`.
- List: bold `Changelog`; blank; `⌕ type to search` (246); blank; one row
  per version, newest first: the version, the counts in 246 in a column
  three cells after the longest label. The row under the cursor has `❯`
  and the label in 153. Counts: `9 features · 58 fixes · 16 other
  changes`, a part only when it has items; other changes alone read
  `1 change` / `N changes`.
- In the session that follows an update the first row is `Everything
  new` with the sums over the versions newer than `versionBeforeUpdate`.
  A later start has no such row.
- `──── You updated from 2.1.339 ─────…` (246, as wide as the dialog less
  the margins) stands above the version in `versionBeforeUpdate`, also in
  later starts.
- A list longer than the screen is windowed: `↓ 430 more` (246, the rows
  left) right under it. The cursor does not wrap.
- Footer `↑/↓ to navigate · enter to view · esc to close`. Esc closes and
  adds nothing to the conversation.
- Enter opens the row: the version (or `Everything new`) in 246, blank,
  then the items by kind under bold headings in the order `Features`,
  `Other changes`, `Fixes` (a blank row above the second and third; a
  kind without items has no heading; other changes alone still read
  `Other changes`). An item is `● text`, wrapped at the dialog width
  less 10 with the next rows under the text; the cursor `❯` (153) is on
  an item and moves by item. A `code` span is drawn in 153 without its
  backticks; other Markdown (`**bold**`, links) is shown raw. Only the
  first line of an item is read.
- A version longer than the screen scrolls with the cursor: `↑ N more`
  in place of the first row (N items above), and a blank row and
  `↓ N more` under the rows. Footer `↑/↓ to navigate · esc to go back`
  (`esc to go back` for a single item). Enter does nothing; Esc returns
  to the list.
- Sorting (crafted file, and one real item per made-up version): an item
  is a feature when its first word is `Added`, `Add`, `Adds` or `New`, a
  fix when it is `Fixed`, `Fix` or `Fixes` (any case). Otherwise the
  text after its area prefix decides, with the same words: `Windows:
  Fixed …`, `Self-hosted runner: Added …`, `[VSCode] Foo: Fixed …`,
  `[VSCode] Added …`. The prefix runs to the first colon, so `[VSCode]
  Fixed dialogs: text …` is an other change (what follows `dialogs:` is
  no such word), while `Fixed dialogs: …` without a prefix is a fix. A
  colon further in than about 48 cells, or after a double quote, is not
  a prefix (`[VSCode] Fixed a Claude tab after an extension restart: …`
  and `[VSCode] Fixed "Resolve in Terminal": …` are fixes; `[VSCode]
  Added suggested tasks in the new look: …`, colon at 46, is an other
  change). This rule reproduces the counts of 22 of 28 real versions;
  the other six differ by one fix, so the exact rule is not known.
- Search: typing anywhere in the list starts it. `⌕` in 153, the text
  and a reverse-video caret. The matching items of every version are
  listed under bold version headings; the first has a `❯` in 246 while
  the field has the focus (footer `↓ to navigate · esc to clear`). Down
  moves the focus to the matches (`❯` in 153, footer `↑/↓ to navigate ·
  esc to clear`); typing goes on editing the search. No match: `No
  changes match`, footer `esc to clear`. Esc clears the search and shows
  the list again.
- When the cache file lacks versions Claude Code adds, under the list,
  `Some versions may be missing. See` /
  `https://github.com/anthropics/claude-code/blob/main/CHANGELOG.md`
  (the binary carries the notes of its last versions and merges them).
