# `@` suggestions outside cwd (14:363), Claude Code 2.1.346

Live probe, 2026-12-13. Project `/tmp/probe/proj` (not a git repo, one file
`inside.txt`), a file `/tmp/probe/outside/zzoutside.txt`, user skills under the
config dir `/tmp/probe/home/.claude/skills/` (HOME is /tmp/probe/home, so these
rows show absolute, not `~`). Each `qN.txt` ends with its query.

- Plain fuzzy queries search the project files **plus the config markdown files**
  (2.1.337 code: index = project files + `Qmd=["commands","agents","output-styles",
  "skills","workflows","routines"]` files of user/project/managed scope, and their
  parent directories). Rows: `+ /tmp/probe/home/.claude/skills/zzprobe/` and
  `+ /tmp/probe/home/.claude/skills/zzprobe/SKILL.md` for `@zzprobe` (q1), `@SKILL` (q3,
  q11), `@skills/` (q12), `@.claude`; `@~/` (q5) fuzzy-lists the same config rows.
- An arbitrary file outside cwd is not offered: `@zzout` gives nothing (q2).
- In the first session only the `zzprobe` skill's rows showed although `help`,
  `cost`, `clear` existed; in a later session `clear`, `cost`, `exit`, `zzother`,
  `zzprobe` showed (q11, q12; at most 5 rows fit). Not explained.
- Path forms complete directories, without the `+` marker and with a `❯` pointer:
  `@~/.claude/sk` → `~/.claude/skills/` (q6); `@../` → `../bin/ ../home/ ../outside/
  ../proj/ ../stub.log` (q7); `@../outside/zz` → `../outside/zzoutside.txt` (q8);
  `@/tmp/probe/outs` → `/tmp/probe/outside/` (q9).
- Bare `@` lists project files (`+ inside.txt`) then agents (`* claude (agent)  …`) (q10).
