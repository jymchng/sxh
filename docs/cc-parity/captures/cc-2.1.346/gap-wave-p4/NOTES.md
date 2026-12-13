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
