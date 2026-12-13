# Live probes of Claude Code 2.1.346 for gap-wave package P4 (2026-12-13)

These files are the evidence for the P4 items of
[gap-wave-2026-12-13.md](../../../gap-wave-2026-12-13.md). The sxh code
and tests cite them as `capture cc-2.1.346/<topic>`; the topic is the
first part of each file name here.

## How they were made

- Binary: Claude Code 2.1.346, run with `env -i` and a throw-away `HOME`
  copied from the onboarded template, never the real home.
- API: a scripted recording stub on a local port
  (`ANTHROPIC_BASE_URL=http://127.0.0.1:<port>`, dummy key). A prompt
  line `CALL <Tool> <json>` made the stub answer with that `tool_use`
  block.
- Headless runs used `-p --output-format stream-json`; screens were
  taken in a private tmux server (`tmux -S <socket>`).
- Each topic had its own working directory `/tmp/gwp4/probes/<topic>/ws`
  and home `/tmp/gwp4/probes/<topic>/home` (both deleted since).

## What is kept, and how it was reduced

- `<topic>.requests.jsonl`: one line per request the stub received, in
  order: `n` (request number), `model`, `system_starts` (the first 120
  characters of each system block), `tools` (names; `*` marks
  `defer_loading`; given when the list changes) and `messages`. Text
  blocks over 1,500 characters are cut (`…[+N chars]`), the environment
  and context blocks are cut to 200, base64 data is replaced by its
  length, and `cache_control` is dropped. A request whose messages equal
  the previous one's is left out.
- `maxturns.requests.jsonl` holds only the blocks that carry the
  turn-limit note; `maxturns.tool_use_result.jsonl` holds the
  `tool_use_result` and `result` values of the stream-json runs.
- `mentions.*.txt`: tmux screens of the `@` list and of the text it
  inserted.
- `media.bundle-2.1.337-code.txt`: the media-strip code read from the
  2.1.337 bundle (the 2.1.346 bundle has strings only).
- Scrubbed: uuids (session ids, request ids) are zeros, agent ids are
  `a0000000000000000`, no API key headers, no `metadata.user_id`. The
  only `/home/` paths are the throw-away home under `/tmp/gwp4/probes`.

## Topics and findings

| topic | item | what the capture shows |
|---|---|---|
| askq | D345-32 | calls before an AskUserQuestion in the same response run; each call after it gets the error result `[Tool call skipped: the turn paused before this call ran. Nothing refused it and it had no effects; re-run it if still needed.]` |
| btw | D346-26 | a fork started with `f` from a `/btw` answer gets the question once (as its directive), the answer, then the reminder `Pick up from the /btw answer above rather than answering again. …` |
| compacted-but | D346-06 | still too long after a compaction: `Prompt is too long · compacted, but the request is still about <N>k tokens, over the <M>k context limit` |
| cwd | 15:108 | Bash with a deleted working directory: `Working directory "<dir>" no longer exists, so shell commands cannot run until it is restored. …` |
| maxturns | D346-19, 06:146 | the turn-limit note at the head of the Agent result and of a forked skill's result; the completed `tool_use_result` (`turnLimit`, `toolsUsed`, `toolStats`, `resolvedModel`, `totalTokens`, `totalToolUseCount`, `totalDurationMs`, `usage`) and the `async_launched` one (`resolvedModel`) |
| media | D345-07 | a refused picture is replaced in place by `[Image removed: the API could not process this image (<reason>). …]` and the request is sent again |
| mentions | D346-13 | what a typed `@` mention attaches (table in knowledge/03) and what the `@` list inserts (`@"café"`, `@"日本語"`, `@"a b.txt"`, `@"plain.go."`, `@notes(1).md`) |
| notebook | D346-15 | Read of a large notebook with `offset` (first cell, from 1) and `limit` (cells) |
| pdfref | 03:68 | the `pdf_reference` note of an @-mentioned PDF of more than ten pages |
| planmode | D345-31 | the 2.1.346 plan-mode reminder and EnterPlanMode description |
| roster | 06:133, 01:21, 01:20 | the roster reminder as the last text block of a child's first message; the inline tool lists of Explore (`Bash, Read, Skill, ToolSearch`), general-purpose (`Agent, Bash, Edit, Read, Skill, ToolSearch, Write`) and the main session (no GetGoal, SetGoal or PauseGoal) |
| workflows | D345-01 | the prompts `p` sends for a failed and a stopped run (requests 014 and 041) and the notice of a run the user stopped |
| s346-grep | S346-02 | Grep (switched on with `--tools Grep,Bash,Read`) with `(a)\\1`, `(?<=a)b`, `a\\x00b`, `a\\0b`, a pattern holding a NUL character, `(a`, `a(?!c)` and `[^\\x00]b`: the refusals `Search failed — ripgrep rejected the pattern, glob, or file type without searching:` with ripgrep's error, then `PCRE2 cannot be turned on here: …` or `Grep takes no pattern that asks for a NUL byte.`; `Grep pattern cannot contain null bytes (\\0). Remove the null byte and try again.`; a NUL inside a class is searched |
| s346-wakeup | S346-30 | `CLAUDE_CODE_DISABLE_CRON=1`: ScheduleWakeup stays offered and answers with the error `Scheduled tasks are turned off in this session, so no wakeup was scheduled. Reminders and timed check-ins aren't available here.`; CronCreate is not offered |
| s346-monfg, s346-monitor.posttooluse | S346-04 | a Monitor started by a synchronous subagent: `tool_response` `{taskId, timeoutMs, persistent, endsWithFinalResponse: true}`, the result text `… You will be notified on each event only while you are still working: it is stopped when you give your final response, …`, and the monitor's task ends `stopped` when the subagent answers |
| s346-monbg | D346-09 | a Monitor started by a background subagent: the normal result; when the subagent's turn ends the parent is told `Agent "watcher" is waiting on its own background work` with a `<note>` and the turn's text; the monitor's event starts the subagent again under the same task id, and the parent is told again |
| s346-summarize-from-here | S346-11, D346-05 | the whole `/rewind` "Summarize from here" request text of 2.1.346, with the paragraph `The recent portion starts where the user first wrote "<text>" or, if you cannot find that, at the very beginning of the conversation. …`; `long-message` shows the quoted text cut at 100 characters and written as a JSON string. The request carries the whole conversation |
| s346-bang-command | S346-29 | a `!` command reaches the model as `<bash-input>` and `<bash-stdout>` user text; no `UserCommand` call in the terminal |
| s346-compact-esc | D346-04 | Esc on a running `/compact`: no row is kept, `/compact` is back in the composer (first screen); the next message is answered (second screen) |

`CLAUDE_CODE_SKIP_PROFILE` (S346-22) could not be run live: with
`CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1` Claude Code 2.1.346 created the
sandbox's files in the home folder (`.bash_profile`, `.bashrc`,
`.zshrc`, `.bash_aliases`, `.gitconfig`, `.netrc`, `.npmrc` and others,
empty) and then refused Bash: `Sandbox is required but failed to
initialize: Sandbox dependencies not available: socat not installed.`
The variable is tested by the text Claude Code puts in that
`.bash_profile` (read in the bundle).
