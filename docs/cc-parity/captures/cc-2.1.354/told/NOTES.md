# What Claude Code 2.1.354 tells its models (OWN-112, 2026-12-22/23)

Every request of about 400 offline runs, for the comparison of whole
texts with sxh. Each file has the runs of one scenario (`=== <run>`,
`.text` is `-p`, `.tui` a terminal), each conversation of a run
(`--- <model>, <n> request(s); tools`), and the texts of its last
request, which has all the earlier ones.

How they were made: `env -i`, a new `HOME` and `CLAUDE_CONFIG_DIR` for
each run, a dummy API key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`, whose rules give the answers), `HTTPS_PROXY` on a
dead port, no login; terminal runs in tmux on a private socket. The
binary is the npm package `@anthropic-ai/claude-code-linux-x64` 2.1.354
(the automatic updater had removed the installed one). The user name is
a placeholder of the same length, `$RUN` the folder of the run.
A text that stands in an earlier run is `[as in <file>, <run>: …]`,
paragraphs repeated in a file are `[…]`, long ones are cut
(`[… n characters …]`). The requests of auto mode's own check are left
out.

The scenarios sxh matches are in `tests/parity/told/` with Claude Code's
texts in `tests/parity/testdata/told/`; `TestTold` compares them block by
block in CI (`scripts/parity/run.sh --told` records them again).

| Files | What they show |
|---|---|
| xmodel, xenv, xgit, xtools, yeff | system prompt, environment, git status, tools and effort by model and switch |
| zsys, zdis, zhk, zhl, zsi | flags on the system prompt; moved sections; later turns and compaction |
| xsub, zro, zidle, zmsg, zsend, zm* (agent-messages) | subagents: first request, roster, messages, notices, tools used |
| zfe, zff, zfi, zfj, zfk, zfl, zfm, zfw (forwarded-words) | the user's words handed to subagents in auto mode; preloaded skills; SubagentHandback |
| zfgagent, zfgbash, zfgmon*, zfh* | foreground agents and the background work they leave |
| xskill, yskill, xslash, zst, zsk*, zpa | skills and slash commands, by who calls them and in which mode |
| zrv, zrw (review-fix) | `/code-review --fix`: the second look |
| yfiles, zedit, zview, zinst, yinstr, zextra, zstrict, zsig | results of the file tools and Bash; validation; instruction files |
| wpre, yhook, zwt | what hooks add; worktrees made by hooks |
| *slow* | the note about slow commands |
| zab, zbp, zbq, zbr, zbt | notices of auto mode and of bypass permissions, and leaving them |
| zpr, zquiet | output style reminders; the silence note |
| zun, wsearch, ztl, ztm | tools turned off; tool search and "Tool loaded." |
| zwf, zwg | the Workflow tool: refusals and `args` |
| zgg, zgh, zgi | Glob and Grep: patterns, globs, modes and refusals |
| zts | TaskStop for every kind of task |
| zhm, zhk2 | the small model behind a base URL |

The facts are in `docs/cc-parity/knowledge/` (lines marked OWN-112).
