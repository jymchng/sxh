# Which folders Claude Code 2.1.346 loads and watches (OWN-064)

Live probe, 2026-12-15, `claude` 2.1.346 in `tmux -S <private socket>`
(120x40), `HOME` and `CLAUDE_CONFIG_DIR` set to a throw-away tree
(`<P>` = `/home/uuuuuuuuu/.claude/jobs/jjjjjjjj/tmp/p`, home path and job
id scrubbed to same-length placeholders; `HOME=<P>`, config `<P>/cfg`),
onboarded state with a dummy API key approved, `ANTHROPIC_BASE_URL` at a
closed local port (no model call was needed), `--debug-file`, the trust
prompt answered "Yes, I trust this folder". The `debug-*.txt` files are the
`Loading skills from`, `Loaded … skills`, `Watching for changes`, `now
watching` and `Detected skill change` lines of each run.

The tree:

- `<P>/x/a/b/.claude/skills/cwdskill`, `<P>/x/.claude/skills/upskill`,
  `<P>/.claude/skills/homeskill` (no git repository anywhere);
- `<P>/repo`: `git init`, one empty commit, `git worktree add ../wt -b wtb`;
  then, untracked (so the worktree does not get them):
  `repo/.claude/skills/mainskill`, `repo/.claude/commands/maincmd.md`,
  `repo/.claude/agents/mainagent.md`; `<P>/wt` has no `.claude` folder;
  `repo/sub` an empty subfolder.

## Outside a repository (`debug-nongit.txt`, started in `x/a/b`)

- `project=[<P>/x/a/b/.claude/skills, <P>/x/.claude/skills]`: the
  folders from the start folder up to the home folder; the home folder's
  own `.claude/skills` (`homeskill`) is not read (getProjectDirsUpToHome
  stops before `$HOME`).
- `Watching for changes in skill/command directories:
  <P>/x/a/b/.claude/skills...`: only the start folder's; `x/.claude/skills`
  is loaded but not watched.

## A git worktree without its own `.claude/skills` (`debug-wt.txt`, started in `wt`)

- `project=[<P>/repo/.claude/skills]`: the main checkout's skills load.
- `/main` lists `/maincmd  Main cmd (project)` and `/mainskill  Main
  checkout skill (project)` (`wt-menu-main.txt`); `@mainag` lists
  `* mainagent (agent)   Main checkout agent` and the file
  (`wt-mention-agent.txt`): the main checkout's commands and agents load
  too.
- `Watching for changes in skill/command directories:
  <P>/repo/.claude/skills...`: the main checkout's skills folder only, not
  its commands or agents folder.
- Editing `repo/.claude/commands/maincmd.md` (description `Main cmd
  EDITED`) and `repo/.claude/agents/mainagent.md` (`Main agent EDITED`):
  no `Detected skill change`; 6 s later `/main` and `@mainag` still show
  the old descriptions (`wt-menu-after-cmd-edit.txt`,
  `wt-mention-after-agent-edit.txt`).
- Then a new skill `repo/.claude/skills/mainnew`: `Detected skill change:
  …/repo/.claude/skills/mainnew/SKILL.md`, and `/main` lists `/mainnew`
  and `Main cmd EDITED`, `@mainag` `Main agent EDITED`
  (`wt-menu-after-skill-add.txt`, `wt-mention-after-skill-add.txt`): a
  watched change reloads the commands and the agents, the unwatched
  folders' edits included (reloadCommandsAndAgents).

## A subfolder of the repository (`debug-sub.txt`, `debug-sub2.txt`, started in `repo/sub`)

- `project=[<P>/repo/.claude/skills]`: the repository root's skills load
  (the walk stops at the git root); no watcher line in the first run: none
  of the folders of the watch list existed (no user skills, commands or
  agents folder; no `repo/sub/.claude/skills`, `commands`, `agents`).
- Second run with `repo/sub/.claude/agents/mainagent.md` (`Sub folder
  agent`) beside the root's `mainagent` (`Main agent EDITED`): `@mainag`
  lists `Sub folder agent` (`sub-agent-precedence.txt`): the nearest
  folder wins. `Watching for changes in skill/command directories:
  <P>/repo/sub/.claude/agents...`: the start folder's agents folder is
  watched.
- `mkdir <P>/cfg/agents` (empty) and keystrokes: no `now watching` line.
  A file `useragent.md` written in it, then keystrokes: `[skills] now
  watching skill/command directories: <P>/repo/sub/.claude/agents,
  <P>/cfg/agents` and `Detected skill change: <P>/cfg/agents` (the folder's
  path), and `@useragen` lists `* useragent (agent)   User agent live`
  (`sub-useragent-live.txt`): the user's agents folder joins the watch
  once it has a file, and the `@` list follows.
