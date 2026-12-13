# /code-review, /simplify and ReportFindings (Claude Code 2.1.337)

Owner decision 2026-12-08: sxh implements Claude Code's `ReportFindings`
tool and its bundled `/code-review` (alias `/review`) and `/simplify`
skills as Claude Code 2.1.337 has them. This note records what Claude
Code does, where in its bundle, and where sxh does the same.

Sources: the 2.1.337 bundle (offsets below are into the extracted
`bundle.js`), live captures of `claude` 2.1.337 through
`scripts/cc-capture-proxy.py` (gateway model `gpt-6-luna`, isolated
`CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`), and tmux
screens of its TUI at 120 and 44 columns.

## ReportFindings

| Aspect | Claude Code (offset) | sxh |
|---|---|---|
| Name, description, input schema | `$P`, `HNa` (10987701); `qZi`, `iVl` (23640470) | `internal/tools/ccdefs/tools.json`, `builtin/reportfindings.go` |
| Offered | base set, deferred only with `tengu_shiny_stardust` (default off; 8339991) | main sessions, not deferred |
| Subagents | never in an agent's tools (captured general-purpose fork: Agent, Bash, Edit, Read, Skill, ToolSearch, Write) | `application/reportfindings.go`: no tool for `KindSubagent` |
| Read-only, concurrency-safe, no prompt | `isReadOnly`, `isConcurrencySafe` (23762940) | `EffectRead` |
| Result | `"No findings reported."` / `"N finding(s) reported."`; data `{count, level, findings}` | same |
| Classifier / summary | `toAutoClassifierInput`: `"N findings"` | `Summary` |
| Input validation | zod (`Le` strict object; `u` finding objects drop unknown keys) and the formatter `bW` (12156551) | `parseReportFindings`, `formatInputIssues`; goldens produced by zod 4 and the bundle's `bW` |
| Tool line | `userFacingName` "Code review", `renderToolUseMessage` `${level??"review"} · N finding(s)` | `transcript/tool_reportfindings.go` |
| Card | `Zw`/`eS`/`Da`/`Ba`/`ja` (32224772) | same file; goldens from the 120- and 44-column screens and ctrl+o |
| Activity verbs | `["Reporting","Reported","report"]`, "review findings" (41458396) | sxh has no activity-verb table for any tool: nothing to port |

The card: findings grouped by file (file in the suggestion colour, under
`⎿`); each row at indent 7 with gaps of one cell: the dot (red
CONFIRMED, yellow PLAUSIBLE, plain otherwise) or a green `✓` for
`outcome: fixed`; the line right-aligned in the suggestion colour; the
severity tag `[important]` (error colour) or `[pre-existing]`/`[nit]`
(dim) while the finding has no outcome or is `skipped`; `[category]` dim
in a column of at most 24 cells, broken inside it; the summary with a dim
` [skipped]` or ` [no change needed]`. The summary column is
`cols − 14 − (line+1) − (tag+1) − (category+1)`; below 16 cells each
finding is one wrapped line of width `cols − 12`. ctrl+o adds the failure
scenario, dim, at indent 9. No findings: the header alone. Wrapping is
wrap-ansi's (`hard: true`): a word longer than a line breaks where that
takes fewer lines.

## /code-review

Registration `Ko` (24456211): name `code-review`, alias `review`,
`menuDescription` "Review the current diff or a PR for bugs",
`argumentHint` `Ii`, `description` `Ai` and `whenToUse` `xi` without the
ultra parts (`BNn()` is false outside claude.ai: no cloud review).
`internal/codereview/codereview.go` holds these texts.

| Step | Claude Code | sxh |
|---|---|---|
| Arguments | `Ne`: level first (`TV`, `med`), `--fix`, `--comment`, `--post`, `--no-post`, `--max-findings` (`Bo`), `ultra`, unrecognized level (`Ei`) | `ParseArgs` |
| Level | `Vo`: typed, else typed last (`codeReviewLastEffort`), else the session's effort, `S$` to high | `Args.Level`; the session's effective effort, high when it has none |
| Findings limit | `qo`: typed, else typed last (`codeReviewLastMaxFindings`), capped at 32 with ReportFindings or `o5-bmin` | `findingsLimit` |
| Recipe | cells `te` per family (default, claude-sonnet-5, claude-opus-4-8, claude-opus-5) and level; templates `at`, `bo`, `ko`, `Co`, `lt`, `Ao`, `xo`, `Po`, `ni`, `No`, `dt`, output contracts `yo`/`wo` | `templates.go` |
| Prompt | `Ri` (24448308): preamble `Di`, limit notice, target and `bi` PR/MR section, finder budget `Pi` (git diff --numstat), cell, level line, REVIEW.md, `--comment` (`mi`, `fi`), `--fix` (`ki`), `gi` | `Prompt` |
| Mode | `pt` (24436276): ReportFindings in the conversation with `CLAUDE_CODE_REPORT_FINDINGS` (`spawn`); else the text recipe in a forked subagent; `offer`/`message` are claude.ai and desktop only | `Env.Mode`; `SXH_REPORT_FINDINGS` |
| Context | `getContext`: inline with a mode, else fork | `renderBundled` (`fork`), `loadBundled` |
| Effort | `getEffort` `ut(family, level)` (Sonnet 5 low runs at medium), `getDefaultEffort` `Ho` | `Effort` |
| Typed arguments | `onUserTypedArgs`: keeps the level and limit in `~/.claude.json`, returns the notice | `CodeReviewRemember` (`~/.sxh.json`), `Notice` |
| Fork result | `formatForegroundForkResult` `io`/`XKl` (24281554) for a foreground fork | `FormatForkResult`, `skills.run` `result` |
| Fork name | `allocateName`: `code-review`, `code-review-2`, … | `FreeSubagentName` |

