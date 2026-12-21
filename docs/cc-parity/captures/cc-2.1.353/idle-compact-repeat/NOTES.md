# Idle compaction repeating (D353-39): what could be learned

Changelog 2.1.353: "Fixed idle compaction repeating after every pause,
while freeing almost nothing, in sessions with many tools or large
instruction files".

String tables (the bundles are bytecode; `grep -a -F`):

- 2.1.353 has a new name `compact_idle_saved`, not in 2.1.352;
- both have `tengu_idle_compact_fired`, `tengu_idle_compact_settled`,
  `lastMainThreadContextTokens`, `lastMainThreadCacheTtlMs`,
  `_idleCompactionGeneration`.

Live attempt, offline (`env -i`, new `HOME` and `CLAUDE_CONFIG_DIR`,
dummy key, the parity stub): `ENABLE_PROMPT_CACHING_1H=1` (the requests
then carry `"ttl":"1h"`), `CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS=100000`,
the stub reporting 150000 input tokens, and the clock sped up with the
`LD_PRELOAD` shim `fast.c` (`FASTTIME_K=60`, then 20; the shim is seen
to work: a 2.5 s turn reads "Brewed for 2m 30s"). After the 54 minutes
(100 s and 215 s of real time) no compaction request was sent in either
run. Idle compaction did not run in this setting, so the new rule's
numbers were not read.

sxh's rule (`internal/history/idle.go`, `idleWorthwhile`) is therefore
written from the changelog's description, not from a measurement: see
the comment there.
