# Claude Code 2.1.351: a subagent's very large starting prompt (D349-19), 2026-12-20

Offline probes with a local Messages stub (`../mcp-first-list/apistub.py`:
it reports input tokens = request bytes / 4). The stub makes the main
model call Agent with a prompt of 520,070 characters
(`CLAUDE_CODE_AUTO_COMPACT_WINDOW=100000`) or 1,700,060 characters
(default windows); the subagent then calls Read up to three times.
`probe-notes.txt` has the commands. Kept: per run, the digest of the
requests (`api-requests-digest.jsonl`: role, sizes and heads of each
message), of the output, and Claude Code's compaction debug lines. The
full requests (0.5 MB each) are not kept. Home path scrubbed.

| Subagent request | Claude Code 2.1.351 | sxh before, enforced window | sxh before, default windows |
|---|---|---|---|
| 1st | the whole prompt, no summary request before it | same | same |
| 2nd, after one tool round | the whole prompt still | the prompt already replaced by a summary | the whole prompt |
| 3rd, after two rounds | compacts: the summary replaces the prompt and round 1; round 2 kept | already compacted | the whole prompt; a background summary written from a transcript that left the prompt out |

Claude Code's log (`cc3-big-w100k-debug-compact.log`): before the 1st
request `Reactive compact: fewer than 2 groups, nothing to compact`;
before the 2nd `Reactive compact: no assistant messages in summarize
set, bailing`; before the 3rd a summary request with the whole prompt,
round 1 and the instruction text. The same with default windows
(`effectiveWindow=380000`, `thresholdSource=experiment`). Both guard
strings are already in the 2.1.346 bundle: what 2.1.349 changed was not
visible.

sxh now (internal/history/strategy.go hasAssistant, precompute.go; test
internal/history TestL3ThresholdNeedsSomethingFromTheModel): a range
that holds nothing the model wrote is not compacted, at the threshold
or after a too-long refusal, and no background summary is written for
it or from a transcript that would leave messages out.

Other things seen: the `messages` array of 2.1.351 has entries with role
`system` (environment, agent types, date) between user and assistant
turns; in `-p` the Agent call ran as a background task ("Async agent
launched successfully…", then a task-notification turn); sxh's `init`
event lists the keys of `mcp_servers` entries as name, source, status
(Claude Code: name, status, source).
