# rm and rmdir on paths with ../ (Claude Code 2.1.358, 2026-12-30)

Made with `parity-run -scenarios <folder of scenario.json>` against the
parity stub: `-p`, stream-json, `--permission-mode bypassPermissions`, one
Bash command a step. The workspace is `ws`, the home folder `home` beside
it. `results.txt` lists each command with what Claude Code did: `run`, or
`ask` (refused in `-p` with "requires explicit approval"). `rmdir` stands
in for `rm -rf` on folders that matter: they are not empty, so it fails
without harm. A failed `rmdir` counts as `run`.

- The shell's directory carries over between the steps of a run: after a
  `cd sub && …` that was allowed, the next command starts in `ws/sub`. In
  q134x2 the two `cd sub/deep` lines therefore fail at the `cd`.
- In q134add `../lib` is a folder given with `--add-dir ../lib`.
- With `--allowedTools Bash` instead of bypass mode (default and
  acceptEdits) the critical paths ask with the same texts, and the others
  ask as writes outside the working directories.

Texts, after "Dangerous rmdir operation detected: '<absolute path>'" and an
empty line, each followed by "This requires explicit approval and cannot be
auto-allowed by permission rules.":

- "This command would remove a workspace directory (the working directory, an additional working directory, or one of their parent directories)."
- "This command would remove a critical system directory." (home, /tmp)
- "This command's removal target cannot be statically resolved to a directory." (`../*`, `../zz/*`)
- "Claude Code can't follow the directory changes in this command, so it can't tell what that target would remove." (`cd sub && rmdir ..`)

Second round, the same day and setup, one result a command:

- `removals.json`: relative targets again, each command after a
  `cd {{ws}}`, so that all start in the workspace.
- `wrapped.json`: `rmdir ~` behind other commands and constructs.
- `folders.json`: the folder the command after a `cd` starts in
  (`{{dir}}/ws` is the workspace), after successes and failures.
- `wrapper.json`: `set -e`, `set -x`, traps and syntax errors.

`run` in the last line of "cd .. && rmdir *" is Claude Code's general
refusal of several operations, not its check of removals. Not probed:
targets that are an unset variable and a slash (`$X/`).

Third round, in a run folder outside any `.claude` folder (below one,
Claude Code calls every file sensitive), default mode with `Bash` allowed:

- `texts.json`: the refusals of critical removals under `-p`.
- `asks.json`: the `can_use_tool` requests for the same commands in SDK
  mode, each denied.
- `files.json`: empty files and similar names (acceptEdits).
