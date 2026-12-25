# What `claude agents` and ← draw first, and when (OWN-121)

2026-12-25, Claude Code 2.1.355, for docs/perf/results/hub-open.md.

How: `scripts/perf/hubtime.py` runs the program in a pty of its own
(120x40) with `env -i`, a new `HOME` and `CLAUDE_CONFIG_DIR`, no login,
and answers the terminal's queries. `.claude.json` in the config directory
had `hasCompletedOnboarding` and the workspace's
`hasTrustDialogAccepted`. The rows are `jobs/<8 hex>/state.json` files
(with a `timeline.jsonl`) cloned from one finished job, with new ids,
names, intents and times: 0, 30, 300 and 2,000 of them. The home path is a
same-length placeholder; the escape sequences are replaced by spaces and
runs of spaces by line ends.

- `agents-30-rows.txt`: `claude agents` with 30 finished jobs, all output
  up to its first quiet moment. The first frame of the alternate screen
  already holds the header, the counts (`30 completed`) and the rows.
  There is no loading text.
- `left-arrow-300-rows.txt`: `claude` with a dummy API key
  (`ANTHROPIC_BASE_URL` and `HTTPS_PROXY` on a dead port), the key
  question answered Yes, then ← on the empty prompt with 300 finished
  jobs. The agents view comes in one frame with `1 awaiting input · 300
  completed`, `Your session moved to the background · enter to open · esc
  to return · ctrl+c twice to exit and end it`, the session's own row
  (`current session`) under `Needs input`, and the rows.
- `left-arrow-300-rows.chunks.txt`: the time (ms from the fork), size and
  tail of each output chunk of that run. The key was sent 1.4 s before
  the two chunks that hold the view (4,095 and 1,257 bytes).

Times (wall ms from the fork, min / median / max; the machine was shared,
load average 10 to 36):

| rows | first frame = list on screen | client CPU (median) |
|---|---|---|
| 0 | 994 / 1,314 / 3,314 | 1,160 ms |
| 30 | 911 / 1,612 / 3,499 | 1,249 ms |
| 300 | 2,410 / 3,799 / 5,311 | 2,795 ms |
| 2,000 | 22,711 / 29,711 / 30,793 | 25,555 ms |

← in a session with 300 finished jobs (4 runs): first output 101 / 257 /
725 ms after the key, the view with its rows 820 / 1,203 / 1,605 ms after
the key.

`claude agents` with no supervisor running starts one (`claude daemon run
--origin transient`), which ends 5 s after its last client leaves; it
keeps spare `bg-pty-host` and `bg-spare` processes. `claude daemon stop
--any` ends it.
