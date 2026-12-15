# Output styles: project folders and caching (Claude Code 2.1.346, live)

Captured 2026-12-15 for OWN-064. Claude Code 2.1.346 ran in tmux with a
private HOME and CLAUDE_CONFIG_DIR, a dummy key and an unreachable API
(no model call is needed). The home path is scrubbed to `/home/uuuuuuuuu`
and the job id to `jjjjjjjj`.

Layout: `repo` is a git repository; the session starts in `repo/sub`.

- `repo/.claude/output-styles/up.md` (`upstyle`, "up v1")
- `repo/sub/.claude/output-styles/own.md` (`ownstyle`, "own v1")

Steps and files (the picker is `/config`, search "style", Output style):

1. `os-1.txt`: the picker lists `upstyle` (from the folder above the
   start folder, up to the git root) and `ownstyle`.
2. Both files edited to "v2" and `new.md` (`newstyle`) added in
   `repo/sub/.claude/output-styles`; picker reopened after 4 s:
   `os-2-after-edit.txt` still shows v1 and no `newstyle`.
3. `/reload-skills` ("Reloaded skills: 21 skills available"), picker
   reopened: `os-3-after-reload-skills.txt`, unchanged.
4. `/reload-plugins` ("Reloaded: 0 plugins · 0 skills · 9 agents ..."),
   picker reopened: `os-4-after-reload-plugins.txt`, unchanged.
5. `dup.md` (`dup`) written in both `repo/.claude/output-styles` ("dup
   from parent") and `repo/sub/.claude/output-styles` ("dup from sub"); a
   new Claude Code process: `os-5-new-session-dup.txt` shows the v2
   descriptions, `newstyle`, and `dup from sub`. The nearer folder wins,
   and the list keeps the order styles were read in (farther folder
   first, not alphabetical).

Bundle (2.1.337): `voo` memoizes the folder styles in
`outputStyleDirStyles` (cleared only by `clearLoadCaches`, a config-home
reload, and SDK/settings-sync paths `rMn`); `/reload-plugins` (`eLn`)
clears `allOutputStyles` but not `outputStyleDirStyles`; `Moo` merges
plugin, user, project (sorted by depth, `P9r`) and managed styles, later
ones replacing earlier names in place.
