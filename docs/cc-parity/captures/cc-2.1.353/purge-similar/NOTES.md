# `claude purge` and a project with a similar path, 2.1.351 and 2.1.352 (D352-22)

Made 2026-12-20, offline (`env -i`, scratch HOME and CLAUDE_CONFIG_DIR,
stdin not a terminal, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, dead
proxy). `<B>` is a scratch folder; projects `<B>/my-app` and `<B>/my_app`
share the project folder `<P>/-…-my-app` (both names sanitise to it). It
held `1111….jsonl` (one record, `cwd` `<B>/my-app`) with a folder
`1111…/subagents/`, `2222….jsonl` (`cwd` `<B>/my_app`) with
`2222…/tool-results/a.txt`, and `memory/MEMORY.md`. `.claude.json` listed
both projects.

`claude purge --dry-run <B>/my-app` and `claude purge --yes <B>/my-app`:

- 2.1.351: the plan lists the folder and the config entry; the run deletes
  the whole folder, the other project's session included.
- 2.1.352: the same plan and the same two "Deleted" lines, with three new
  lines after "Transcripts may stay for any git worktrees …":

      Sessions stay for a folder with a similar name: <B>/my_app
        The memory/ in the plan above may include that folder's notes.
        If that's this project's old path, run `claude purge <path>` for it too.

  After the run the folder is still there and holds only the other
  project's `2222….jsonl` and `2222…/tool-results/a.txt`; `1111….jsonl`,
  `1111…/` and `memory/` are gone (the shared memory is deleted, as the
  changelog says). Exit status 0, `Purged 2 items for <B>/my-app.`
  A session belongs to the folder its transcript's first `cwd` names.