Goldens (`internal/codereview/testdata`): 18 prompts captured from
`claude`, and 3360 prompts, 1120 notices and default efforts, the fork
result formatter and `/simplify` produced by running the bundle's own
code (the code-review chunk, offsets 51161–108674 of the chunk) over the
matrix of the four families, 35 argument lines, both modes, with and
without the Agent tool, four remembered states and three remotes.

The TUI, as captured:

```
❯ /code-review
∷ Reusing low effort, the level you typed last time. Type a level like `/code-review high` to change it.
  Reporting up to 2 findings, the limit you set last time with `--max-findings`. Pass `--max-findings default`
  to go back to the usual limit.
  ⎿  Running in the background as @code-review-2
```

The notice is a system notice under the command line (sxh: `notice` on
the command turn's line or on the forked run's `local_command` record);
the model never sees it.

## /simplify

`Nn`: `argumentHint` `[<target>]`, the description and menu line in
`codereview/simplify.go`; inline; prompt `Review target: \`t\`` then `_a`
(Agent available) or `xa`.

## /security-review

Claude Code's built-in prompt command `r4n` (`n4n`, `type: "prompt"`,
`source: "builtin"`, no gate, model-invocable: `Mbe` lists built-in
prompt commands to the Skill tool). Description "Complete a security
review of the pending changes on the current branch", progress message
"analyzing code changes for security risks" (not shown for a built-in
command's line). The template `Ggs` (frontmatter `allowed-tools`: `Wgs`
— `Bash(…)`/`PowerShell(…)` of `git diff *`, `git status *`, `git log
*`, `git show *`, `git remote show *` — then `Read, Glob, Grep, LS,
Task`) is parsed (`Ld`), its four `!\`git …\`` expansions run with the
allowed-tools as a permission layer (`Fft`), and `zgs` ("Your final
reply must contain the markdown report and nothing else.") is appended;
the closing tip that may replace `zgs` is a GrowthBook-gated plugin
advertisement (`security_review_tip`), off by default. Outside a git
repository the prompt is "Tell the user: /security-review needs to run
inside a git repository, …". sxh: `internal/codereview/security.go`
(golden `testdata/security-review.cc2.1.337.md`), listed with the bundled
skills after `/simplify`.

## REVIEW.md

Claude Code reads the maintainers' REVIEW.md from the default branch
(`findReviewMd` nxc and `reviewMdSection` oxc, the chunk Ri imports when
`tengu_floating_flame` is on, its default). sxh's
`codereview.ReviewMDSection` (`internal/codereview/reviewmd.go`) does the
same at the same place of the prompt:

- Not followed, with the reason, when the session does not load the
  project's settings, the folder is untrusted, git cannot say where the
  repository keeps its data, the session started in another repository,
  or the repository is younger than the session (birth time of the common
  git directory; sxh compares it with the session's creation time, Claude
  Code with its process start), but only when the work tree has a
  REVIEW.md file.
- `origin/HEAD` must be known; the root REVIEW.md (or its first case
  variant) of that commit is read with `git cat-file --batch`; a symbolic
  link or a Read deny rule of the user's, managed or command line settings
  stops it; a copy only on HEAD is reported as not merged.
- Up to 8 "@" files directly beside it (names of letters, digits, `.`,
  `_`, `-`), under 150,000 bytes in all plus 150,000 shared with folder
  files; past the limit they only add checks.
- Folder REVIEW.md files (`git diff --raw` of the empty tree against the
  default branch, `:(top,glob)*/**/REVIEW.md`, skipping vendor, test,
  fixture and similar folders) count for the folders a range changes, at
  most 64, ranked by changed files; a target that is no range reads none.
- The section lists the `git show` commands (cut into `head -c`/`tail -c`
  pieces of the shell output limit less 2000) and Claude Code's rules for
  the finders and for the final choice, with the line the review must
  print ("Followed REVIEW.md from the default branch at <commit>." or
  "REVIEW.md wasn't followed: …").
- A PR URL target counts only when it names the origin repository.

Goldens: 28 scenarios (`testdata/reviewmd_golden.json`) produced by
running Claude Code's own nxc and oxc over fixture repositories that
`reviewmd_test.go` rebuilds with fixed dates.

The `/` menu labels a row found through an alias, as Claude Code does:
`/rev` lists `/code-review (review)`, `/rese` lists `/clear (reset)`.

## Claude Code 2.1.346 (gap wave P3, 2026-12-13)

Live captures of 66 prompts
([captures/cc-2.1.346/code-review](captures/cc-2.1.346/code-review/NOTES.md);
fixture `testdata/captures-2.1.346.json`, `TestPromptsOfClaudeCode346`):

- `claude-sonnet-5` and `claude-opus-4-8` run the default recipes; their
  own are gone from the binary. `claude-opus-5` keeps the minimal prompt
  at medium and high and runs the default ones at low, xhigh and max
  (`cells`). The templates of the removed recipes stay in `templates.go`
  unused by the table; the goldens of 2.1.337 and 2.1.339 are compared
  for the recipes that did not change.
- A target that is not a pull or merge request, in a review without
  `--fix`, gets the read-in-place section (`targetInPlace`), followed by
  the paths of the Read deny rules in effect (`readDenyNote`,
  `Env.ReadDenyPaths`, `Services.readDenyPaths`).
- The description of the skill says "(plus, from medium up on most
  models, broken CLAUDE.md rules; for cleanups, see /simplify)".

## Not in scope

`/security-review`, also bundled in Claude Code 2.1.337, is not part of
this decision.
