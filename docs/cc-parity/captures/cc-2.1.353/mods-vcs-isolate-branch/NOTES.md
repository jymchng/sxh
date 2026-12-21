# vcs.isolate: the answer's `branch` told to the agent (2.1.353)

Made on 2026-12-21 with the parity runner (`parity-run -cc <binary>
-scenarios <dir> -run '^vi\.'`), offline against its scripted model, with
`scenario.json`: a `--plugin-dir` mod whose `vcs.isolate` hook answers
`{ path: "/var/tmp/cc353/c2/copies/<name>", vcs: "acme", branch:
"feat/acme-7" }`, in a folder that is no Git repository; the model's first
step calls `Agent` with `isolation: "worktree"`.

- `agent-first-message-2.1.353.txt`: the text blocks of the agent's first
  user message (long ones cut). 2.1.353 adds a last block
  `Note: the worktree you were started in was already given acme branch or label "feat/acme-7".`
- 2.1.351 with the same scenario sends no such block (0 hits of
  `already given` in its requests); the agent's folder is the mod's copy in
  both.
- The agent's environment block in both: `Primary working directory:
  <copy>`, `Is a git repository: false`, `Additional working directories:`
  with the copy again; no "isolated copy" line.
- `"modules": "./mod.mjs"` (a string, not a list) loads no module: the Agent
  call then fails with `Cannot create agent worktree: not in a git
  repository and no WorktreeCreate hooks are configured. Configure
  WorktreeCreate/WorktreeRemove hooks in settings.json to use worktree
  isolation with other VCS systems. A mod that hooks vcs.isolate can also
  work, if mods can run here and it loads.`

Not captured: the `ui.offer` of a prompt suggestion (a `ui.offer` hook
heard nothing in a one-turn terminal run), so its `id` is still unknown.
