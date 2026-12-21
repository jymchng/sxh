# /code-review in Claude Code 2.1.353, against 2.1.351 (live, 2026-12-21)

Rows D352-01 (`--stack`), D352-54 (the filter under `-p`), S352-04 (the
listing). Method: that of
[../../cc-2.1.351/code-review/NOTES.md](../../cc-2.1.351/code-review/NOTES.md).

## How the captures were made

- The linux-x64 binaries of 2.1.351 and 2.1.353, offline: `env -i`, a
  fresh HOME and CLAUDE_CONFIG_DIR per run, a dummy API key,
  `ANTHROPIC_BASE_URL` on tests/parity's recording stub (`parity-stub`),
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, a dead `HTTPS_PROXY`.
  Never logged in. Model `claude-opus-5-5` unless the file name says
  another.
- `print-*.prompt.txt`: `claude -p "/code-review <args>" --model <m>
  --max-turns 1`; the file is the skill's prompt, the text of the first
  request's user message after the `<system-reminder>` blocks. The
  session's effort is high there.
- `terminal-*.prompt.txt`: the same command typed in a terminal session
  in tmux (140x50); the prompt is the forked subagent's first input.
- `reportfindings-*.prompt.txt`: a terminal session started with
  `CLAUDE_CODE_REPORT_FINDINGS=1`: the review runs in the conversation
  and reports with the ReportFindings call (the session's effort is
  medium there). Under `-p` the variable changes nothing.
