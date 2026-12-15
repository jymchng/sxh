# Live skill reload and conditional skills, Claude Code 2.1.346 (OWN-063)

Live probe, 2026-12-15, 120x40 `tmux -S <private socket>`, a throw-away
`CLAUDE_CONFIG_DIR` (onboarded state, dummy API key approved), a local
recording stub as `ANTHROPIC_BASE_URL` (no model call was needed),
`--debug-file`. The scratch folder is shown as
`/tmp/xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx/probe` and the home folder as
`/home/uuuuuuuuu` (same lengths). Workspace `ws` trusted at the prompt.
Start state: user skill `alpha` (`<config>/skills/alpha/SKILL.md`), project
skill `condy` with `paths: ["**/*.go"]` (`ws/.claude/skills/condy`), and
`ws/main.go`; no `commands` folder.

## Conditional (`paths:`) skills

- `/cond` in the `/` menu lists no `condy` row (`menu-cond-hidden.txt`);
  `/alp` lists `/alpha  Alpha skill desc (user)` (`menu-alp.txt`).
- Typed `/condy x` + Enter: `∷ Unknown command: /condy. Did you mean /copy?`
  and `∷ Args from unknown skill: x` (`typed-condy-unknown.txt`).
- `/skills` shows `1 skill` (alpha only) (`skills-dialog-cond-hidden.txt`).
- Debug: `[skills] 1 conditional skills stored (activated when matching files
  are touched)`, `Loaded 3 unique skills (2 unconditional, 1 conditional, …)`.

## The skill watcher

- Debug at start: `Watching for changes in skill/command directories:
  <config>/skills, ws/.claude/skills...` (only the folders that exist).
- New user skill `beta` written at 07:05:33.696 local: `Detected skill change:
  …/skills/beta/SKILL.md` at 06:05:36.407Z, reload done 06:05:36.719Z; the open
  `/bet` menu showed `/beta  Beta created live (user)` within ~3 s
  (`menu-beta-live.txt`). No restart, no `/reload-skills`.
- A `commands` folder created while running (`<config>/commands/gamma.md`):
  `[skills] now watching skill/command directories: <config>/skills,
  ws/.claude/skills, <config>/commands` and `Detected skill change:
  <config>/commands` (the folder itself) about 1 s later, on the next
  keystroke; `/gam` listed `/gamma  Gamma command new dir (user)`.
- Editing `alpha`'s description: the menu row changed to `Alpha EDITED desc
  (user)` (`menu-alpha-edited.txt`); `rm -r skills/beta`: `/bet` answers
  `No commands match "/bet"` (`menu-beta-removed.txt`); each was one
  `Detected skill change: <file>` line.

## A ConfigChange hook that blocks

- Settings: `hooks.ConfigChange[{matcher: "skills", hooks: [{command: "cat >>
  log; …; exit 2"}]}]`, then Claude Code started again.
- New skill `delta`: one hook run with `{"hook_event_name":"ConfigChange",
  "source":"skills","file_path":"…/skills/delta/SKILL.md", session_id,
  transcript_path, cwd}`; debug `ConfigChange hook blocked skill reload (1
  paths)`; `/del` lists no `delta` (`menu-delta-blocked.txt`); nothing shown
  in the transcript (the hook's stderr is not displayed).
- `/reload-skills` then: `Reloaded skills: 16 skills available (1 added).` and
  `/del` lists `/delta  Delta while blocked (user)`; the hook did not run
  again (`reload-skills-after-block.txt`, `debug-excerpt-blocked-run.txt`).
