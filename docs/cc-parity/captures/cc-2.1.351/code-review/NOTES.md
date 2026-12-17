# /code-review in Claude Code 2.1.351 (live, 2026-12-17)

Offline probe: 2.1.351 in tmux against a local recording stub, model
`claude-opus-5-5`, dummy key. The stub answered the review prompt with
`stub-first-*.txt` and the second look with `stub-second-list.txt` (or
"Okay.", which is no list).

- `terminal-medium-fixx.prompt.txt`: `/code-review --fixx` in a terminal
  session (medium). The user saw `∷ Unrecognized flag "--fixx"; valid:
  --fix, --comment, --include-nits, --include-pre-existing,
  --max-findings <n>|all. Reading it as part of the review target.`;
  two flags read `Unrecognized flags "--nope", "--fixx"; … Reading them
  as part of the review target.`
- `terminal-high-reused-include-nits.prompt.txt`: `/code-review
  --include-nits` (high reused, no target): the same prompt as without
  the flag; the filter is applied to the result only.
- `terminal-low-all.prompt.txt`: `/code-review low` with `--max-findings
  all` remembered.
- `print-high-reused.prompt.txt`: `claude -p "/code-review"`: no
  category paragraphs, no second look, no filter, no mistyped-flag note.
- `second-look-json-25.txt`, `second-look-lines-same-limit.txt`: the
  subagent's next input once its first list is in (medium with the usual
  limit: "25 findings in place of 10"; xhigh: "in place of 15"; a typed
  or remembered `--max-findings`: "the same as for the first"; no second
  look at max).
- `result-*.txt`: what the parent got in the task notification
  (nits and pre-existing bugs hidden unless the flags are given; a
  `security` or `review-md` category is always shown; a second look
  with no list gives the first list under "Second look didn't finish.
  Showing first-pass findings.").
- `stack-print-medium.prompt.txt`, `stack-terminal-medium.prompt.txt`
  (D347-62): `/code-review medium` with no target on branch `feat2`
  stacked on `feat1` on `main` (git-town `git-town-branch.<b>.parent`
  config, or Graphite `refs/branch-metadata/<b>` with
  `.graphite_repo_config`: the same prompt). `feat1` (its parent is the
  trunk) and a branch without stack metadata get the usual prompt. The
  terminal prompt adds the opening note and the "If a lower layer's
  defect…" sentence. The commit 4203046… is `feat1`'s tip.
