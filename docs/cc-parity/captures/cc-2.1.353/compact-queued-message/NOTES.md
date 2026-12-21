# A message sent during an auto-compaction (D353-92, second half)

Claude Code 2.1.352 and 2.1.353, offline (`env -i`, new `HOME` and
`CLAUDE_CONFIG_DIR`, dummy key, the parity stub, telemetry off with
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`), `-p --input-format
stream-json`, `CLAUDE_CODE_AUTO_COMPACT_WINDOW=100000`. `probe.py` is
the script: the stub reports 64000 input tokens on the second step, the
summary reply is delayed 8 s, and a second user message is written to
stdin 1.5 s after the summary request starts.

`requests.txt` lists the requests of both versions (the last blocks of
each).

What it shows: both versions behave the same here. The request that
follows the compaction (4) does not hold the new message; it arrives at
the next tool round boundary as "The user sent a new message while you
were working:", after the next compaction's summary (6). No difference
between 2.1.352 and 2.1.353 was seen with stream-json input; the
changelog line ("Claude reads messages sent during it right after") was
not reproduced as a change.
