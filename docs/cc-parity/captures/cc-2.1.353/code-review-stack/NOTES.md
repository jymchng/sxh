# `/code-review --stack` and `/code-review` under `-p`, 2.1.351 and 2.1.352 (D352-01, D352-78)

Made 2026-12-20, offline: `claude -p "/code-review …"`, `env -i`, scratch
HOME, dummy API key, tests/parity's stub (answers `done`),
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, dead proxy; model
claude-opus-5-5 (the default), no effort given. The files are the texts of
the request's messages (system prompt and tools left out). Repositories:
`d/main` (one commit on one branch, no remote) and `d/stk` (a clone of a
bare `stk.git`; `main` pushed, `origin/HEAD` set; branch `layer-a` on
`main` and `layer-b` on `layer-a`, both pushed; `layer-b` checked out).

| File | What |
|---|---|
| 01-p-code-review-stack-2.1.352.txt | the whole request of `-p "/code-review --stack"` in `d/stk` |
| 02-stack-vs-plain-2.1.352.diff | `/code-review` against `/code-review --stack` in `d/stk`: `--stack` adds one section after the first paragraph group: `Review target: \`<base sha>...HEAD plus uncommitted changes\``, "The change is a stack of 2 branches, …", one numbered `git diff <lower>...<upper>` per layer (bottom first), the `git branch -a -v --points-at <tip> --points-at <tip>` command, the attribution rules, the `branch` key, "If you start subagents, …", the order and the limit ("up to 30 findings in all" at this level), and the fix rules |
| 03-p-code-review-351-vs-352.diff | `-p "/code-review"` in `d/main`, 2.1.351 against 2.1.352: under `-p` 2.1.352 adds the `security` / `review-md` category paragraph and the "Beside the list, …" / "Only if you could not get the diff, …" lines (2.1.351 sent them in terminal sessions only); the skill listing's code-review line gains ` On Fable and on Opus 5.5 or later, at every level but max, nits and bugs that predate the change are left out unless you pass --include-nits or --include-pre-existing.` (terminal-only in 2.1.351) and, new, ` Pass --stack when asked to review a whole stack of branches.`; the update-config line gains `, auto mode ("what does auto mode approve", "where do I manage approvals")` |
| 04-stack-comment-vs-stack-2.1.352.diff | `--stack --comment` against `--stack`: the section `## Posting to GitHub (--comment)` in its stack form (each finding on its own branch's pull request, found with `gh api 'repos/{owner}/{repo}/commits/<commit>/pulls' …`), and the filter's closing paragraph |

Other observations:
- In `d/main` (no branch beneath the checked-out one) `-p "/code-review --stack"` sends the same request as `-p "/code-review"` in 2.1.352: with no stack found the flag adds nothing.
- 2.1.351 takes `--stack` as a review target (`Review target: \`--stack\`` and the read-in-place rules).
- The stack is found from the local branches between the remote's default branch and HEAD: each branch tip on that line is a layer.