- `second-look-*.txt`, `result-*.txt`: the stub answered the review with
  `stub-*.txt` (first list, then the second look's list).
  `result-stack-print-text.txt` is the output of `-p` (text; `--output-format
  json` gives the same text as `result`), `result-stack-formatted.txt`
  and `result-branches-*.txt` are the `result` of `--output-format
  stream-json --verbose`, `result-stack-terminal.txt` and
  `result-stack-both-flags.txt` the `<result>` of the parent's task
  notification.
- `reportfindings-row-*.txt|.ansi`: the screen after the stub called
  ReportFindings with `stub-reportfindings-row-*.json` (the working
  folder reads `/tmp/xxxxxxxxxxxxx/stk`).
- `composer-flags-*.txt`: the screen after typing the text of the prompt
  line, nothing sent.
- A trailing empty line in the 2.1.351 folder's `terminal-high-reused-
  include-nits`, `terminal-low-all` and `print-high-reused` prompts came
  from how those files were saved: 2.1.351 run again gives none
  (`terminal-reuse-nits.prompt.txt` here is byte-identical in 2.1.351
  and 2.1.353).

## Repositories

| Name in the files | Repository |
|---|---|
| (none), `path`, `pr`, `fix`, … | one commit on `main`, no remote |
| `stack*`, `stk-none`, `gl-*` | a clone of a bare repository: `main` (886ea41…) pushed, `origin/HEAD` set, `layer-a` (d6fd196…) on it and `layer-b` (64643e9…) on `layer-a`, both pushed, `layer-b` checked out; `gl-*`: the same with `origin` at `git@gitlab.com:grp/proj.git` |
| `stk3`, `stk3b`, `stk3a` | `main` (e821124…), `la` (4f2318d…), `lb` (742eb71…), `lc` (1b68146…), pushed; `lc`, `lb` or `la` checked out |
| `town-none` | `main`, `la`, `lb` with no remote and git-town's `git-town-branch.<b>.parent` records, `lb` checked out, no arguments |
| `onmain`, `nostack` | the stack repository with `main` checked out; the one-commit repository |

## What 2.1.353 does (2.1.351 → 2.1.353)

1. **`--stack`** is a flag (2.1.351 read it as the review target). With no
   target and a stack found, the prompt gets the section of
   `print-stack.prompt.txt` after the notes: `Review target: \`<trunk
   sha>...HEAD plus uncommitted changes\``, one `git diff <lower>...<tip>`
   per layer, `git branch -a -v --points-at <tip> …`, the attribution
   rules, the `branch` key, the order, and ` A limit … up to 30 findings
   in all.` (30 at low, high, xhigh and max, for two and three branches,
   on claude-sonnet-5 and claude-opus-5 too; the sentence is left out when
   `--max-findings` is given). With branches built on the checked-out one
   the `--points-at` paragraph ends ` It leaves out the branches built on
   the checked-out one, which \`git branch --contains HEAD\` lists.`
2. **How the stack is found** (probed with `-p`, one repository per
   case): it stands on the merge base of HEAD and the default branch
   (`origin/HEAD`; without it `origin/main`; with no remote a local
   `main` or `master`; a trunk of another name with no remote: no stack).
   Every branch tip between that commit and HEAD is a layer, bottom
   first, HEAD last (a detached HEAD too). Commits with no branch belong
   to the layer above. A branch that only `origin` has is a layer; so is
   `origin/<b>` when the local `<b>` has diverged; the remote copy of a
   branch whose local tip is in the stack is none; a tag is none; the
   default branch is none, also when it is ahead locally; two branches on
   one commit are one layer; a branch merged into the top one is a layer
   (not first-parent only). Unpushed branches count. git-town records
   change nothing. One layer or none: an ordinary review.
3. **Notes for the user** (terminal sessions only, not `-p`), after the
   level and limit notes: `(This review covers the N branches that
   \`--stack\` found.[ More branches are built on this one, and they are
   not reviewed. Check out the top one to include them.] Tell the user all
   of this in one line, with the branches' names, bottom first, at the top
   of your final reply.[ Put the JSON array, an empty one too, in a
   \`\`\`json fence under that line.])`; with a target `(\`--stack\` was
   ignored, because a target was given. To review a stack, check out its
   top branch and leave the target out. Tell the user all of this in one
   line at the top of your final reply. …)`; with no stack `(\`--stack\`
   couldn't split this branch into a stack, so this is an ordinary review.
   It needs the top branch checked out and restacked, and the branches
   beneath it fetched. …)`. With the ReportFindings call the note ends
   `… before the ReportFindings call.)`. The user sees no notice line on
   the screen for these.
4. **`--stack --comment`**: `## Posting to GitHub (--comment)` in its
   stack form (each finding on its own branch's pull request, found with
   `gh api 'repos/{owner}/{repo}/commits/<commit>/pulls' …`), or `##
   Posting to GitLab (--comment)` (one general note per branch's merge
   request, `glab api projects/:id/repository/commits/<commit>/merge_requests`)
   when the remote is on GitLab.
5. **Under `-p`** (2.1.352): on Fable and Opus 5.5 or later below max the
   prompt has the category paragraph, `Beside the list, …`, and with no
   target `Only if you could not get the diff, put this line for the user
   above the list: "Couldn't get the diff. Reviewed <what> instead."` (the
   last one under `-p` only); the second look is asked and the final list
   is filtered. No note on mistyped flags or on `--stack` under `-p`.
6. **Both include flags** (`--include-nits --include-pre-existing`):
   nothing is hidden; `-p` drops the category paragraph and `Beside the
   list` (keeping `Only if you could not get the diff…`), a terminal
   session keeps `Whatever its severity, give a security problem the
   category \`security\`: …` alone; the second look is still asked and the
   reply is passed on as written (not re-indented). The same
   security-only paragraph is in a terminal session's max review and in a
   review that reports with the ReportFindings call.
7. **`--fix` / `--comment` while findings are hidden**: `fix each
   one\ndirectly.` (no `, whatever its kind or severity`), and the prompt
   ends `The user is not shown the findings graded \`nit\` or
   \`pre_existing\`, other than those whose category is \`security\` or
   \`review-md\`. Act only on the findings that are shown. …` (`graded
   \`pre_existing\`` with `--include-nits`, `graded \`nit\`` with
   `--include-pre-existing`).
8. **Second look**: the low recipe's limit of 4 becomes 10 (`The limit
   for this list is 10 findings in place of 4.`).
9. **The formatted list** (stream-json `result`, a foreground fork):
   findings that have a `branch` are shown by branch, in the order the
   branches first appear, each under `### Branch \`<name>\`` with its own
   count line and numbering; findings without a branch come first with
   no heading; a name with a backtick is fenced with two. This holds
   without `--stack` too.
10. **The ReportFindings row** (`reportfindings-row-*.txt`): findings are
    grouped by file and branch in the order of first appearance; the
    group's heading is `<file> (branch <name>)`, or `<file>` alone for a
    finding with no branch; a long heading wraps.
11. **Mistyped flag**: the valid list is now `--fix, --comment, --stack,
    --include-nits, --include-pre-existing, --max-findings <n>|all`.
12. **The composer** (`composer-flags-*.txt`; 2.1.351 has none of it, and
    shows the full argument hint): after `/code-review ` the hint is
    `[low|medium|high|xhigh|max] [<pr#>|<branch>|<path>]` and a list of
    flags opens above the prompt, none selected; typing `-` or `--`
    selects the first and filters by prefix; Enter takes the selected
    flag. Order and words: `--include-nits` `Also show nits`,
    `--include-pre-existing` `Also show bugs already there`, `--stack`
    `Review each branch of the stack`, `--max-findings` `Set a limit: a
    number or all`, `--fix` `Apply the fixes`, `--comment` `Post findings
    on the PR` (`Post each finding on its branch's PR` once `--stack` is
    typed). A flag already typed is left out; `/review` has the same list.
13. Already in 2.1.351 and found on the way: a pull request target's
    fallback sentence reads `Some sessions have a gh with no \`pr diff\`
    command, or refuse the GraphQL request that it makes. Only if the
    command fails with an error that says so, run this in its place, alone
    too:`; the minimal recipe (claude-opus-5, medium and high) in a reply
    asks for `at most 15 findings in your final reply, one line each,
    \`file:line — severity — comment\``.
14. The local prompt has no sentence on errors that a compiler or type
    checker would catch (the 2.1.353 changelog item is the hosted Code
    Review): no prompt of the cases here changed in that way.
