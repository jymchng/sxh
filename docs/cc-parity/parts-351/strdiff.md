# Part: strdiff — string-table diff 2.1.346 → 2.1.351

Agent: strdiff (2026-12-17). Method of
[strings-2.1.341-2.1.346.md](../strings-2.1.341-2.1.346.md): unique runs;
sentences, not strings; pairing; filter; names; every row verified as an
exact substring of both bundles. Script: `scripts/parity/sentences.py`
(`extract` streams one bundle at a time and keeps only the sentence and
name sets; `diff` pairs, filters and tags each new sentence with the
first of 347/348/349 that holds it). Attribution of every row was then
checked with `grep -F -o` over all five bundles (bundle-2.1.346, 347,
348, 349, 351). Two live `-p` captures (2.1.346 and 2.1.351, offline
recording stub, dummy key, `NO_PROXY=127.0.0.1`, one scripted ToolSearch
`select:` of the 11 deferred tools) give the exact tool texts the model
is sent.

**Result.** Beyond the changelog, the model-visible changes are: a new
`# Working as a subagent` system-prompt section (349), CLAUDE.md changes
sent as line diffs (347), a compaction refill limit and a compaction
prompt sentence (347), a new `/btw` prompt that lets the side question
read files (347), a reminder for a message that waited behind a Stop
(348), a Read text change for PDFs (347) and a PDF text-extraction
warning (349), a background-command exit-code note (349), a
`ScheduleWakeup` refusal in subagents (347), and a gated `SwitchModel`
tool (349). **2.1.351 adds no new text**: its 23 "new" prose lines are
all glued fragments of sentences that exist in 2.1.346. Of the
16 non-changelog terminal rows, **12 gap**, 1 matching, 3 unknown; the
other rows are changelog items (named, short) or n.a.

## Counts

| Stage | 2.1.346 | 2.1.351 |
|---|---|---|
| Unique printable runs | 4,285,293 | 4,435,118 |
| Unique sentences (5+ words) | 30,775 | 31,749 |
| Only in this version | 1,902 | 2,876 |
| Of those, paired as an edit (ratio 0.5+) | 1,249 pairs | |
| Unpaired (removed / new text) | 872 | 1,627 |
| Prose (6+ words, 75% letters) | 768 | 1,496 |
| After dropping the n.a. groups | 663 | 1,363 |
| New sentences by first version (all / filtered prose) | | 347: 1,447 / 687; 348: 611 / 295; 349: 750 / 358; 351: 68 / 23 |
| Rows below (verified in all five bundles) | | 39 |

Intermediate sets: 2.1.347 4,383,583 runs / 31,271 sentences; 2.1.348
4,414,472 / 31,509; 2.1.349 4,434,053 / 31,758.

Status of the rows (sxh dev 1eadb1b8): **gap 14** (12 not in the
changelog, 2 that add a changelog item's text to a tool description:
S348-04, S349-05), **matching 1**, **unknown 3**, **changelog only 12**
(named, triaged by the cl347/cl348/cl349 agents), **n.a. 9** (S351-01
included: nothing new in 2.1.351).

Environment names (prefix-split `CLAUDE_*`/`ANTHROPIC_*` runs, each
candidate searched as an exact substring): **24 new, 6 gone**; only two
are user-facing and both are changelog items (`CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP`
348, `CLAUDE_CODE_WEB_SEARCH_MODEL` 349); the rest appear only in the
env allowlist table (S347-12, S348-11, S349-13). New tool name:
`SwitchModel` (349). No new hook event, keybinding action or slash
command name was found as a standalone string (the token diffs of
`/x`, `--flag`, `a:b` and PascalCase names are minifier noise; every
clean candidate exists in 2.1.346).

## Rows

Triage: **not in changelog** = found only by this diff; **cl34x** = the
text of a changelog item (other agents triage it). Evidence counts are
`grep -F -o` hits per bundle (346/347/348/349/351).

