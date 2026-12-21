# /diff tabs for the session's repositories, Claude Code 2.1.352 (D352-04)

Made 2026-12-20, offline, in tmux (`tmux -S <private socket>`, 120x40;
`capture-pane -p -e`), `env -i`, scratch HOME and CLAUDE_CONFIG_DIR
(onboarded, folders trusted), dummy API key, tests/parity's stub,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, dead `HTTPS_PROXY`,
`NO_PROXY=127.0.0.1,localhost`. Four scratch git repositories, each with
one commit, an edited `f.txt` and an untracked `g.txt`:
`/var/tmp/cc353/t352/d/main`, `d/other`, `d/multi/r1`, `d/multi/r2`
(`d/multi` itself is not a repository).

| File | What |
|---|---|
| 01-cc-2.1.352-diff-two-repos.ansi | started in `d/main` with `--add-dir d/other`, `/diff`: the panel's second row is a tab row ` main   other`: the active tab bold and inverse with one space each side (`\e[0;1;7m main \e[0m`), two spaces between tabs, the other tab plain; then `/diff to close` right-aligned on the next row as before. The body of a repository without session changes reads `No changes this session` and, new, `Pick another repository` under it (both centred); `+2 files edited before this session (show)` at the bottom as before |
| 02-cc-2.1.351-diff-two-repos.ansi | the same in 2.1.351: no tab row, only the start folder's repository |
| 03-cc-2.1.352-diff-folder-of-repos.ansi | started in `d/multi` (not a repository; holds `r1` and `r2`): the panel opens with tabs ` r1   r2` |
| 04-cc-2.1.351-diff-folder-of-repos.ansi | 2.1.351 there: no panel, the record `The diff panel shows git changes — the current directory isn't in a git repository` |
| 05-cc-2.1.352-diff-second-tab.ansi | a left click on `other` (SGR mouse press and release on the tab) makes it the active tab |
| 06-cc-2.1.352-diff-second-tab-earlier-files.ansi | then a click on `(show)`: that repository's files (`f.txt +1`, `g.txt`, the hunks) |

Keys: Tab, Shift+Tab, Left and Right at the prompt do not change the tab
(Left at an empty prompt moves the session to the background); the tabs
are switched with the mouse. The tab label is the repository folder's
name. The changelog's second half (2.1.353: long names cut so that they
looked the same) is a later fix.

## Long names, 2.1.352 against 2.1.353 (implementer d1, 2026-12-20): `d1-*.ansi`

Same set-up, 120 columns; a start folder `dr` holding four repositories
(`a-very-long-repository-name-number-one`, `…-number-three-and-more`,
`…-number-two`, `short`), or started inside the first with the others
added by `/add-dir`. Each file is the screen after `/diff`.

- `d1-dl352`: 2.1.352 keeps one row and cuts each name at its start
  (`…umber-one   …umber-two   short   …-and-more`): names with the same end
  look the same.
- `d1-dn353`: 2.1.353 wraps the tabs: a tab that does not fit in what is
  left of the row starts the next row; a name wider than the row is cut at
  its end (`a-very-long-repository-name-number-three-and-…`).
- `d1-ds353`: two tabs on one row (`…-number-one   short`).
- `d1-dl353`, `d1-dt353`, `d1-dn352`: runs where the panel showed no tab row
  (one repository in the session at that moment) or `/diff` was typed
  before the screen settled; kept for the record.