| ID | Item (shortened) | Area | Triage | Claude Code evidence | sxh (dev 1eadb1b8) |
|---|---|---|---|---|---|
| S347-01 | Changed CLAUDE.md / instruction files sent as a line diff instead of whole | P3 prompts | not in changelog | "These instruction files changed. The file below isn't repeated in full. Start from its latest full copy among these instruction files, not in a tool's output, then apply each list of changes sent since that copy, in order… [skipped] stands for lines that are still in the file… Lines under [removed] were deleted… Lines under [added] are new." 0/1/1/1/1 | **gap**: no delta form (grep `instruction files changed`: none; internal/instructions). Whether it is on by default needs a live probe (edit CLAUDE.md between two turns against the stub) |
| S347-02 | Compaction refill limit | P4 sessions | not in changelog | "The context filled up again within 3 replies of the compaction before this one. If that came from a large file or a long output, read it in parts (with offset and limit, or a search) and keep outputs short. After 3 such refills in a row the turn is stopped." 0/1/1/1/1 | **gap**: no refill counter or text (internal/history, grep `filled up again`: none) |
| S347-03 | Compaction prompt: a new summary replaces earlier ones | P3 prompts | not in changelog | "This summary takes the place of any such earlier summary, which the next context cannot see either: carry over what is still needed from it." 0/1/1/1/1 (the voice-call paragraph before it is n.a.) | **gap** (internal/ccprompt compaction prompt; grep: none) |
| S347-04 | `/btw` side question: a separate instance that may read files | P4/P6 | not in changelog | "This is a side question from the user. You are a separate instance, answering beside the conversation above. That conversation carries on by itself… - Unless you were told here that you have no tools, you can read and search files in the working folders, with the file tools or with shell commands such as grep, find, ls and cat. Nothing else runs here, git included. - Look only where the answer needs it, then answer directly and briefly. - If the user asks for a change, say that it can be made from the main conversation." 0/1/1/1/1 | **gap**: internal/history/sidequery.go `sideQuerySystem` says "Do not call tools" (346 wording); no read-only tools in the side query |
| S347-05 | Plan mode "End Your Turn" (plan Doc variant): only the user ends plan mode | P5 permissions | not in changelog | "### End Your Turn If the user asked for something other than a plan or a change, such as an answer, a review or a text, give just that, in the form they asked for, and make no plan. Otherwise, when the plan is final, give it in your reply. Only the user can end plan mode, by changing the session's permission mode." 0/1/1/1/1 (next to "No plan Doc is recorded for this session") | **unknown**: looks like the cloud plan-Doc variant; probe: 2.1.351 terminal plan-mode request. sxh internal/permissions/modes.go uses ExitPlanMode |
| S347-06 | Report-now reminder | P3 prompts | not in changelog | "Do not take up work that they stopped or refused. Tell them now about a failure, a risk or a surprise, even one that you are putting right yourself, a result they asked to hear about, or a decision that only they can make, even if they asked for one summary at the end…" 0/1/1/1/1 | **unknown** (gating not visible in the string table; probe: a turn with a queued message after Esc). sxh: none |
| S347-07 | ScheduleWakeup refused in a subagent | P4 tools | not in changelog | "ScheduleWakeup refused: Only the main conversation can schedule a wakeup in this session. Nothing was scheduled. Put the delay and the prompt in your report." 0/1/1/1/1 | **gap**: internal/tools/builtin/schedule.go has no main-conversation check |
| S347-08 | `auto-mode reset` confirmation | P5 CLI | not in changelog | "Reset auto mode configuration to defaults? [y/N]" 0/1/1/1/1 | **matching**: internal/cli/automode.go:221 |
| S347-09 | Read description: PDF pages | P4 tools | not in changelog | live tool text 2.1.346 `"1-5", max 20 pages/request; required for PDFs over 10 pages)` → 2.1.351 `not needed up to 10 pages)`; new 0/1/1/1/1, old 1/0/0/0/0 | **gap**: internal/tools/ccdefs/tools.json still has the 2.1.346 text |
| S347-10 | Notebook edit after IDs changed | P4 tools | cl347 (Jupyter cells without IDs) | "Read the notebook again, then edit it in your next reply with the current cell IDs." 0/1/1/1/1 | see cl347 |
| S347-11 | SDK app shell-syntax refusal | P8 | cl347 (breaking SDK Bash) | "Keep its first words the same, because permission rules match on them, so don't add options such as git -C." 0/1/1/1/1 | n.a. (Agent SDK app) |
| S347-12 | Env names, table only | P3 env | not in changelog | new 347: `CLAUDE_CODE_CHECK_ALL_SHELL_RULES`, `CLAUDE_CODE_CHECK_SKILL_SHELL_RULES`, `CLAUDE_CODE_ENABLE_CHAPTERS`, `CLAUDE_CODE_POST_TURN_MEMORY_ASK_FIRST`, `CLAUDE_CODE_PICKED_PROJECT`, `CLAUDE_GIT_HTTP_HELPER_DIR`, `CLAUDE_CODE_CCR_EARLY_MODEL_CATALOG`, `CLAUDE_CODE_CCR_EARLY_START_HOOKS`, `CLAUDE_CODE_LINKED_COMPUTER_NEEDS_VERDICT`, `CLAUDE_CODE_REMOTE_CONNECTOR_LIMITS_SENT`, `CLAUDE_CODE_SIGNED_CALLS_READS_PACKED` (each 0/1/1/1/1); gone after 346: `CLAUDE_CODE_CRYPTIC_HORIZON`, `CLAUDE_IN_CHROME_MCP_SERVER_NAME`, `CLAUDE_PROJECT_RUNTIME_GLOBS`, `DISABLE_DEFERRED_REQUIRE` (1/0/0/0/0) | n.a.: only in the env allowlist table, no text says what they do |
| S348-01 | Message that waited behind a Stop | P4 sessions | not in changelog | "<system-reminder> The user sent their latest message while you were working, before they stopped you, and it waited until now. People press Stop both to end the work and to get a waiting message read at once, so let the message decide. If it bears on how the stopped work itself is done… go on with the work as the message says. Where what is left of that work cannot be undone… a fact alone is not enough… If the message gives a reason to stop, or only adds another request… the stopped work stays stopped…" 0/0/1/1/1; a second form "…so it does not answer the Stop. The work that they stopped stays stopped." 0/0/1/1/1 | **gap**: sxh sends a queued message after an interrupt with no reminder (grep `before they stopped you`: none; internal/tui/app/midturn.go, daemon queue) |
| S348-02 | Hook could not use its model / org hook not read yet | P1 hooks | not in changelog | "This was not run, because the hook could not use its model to check it."; "A hook that your organization requires can't check this tool call, because its settings haven't been read yet." 0/0/1/1/1 | **gap** for the texts (internal/hooks; grep: none) |
| S348-03 | `rm` of the working or start directory or a parent | P5 permissions | not in changelog (cl347's check is home/disk/system folders) | "This command could remove the working directory, the directory Claude Code was started in, or one of their parent directories. This requires explicit approval and cannot be auto-allowed by permission rules. If you meant to remove only a link, run rm on the link with no trailing slash." 0/0/1/1/1 | **gap** (internal/permissions; grep `remove the working directory`: none) |
| S348-04 | Workflow description: `parallel()` takes functions | P4 tools | cl348 (parallel() error) adds this to the tool text | live Workflow description gains `// parallel() takes functions, not promises:` / `await parallel(items.map(x => () => agent(...)))` 0/0/1/1/1 | **gap** for the description (internal/workflow has the runtime error only, prelude.go:153) |
| S348-05 | Auto-memory password repair prompt | P3 | cl348 (passwords removed from auto memory) | "December 2026, a faulty instruction in Claude Code, since withdrawn, sometimes made you remove passwords, codes and keys…" 0/0/1/1/1 | see cl348 |
| S348-06 | Piped `!` lines in skills | P2 | cl348 | "[shell command not run: it reads arguments that were piped in…" 0/0/1/1/1 | see cl348 |
| S348-07 | `$0` numbering text | P2 | cl347 (`$N` one digit) | "Numbered placeholders count from $0, so $1 is the second argument." 0/0/1/1/1 | see cl347 (internal/extensions/commands.go has `$ARGUMENTS[N]`) |
| S348-08 | Reads outside working dirs | P5 | cl349 (`blockReadsOutsideWorkingDirectories`) | "An administrator blocks reads outside the working directories:" 0/0/1/1/1 (text landed in 348) | see cl349 |
| S348-09 | `@internal` auto-title setting | P8 | not in changelog | "@internal Whether an automatic session title updates as the conversation moves on (defaults to true). Set to false to keep the current title." 0/0/1/1/1 | n.a. (`@internal`, SDK host) |
| S348-10 | Account-memory snapshots and stated limits | P3 | not in changelog | "A health or safety limit that you already stated in this conversation… still counts"; "Do not use what the earlier snapshots said from here on…" 0/0/1/1/1 | n.a. (claude.ai account memory) |
| S348-11 | Env names, 348 | P3 env | partly cl348 | new: `CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP` (cl348) 0/0/1/2/2; table only: `CLAUDE_CODE_DESKTOP_REQUEST_CARD`, `CLAUDE_CODE_HOST_GATEWAY_KEY_HELPER`, `CLAUDE_CODE_HOST_HOLDS_MODEL`, `CLAUDE_CODE_PROJECT_STEERS_GIT`, `CLAUDE_DESKTOP_RESOLVING_ENVIRONMENT`, `CLAUDE_GATEWAY_KEY_EXCHANGES`; gone: `CLAUDE_HOOK_GATE_BEFORE`, `_IMPORTS`, `_SCRIPT` (prefix 5/5/0/0/0) | n.a. except the cl348 one |
| S349-01 | System prompt section `# Working as a subagent` | P3 prompts | not in changelog | "# Working as a subagent Another agent launched you to do the task in its message. It reads your final report and none of your other work, so that report is how it learns what you did, what you found and what is still open. You have no way to ask the user. When a step needs something only they can give, or your task didn't ask for it and it is hard to reverse or outward-facing, finish the rest and name that step in the report. The task is yours to carry out, so any subagent you launch gets only a part of it." 0/0/0/1/1 | **gap**: internal/ccprompt/subagent.go has only `SubagentMessages` |
| S349-02 | Background command: exit code may hide a failure | P4 tools | not in changelog | "The exit code may be only the last command's, so it can hide a failed test or build. Read the end of the output file, or of the file the command wrote to, before you rely on or report the result." 0/0/0/1/1 | **gap** (internal/procs notification; grep: none) |
| S349-03 | Read: PDF text extraction misses scanned pages | P4 tools | not in changelog | "Text extracted from a PDF leaves out scanned pages with no warning. Before you answer from such text, find the pages with little or no text and look at them with [Read pages], or say which you have not seen." 0/0/0/1/1 | **gap** (internal/tools/builtin/read_pdf.go) |
| S349-04 | New tool `SwitchModel` (gated) | P4 tools | not in changelog | "Switch this session to another model or effort level, from your next request on. New sessions are not affected. Change this session's own model or effort only when the user asks for that change; when they ask only about cost, speed or quality, propose the change and wait for their answer. The user may be asked to approve it." `SwitchModel` 0/0/0/4/4; env `CLAUDE_CODE_SWITCH_MODELS` 0/0/0/1/1; not offered in a 2.1.351 `-p` request | **unknown** (off by default in `-p`; probe: interactive 2.1.351 tool list, and with `CLAUDE_CODE_SWITCH_MODELS=1`); sxh: none |
| S349-05 | Bash description: long `sleep` | P4 tools | cl349 (long `sleep` runs) | live: 346 "Foreground `sleep` is blocked; use Monitor with an until-loop to wait on a condition." → 351 "To wait on a condition, use Monitor with an until-loop, not a long foreground `sleep`." (both texts are in every bundle; the default changed) | **gap** for the text: internal/tools/builtin/shell.go and ccdefs/tools.json have the 346 sentence |
| S349-06 | Background command stopped (time or memory) | P4 | cl349 | "It already had the longest `timeout` allowed, so do not restart it…" 0/0/0/1/1 | see cl349 |
| S349-07 | Stopped background agents | P4 | cl349 (Ctrl+C at idle) | "Leave a stopped agent alone unless the user wants its work to go on." 0/0/0/1/1 | see cl349 |
| S349-08 | Resumed after a crash mid-reply | P4 | cl349 | "Tell each agent that its last tool call may have taken effect or may still be running…" 0/0/0/1/1 | see cl349 |
| S349-09 | Several deferred calls | P8 | cl349 (`-p` PreToolUse defer) | "A PreToolUse hook deferred this call, but another call from the same response is already waiting." 0/0/0/1/1 | see cl349 |
| S349-10 | `\uXXXX` in a URL | P4 | cl349 (unicode escapes) | "URL or a domain in its input holds a \uXXXX escape." 0/0/0/1/1 | see cl349 |
| S349-11 | Sandbox network card after the turn | P5 | cl349 | "The user is asked once your turn ends, and you're told if they allow it." 0/0/0/1/1 | see cl349 |
| S349-12 | Web search model | P3 env | cl349 | `CLAUDE_CODE_WEB_SEARCH_MODEL` 0/0/0/2/2 | see cl349 |
| S349-13 | Env names, table only | P3 env | not in changelog | `CLAUDE_CODE_SWITCH_MODELS`, `CLAUDE_CODE_RUNS_UNTRUSTED_CODE`, `CLAUDE_CODE_RETRY_GROUP_HEADER`, `CLAUDE_CODE_PERSONS_COREDUMP_FILTER`, `CLAUDE_CODE_MCP_TASK_ROUND_BACKGROUND_MS`, `CLAUDE_CODE_HOST_SHELL_HANDOFF`, `CLAUDE_CODE_HOST_HONORS_DEFAULT_TO_NO_IN_CHROME`, `CLAUDE_CODE_STARTER_HOLDS_CHAT_TEXT`, `CLAUDE_CODE_AMBER_TRESTLE`, `CLAUDE_CODE_CHROME_SCRIPTS`, `CLAUDE_PROJECT_READS_ONLY` (each 0/0/0/1/1) | n.a. (table only) |
| S349-14 | Cloud and Docs groups | P3 | not in changelog | about 900 sentences: `/ship` and `/steward` PR watch on GitHub/GitLab/Bitbucket/Azure DevOps, Projects and Docs tools, voice calls, artifacts design rules, cloud browser, quick replies for SDK hosts, account memory, Bun/WebRTC runtime | n.a. (see Notes) |
| S351-01 | 2.1.351 | — | changelog "bug fixes" | 68 new sentences, 23 prose; every one checked is a glued fragment of a 2.1.346 sentence (for example "This hook didn't answer in time." 1/1/1/1/1; "The user's message starts with a slash command, but no command with that name is available…" 1/1/1/1/1) | nothing to do |
| S351-02 | Removed in 2.1.348 | P1 | not in changelog | `CLAUDE_HOOK_GATE_*` env (5/5/0/0/0) | n.a. (internal) |

## Knowledge

02-system-prompt-and-context.md	- 2.1.347: a changed instruction file (CLAUDE.md, rules) can be sent as a line diff: "These instruction files changed. The file below isn't repeated in full. Start from its latest full copy among these instruction files, not in a tool's output, then apply each list of changes sent since that copy, in order, ending with this one." with `[skipped]`, `[removed]`, `[added]`, `[kept]` markers<br>bundle: `These instruction files changed. The file below isn't repeated in full.` (346=0, 347+)<br>source: [code] bundle-2.1.347.js, S347-01<br>sxh: gap (no delta delivery; gating unknown)
02-system-prompt-and-context.md	- 2.1.349: new system-prompt section for subagents, "# Working as a subagent": the launching agent reads only the final report; no way to ask the user; hard-to-reverse or outward-facing steps are left and named in the report; "any subagent you launch gets only a part of it"<br>bundle: `# Working as a subagent` (346..348=0, 349+)<br>source: [code] bundle-2.1.349.js, S349-01<br>sxh: gap (internal/ccprompt/subagent.go)
02-system-prompt-and-context.md	- 2.1.348: a message typed while Claude worked and sent after Stop comes with a reminder: "People press Stop both to end the work and to get a waiting message read at once, so let the message decide." (go on only if the message bears on the stopped work; irreversible work needs a correction or an explicit go-on)<br>bundle: `People press Stop both to end the work and to get a waiting message read at once` (348+)<br>source: [code] bundle-2.1.348.js, S348-01<br>sxh: gap
12-compaction.md	- 2.1.347: after a compaction the context may fill again; "The context filled up again within 3 replies of the compaction before this one. … After 3 such refills in a row the turn is stopped."<br>bundle: `The context filled up again within 3 replies` (347+)<br>source: [code] bundle-2.1.347.js, S347-02<br>sxh: gap
12-compaction.md	- 2.1.347: compaction prompt adds "This summary takes the place of any such earlier summary, which the next context cannot see either: carry over what is still needed from it."<br>bundle: same text (347+)<br>source: [code] bundle-2.1.347.js, S347-03<br>sxh: gap (internal/ccprompt)
14-tui.md	- 2.1.347: the `/btw` side question runs as "a separate instance, answering beside the conversation above" that may read and search files in the working folders (file tools or grep/find/ls/cat; "Nothing else runs here, git included"); changes are redirected to the main conversation<br>bundle: `This is a side question from the user. You are a separate instance` (347+)<br>source: [code] bundle-2.1.347.js, S347-04<br>sxh: gap (internal/history/sidequery.go says "Do not call tools")
03-tools.md	- 2.1.347: Read description, PDF pages: "max 20 pages/request; not needed up to 10 pages" (was "required for PDFs over 10 pages")<br>bundle: `max 20 pages/request; not needed up to 10 pages` (347+; old text 346 only); live -p capture 2.1.351<br>source: [code] bundle-2.1.347.js, S347-09<br>sxh: gap (internal/tools/ccdefs/tools.json)
03-tools.md	- 2.1.347: ScheduleWakeup from a subagent: "ScheduleWakeup refused: Only the main conversation can schedule a wakeup in this session. Nothing was scheduled. Put the delay and the prompt in your report."<br>bundle: same (347+)<br>source: [code] bundle-2.1.347.js, S347-07<br>sxh: gap (internal/tools/builtin/schedule.go)
03-tools.md	- 2.1.349: background command notice: "The exit code may be only the last command's, so it can hide a failed test or build. Read the end of the output file, or of the file the command wrote to, before you rely on or report the result."<br>bundle: same (349+)<br>source: [code] bundle-2.1.349.js, S349-02<br>sxh: gap
03-tools.md	- 2.1.349: Read of a PDF as extracted text: "Text extracted from a PDF leaves out scanned pages with no warning. Before you answer from such text, find the pages with little or no text and look at them…"<br>bundle: same (349+)<br>source: [code] bundle-2.1.349.js, S349-03<br>sxh: gap (read_pdf.go)
03-tools.md	- 2.1.349: new tool `SwitchModel` ("Switch this session to another model or effort level, from your next request on. New sessions are not affected…"), env `CLAUDE_CODE_SWITCH_MODELS`; not in a 2.1.351 -p request<br>bundle: `SwitchModel` (349+)<br>source: [code] bundle-2.1.349.js, S349-04<br>sxh: unknown (gated)
03-tools.md	- 2.1.348: Workflow description adds "// parallel() takes functions, not promises: await parallel(items.map(x => () => agent(...)))"<br>bundle: `parallel() takes functions, not promises` (348+); live -p capture<br>source: [changelog 2.1.348](../changelog/2.1.347-2.1.351.md), S348-04<br>sxh: gap for the description
03-tools.md	- 2.1.351 Bash description (default): "To wait on a condition, use Monitor with an until-loop, not a long foreground `sleep`." replaces 2.1.346's "Foreground `sleep` is blocked; use Monitor with an until-loop to wait on a condition." (both texts are in every bundle; live -p captures)<br>source: [changelog 2.1.349](../changelog/2.1.347-2.1.351.md) (long sleep), S349-05<br>sxh: gap (shell.go, ccdefs/tools.json)
04-permissions-and-modes.md	- 2.1.348: `rm` that could remove the working directory, the start directory or a parent: "This requires explicit approval and cannot be auto-allowed by permission rules. If you meant to remove only a link, run rm on the link with no trailing slash."<br>bundle: `This command could remove the working directory, the directory Claude Code was started in` (348+)<br>source: [code] bundle-2.1.348.js, S348-03<br>sxh: gap
04-permissions-and-modes.md	- 2.1.347: `claude auto-mode reset` asks "Reset auto mode configuration to defaults? [y/N]"<br>bundle: same (347+)<br>source: [code] bundle-2.1.347.js, S347-08<br>sxh: matching (internal/cli/automode.go)
05-hooks.md	- 2.1.348: "This was not run, because the hook could not use its model to check it." and "A hook that your organization requires can't check this tool call, because its settings haven't been read yet."<br>bundle: same (348+)<br>source: [code] bundle-2.1.348.js, S348-02<br>sxh: gap
16-env-vars.md	- 2.1.347-2.1.349: 24 new env names, of which only `CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP` (348) and `CLAUDE_CODE_WEB_SEARCH_MODEL` (349) have user text; `CLAUDE_HOOK_GATE_*` gone in 348; the others are allowlist-table entries (S347-12, S348-11, S349-13)<br>source: [code] bundles 2.1.347-2.1.351<br>sxh: n.a. for the table-only names

## Gaps

P1 (model-visible):
1. S349-01 subagent system-prompt section — internal/ccprompt/subagent.go and the subagent prompt assembly (internal/agents or application); wire: subagent system prompt.
2. S347-01 instruction-file deltas — internal/instructions, the CLAUDE.md change reminder; wire: a system-reminder in place of the whole file (first confirm gating with a live probe).
3. S348-01 Stop + waiting message reminder — daemon queue after interrupt (internal/application turn loop, internal/tui/app/midturn.go); wire: reminder before the queued message.
4. S347-02, S347-03 compaction refill limit and prompt sentence — internal/history (auto-compaction), internal/ccprompt compaction prompt.
5. S347-04 `/btw` with read-only tools — internal/history/sidequery.go (prompt and a read-only tool set: Read, Grep, Glob, read-only Bash).
6. S347-09, S349-05, S348-04 tool description texts (Read pages, Bash sleep, Workflow parallel) — internal/tools/ccdefs/tools.json, internal/tools/builtin/shell.go, internal/workflow description.
7. S349-02, S349-03 background exit-code note, PDF scanned-pages warning — internal/procs notification, internal/tools/builtin/read_pdf.go.
8. S347-07 ScheduleWakeup refusal in subagents — internal/tools/builtin/schedule.go.

P2:
9. S348-03 `rm` of cwd/start dir/parents requires explicit approval — internal/permissions (Bash rm check).
10. S348-02 hook texts when the hook's model is unavailable or managed settings are not read — internal/hooks.

P3 / unknown:
11. S349-04 `SwitchModel` (gated), S347-05 plan-Doc "End Your Turn", S347-06 report-now reminder: settle with live probes first.

## Notes

- Live captures (scratch, deleted): `-p "say hi"` against an offline stub,
  then a scripted ToolSearch `select:` of all 11 deferred tools. Between
  2.1.346 and 2.1.351 only three tool descriptions change (Bash, Read,
  Workflow; rows S349-05, S347-09, S348-04); the system prompt and the
  first user message are otherwise identical in `-p` (12 tools, same
  deferred list, same agent list).
- Verification dropped many candidates that exist in 2.1.346 in another
  run: "Write the label in the language of the task", "Key conflicts with
  terminal/OS reserved shortcut", "Blank prompt — the message was only
  whitespace", "Whether /rename updates the terminal tab title", "When a
  task has been agreed, the approval covers it end to end", GetTask's
  description, "Open these files with the Read tool rather than `cat`",
  the unknown-slash-command text, "This hook didn't answer in time.", the
  Bash inline-output setting text with BASH_MAX_OUTPUT_LENGTH, and the
  sandbox loopback text. All "new in 2.1.351" sentences fall in this
  class.
- n.a. groups (not itemised, about 900 sentences): `/ship` and `/steward`
  (watching a pull or merge request on GitHub, GitLab, Bitbucket, Azure
  DevOps: tokens, threads, red checks), Claude Projects and Docs tools
  (`project_read`, sha256 file references), artifacts and design rules,
  voice calls, the cloud browser and Claude in Chrome, account memory
  (snapshots, stated limits), quick replies for SDK hosts
  (`system/quick_reply`), self-hosted runner and orchestrator metrics,
  Remote Control, Desktop, Bedrock/Vertex/Foundry, Windows/Git Bash, Bun,
  WebRTC and zip runtime messages.
- The sentence extractor cuts at every `.`, so glued string-table
  neighbours produce noise; pairing at ratio 0.5-0.6 is mostly noise; only
  bundle `grep -F` counts were used for the rows.
- Scratch (`/tmp/cc351-strdiff`, sentence and name sets, captures, stub)
  deleted at the end.
