# Opening the agents view (OWN-121)

2026-12-25. Owner instruction: "Opening agents hub is particularly slower
in sxh than in claude code, can you investigate why? Fix it and align it
with claude code."

The agents view opens two ways: `sxh agents` from a shell (Claude Code:
`claude agents`), and ← or `/hub` inside a session. Both were measured,
with attaching to a row and going back.

## Result in short

| | before | after | Claude Code 2.1.355 |
|---|---|---|---|
| `sxh agents`, 300 sessions: list on screen (median, same load) | 4.3 s | 2.4 s | 3.0 s |
| same: from the first frame to the list (median) | 1.9 s | 0 (same frame) | 0 (same frame) |
| `sxh agents`, 2,000 sessions: list on screen (median) | 11.2 s | 4.7 s | 41.7 s |
| ← inside a session, 300 sessions: key to list (median) | 704 ms | 118 ms | 1,203 ms |
| daemon CPU for one `session.overview`, 300 sessions | 500 ms | 54 ms | — |
| daemon CPU for one `session.overview`, 2,000 sessions | 3,370 ms | 470 ms | — |
| daemon CPU for one `sxh agents`, 300 sessions (median) | 2,510 ms | 615 ms | — |
| CPU of one frame of the view, 300 sessions (benchmark) | 3.5 ms | 1.9 ms | — |

The first frame of `sxh agents` was already as fast as Claude Code's.
What was slow was the list: the first frame said `Loading sessions from
sxh-daemon…`, and the rows came 0.4 s (30 sessions) to 9.6 s (2,000
sessions) later. Claude Code's first frame already holds its rows.

## How it was measured

- Machine: 8 cores, shared with other agents' builds and tests. The load
  average was 6 to 65 during the runs, so wall times vary by a factor of
  three or more between runs. CPU time and work counts are the reliable
  figures. Where two programs are compared, they were run in turn
  (`old, new, Claude Code, old, new, …`), so each saw the same load.
- `scripts/perf/hubtime.py` starts the program in a pty of its own
  (120×40), answers the terminal's queries at once, and records, from the
  fork: the first frame (first text on the alternate screen), the list (a
  text only a row has), and the echo of a typed key. `--step 'KEYS=>REGEX'`
  sends keys once the screen is quiet and times the first output and the
  text that follows. It reads the client's CPU (children included) and the
  daemon's.
- sxh ran against a daemon of its own: its own `HOME`, `SXH_CONFIG_DIR`,
  settings file, socket and data directory under a scratch directory, the
  fake provider, no network. Nothing of the user's `~/.sxh` or running
  daemon was read.
- Data: `scripts/perf/hubseed.py` clones a template session by SQL into
  30, 300 and 2,000 primary sessions (46, 420 and 2,804 session rows with
  subagents): 10 % archived, 20 % with two finished subagents, 5 % with
  200 turns, the rest 1 to 5 turns, with `jobs/<id>/state.json`. The
  2,000-session database is 226 MB with 218,000 events.
- Claude Code 2.1.355 ran with its own `HOME` and `CLAUDE_CONFIG_DIR` and
  no credentials; its jobs are `jobs/<id>/state.json` files cloned from one
  finished job. See `docs/cc-parity/captures/cc-2.1.355/hub-open/NOTES.md`.
- Old and new sxh were compared on two copies of the same data, each with
  its own daemon.

## Causes

Found with a CPU profile of the daemon (its pprof socket), a CPU profile
of the client (`SXH_CPUPROFILE`), and a trace of the RPCs
(`scripts/perf/rpcproxy`).

1. **`session.overview` read the whole history on every call.** Per
   call, for every session: the time of its last event (a scan of the
   events table, 24 % of the daemon's CPU), two statements for its
   background shells and monitors (18 %), its first prompt (13 %), and a
   read of its `state.json` (11 %). One call cost 0.5 s of CPU with 300
   sessions and 3.4 s with 2,000.
2. **The view asked for the overview several times while it opened.** One
   `sxh agents` sent four: the clean-up of old holder sessions, the view's
   first read, one more when its event feed opened, one more when it left.
   With 300 sessions the daemon spent 2.5 s of CPU on one open.
3. **The list waited for the agent files.** The view's first read asked
   for `agent.definitions.list` (the `@` agents: agent files and plugins,
   92 ms in the trace) and only then for the overview.
4. **The first read started one frame late.** The view asked for the
   overview from its first frame hook, at least 50 ms after it opened.
5. **Nothing was drawn from what the client knew.** A session reads the
   overview every 30 s for its footer, but ← opened the view empty and
   read it again. `sxh agents` created its session, then started the
   screen, then asked.
6. **A frame of the view did its work four times.** The selection, the
   list, the footer and the natural height each listed and sorted every
   session again, and the name column computed the label of every session
   on every frame. With 300 real sessions the view's drawing was 550 ms of
   the client's 930 ms of CPU in a 12 s run.

## What changed

1. The daemon keeps, per session, the facts that only change when the
   session does: its latest turn, the time of its last event, its usage
   sums, its first prompt and its last result. They are kept while the
   session is at rest (no turn in flight) and its change stamp is the
   same: the session row's version and the last sequence numbers of its
   events and items, read in one statement. An overview of sessions that
   did not change reads no history. The facts of the sessions that did
   change are read through the per-session indexes, in one statement per
   kind for up to 400 sessions (`internal/application/agents_hubcache.go`).
   The results of the latest turns are read in one statement too.
   Background shells are asked for only for the sessions that have a
   running process or an active monitor (one statement finds them).
   A `state.json` is read again only when its size or time changed.
2. `session.overview` takes `session_ids` (feature
   `overview_session_ids`): `sxh agents` looks up its own holder session
   alone when it leaves. The clean-up of old holders uses the overview the
   launch already read.
3. The `@` agents are asked for beside the overview, not before it.
4. The view asks for the overview with the key that opens it.
5. `sxh agents` asks for the overview while it creates its session, and
   the view opens with those rows. When the daemon has not answered by
   the time the screen starts, the start waits at most 100 ms more (not at
   all when this launch started the daemon); after that the view opens on
   `Loading sessions…` as before and takes the answer when it comes.
   Inside a session, ← opens the view with the rows of the footer's last
   read, and asks for a new overview at once. Rows shown this way raise no
   notification and no flash: the first answer of the daemon is the first
   overview, as when the view opened empty.
6. A frame lists and sorts its rows once, and the label, the cleaned text
   and the width of a row's text are kept between frames
   (`internal/tui/hub/list.go`, `retype.go`).

The answer of `session.overview` did not change: on the three data sets
the old and the new daemon give byte-identical answers (`include_archived`
set), on the first read after a start and on the reads after it.

## Numbers

### One `session.overview` (direct RPC, 15 calls after the first)

| sessions | rows | bytes | daemon CPU per call, before | after | wall min, before | after |
|---|---|---|---|---|---|---|
| 30 | 42 | 62 KB | 34–53 ms | 9–11 ms | 11 ms | 2.3 ms |
| 300 | 390 | 584 KB | 501 ms | 54 ms | 494 ms | 21 ms |
| 2,000 | 2,604 | 3.9 MB | 3,369 ms | 472 ms | 4.3 s | 0.9 s |

The first call after a daemon start reads every session once. With 300
sessions it took 6.3 s before and 2.0 s after (one run each, load 20 to
30); with 2,000 sessions 29.8 s before and 4.1 s after.

What is left at 2,000 sessions: one `stat` of `state.json` per session
(about half of the 470 ms), listing the sessions, and writing 3.9 MB of
JSON.

### `sxh agents`, daemon running (wall ms from the fork, min / median)

Run in turn with Claude Code; 7 runs each at 30 sessions (load 36), 6
at 300 (load 28).

| | first frame | list on screen | daemon CPU |
|---|---|---|---|
| 30 sessions, before | 1,187 / 2,502 | 1,695 / 3,015 | 530 / 850 |
| 30 sessions, after | 1,102 / 2,400 | 1,102 / 2,400 | 270 / 550 |
| 30 rows, Claude Code | 1,112 / 2,296 | 1,112 / 2,296 | — |
| 300 sessions, before | 1,712 / 2,385 | 3,112 / 4,290 | 2,180 / 2,510 |
| 300 sessions, after | 908 / 2,092 | 908 / 2,445 | 510 / 615 |
| 300 rows, Claude Code | 2,088 / 3,040 | 2,088 / 3,040 | — |

Claude Code's first frame is its list: before it the terminal gets only
mode settings and queries (13 to 101 bytes; one of them counted as a
first frame at 887 ms in one run with 300 rows, which the table leaves
out).

Not run in turn with the old sxh (7 and 4 runs; load 6 to 36):

| | first frame | list on screen |
|---|---|---|
| 0 sessions, after | 578 / 772 | 578 / 772 |
| 0 rows, Claude Code | 1,093 / 2,096 | 1,093 / 2,096 |
| 2,000 sessions, before | 690 / 1,599 | 5,018 / 11,151 |
| 2,000 sessions, after | 2,598 / 3,303 | 4,303 / 4,704 |
| 2,000 rows, Claude Code | 33,716 / 41,747 | 33,716 / 41,747 |

At 2,000 sessions the daemon needs more than the 100 ms the start waits,
in two of four runs: the first frame is then `Loading sessions…`, and the
rows come 1.8 to 2.3 s later.

### `sxh agents`, daemon not running (300 sessions, 5 runs in turn, load 7)

| | first frame | list on screen | first frame to list |
|---|---|---|---|
| before | 1,493 / 2,285 | 2,410 / 4,176 | 917 / 1,698 |
| after | 1,087 / 1,694 | 1,886 / 3,709 | 321 / 800 |

A daemon that just started reads every session once for its first
overview, while it does its own start-up work, so the first frame is
`Loading sessions…` and the rows follow. The start does not wait for the
overview of a daemon it started. (An earlier build waited 100 ms there
too; its first frame came at 1,704 / 2,097 against the old 1,401 / 1,686
in the same turn, which is why the wait was removed for this case.)

### ← inside a session, Enter on a row, ← back (300 sessions, 5 runs in turn, load 10)

Milliseconds from the key, min / median / max.

| | first output after ← | list on screen | Enter: session on screen | ← back: view on screen |
|---|---|---|---|---|
| before | 25 / 102 / 195 | 309 / 704 / 1,700 | 27 / 102 / 514 | 17 / 102 / 184 |
| after | 22 / 118 / 300 | 22 / 118 / 300 | 12 / 20 / 106 | 25 / 99 / 413 |

The timer polls every 50 ms, and under this load a key's frame often
takes one or two polls. After the change the first output after ← is the
list.

Claude Code 2.1.355, ← in a session with 300 finished jobs (4 runs, load
13): the agents view, with its rows in its first full frame, came 820 /
1,203 / 1,605 ms after the key; small outputs (the prompt's footer going)
came after 101 / 257 / 725 ms.

### One frame of the view

`BenchmarkHubView300` (`internal/tui/hub/hub_bench_test.go`), CPU samples
per frame from the benchmark's profile, 400 frames: 3.5 ms before, 1.9 ms
after; 325 KB and 950 allocations per frame before, 175 KB and 878 after.
The benchmark's prompts are short. With the 300 seeded sessions (prompts
of up to 2,000 characters) the view's drawing went from 550 ms to 30 ms
of client CPU over one run of `sxh agents`.

## Targets

- **First frame no slower than Claude Code's on this machine: met.** Run
  in turn at the same load, the first frame of `sxh agents` came at
  1,102 / 2,400 ms (min / median) against 1,112 / 2,296 with 30 rows, and
  at 908 / 2,092 against 2,088 / 3,040 with 300. The two are equal within
  the spread at 30 rows; with 0, 300 and 2,000 rows sxh is faster.
- **List within 100 ms of the first frame with 300 sessions: met when
  the daemon runs and answers in time, which it did in 9 of 12 runs under
  load 28.** The list is then in the first frame. In the other 3 runs the
  daemon took longer than the 100 ms the start waits, and the rows came up
  to 1.2 s after the first frame. On a daemon that was just started (not
  running before) the target is not met: its first overview reads every
  session once (about 0.5 s of CPU with 300 sessions, beside its start-up
  work).
- **Opening inside a session feels immediate: met.** The first frame
  after ← holds the rows of the footer's last read (at most 30 s old);
  the new overview is asked for with the key. When ← is pressed before the
  session's first footer read came back, the view opens on
  `Loading sessions…` as before.

## Not settled

- **A key typed right at the first frame of `sxh agents` shows later than
  in Claude Code under load.** Median time from the first frame to the
  echo: 592 ms against 93 ms with 30 rows, 599 against 616 with 300. sxh
  draws its first frame before the answers of its start-up requests
  (about 40) are in, and handles each with a frame, so a key waits behind
  them when the machine gives the client a quarter of a core. Claude Code
  draws its first frame when its start-up is done. Before this change the
  figure was 110 ms, because the key was typed on the loading screen,
  before the rows. In absolute time a typed key shows at 1,596 / 3,075 ms
  (min / median) against Claude Code's 1,199 / 2,386 with 30 rows, and at
  1,502 / 2,850 against 2,604 / 3,098 with 300.
- **Start-up work that is not the view's.** Every launch runs
  `/usr/bin/gsettings` twice before its first frame (the desktop's reduced
  motion setting, as Claude Code does), `sxh-daemon updater-settings` and
  later `gh pr view`; it asks `settings.get` (206 KB) three times. These
  are in the launch of every `sxh`, not only `sxh agents`.
- **`sxh agents` still asks for three overviews** (at the launch, when the
  event feed opens, and after the events of its own start). Each is cheap
  now (4 to 8 ms with 30 sessions).
- **The daemon's start** runs `writeStatsCache` (37 % of the daemon's CPU
  in the profile of a start with 2,000 sessions) beside the first overview.

## Guards

Work done, not wall time (docs/perf/prd-06-perf-guards.md):

- `internal/application/sqlguard`: `TestHubOverviewSQLGuard`
  (PERF-GUARD-02). Statements per overview are the same with 12 and with
  24 sessions and within the budget (13); an overview of sessions at rest
  reads no history; no statement scans `events`; after one turn the history
  of 1 to 4 sessions is read; the answer equals the one computed with the
  kept facts switched off, after turns, a rename, an archive and a delete.
- `internal/tui/app/hub_open_test.go` (PERF-GUARD-03): the view opens with
  the client's rows and no request before its first frame; one overview
  with the key; `sxh agents` opens on the launch's rows with one overview;
  a launch request still on its way is waited for, not repeated; the
  overview does not wait for `agent.definitions.list`; the holder is
  looked up with `session_ids`; the sweep uses the overview it is given.
- `internal/tui/hub`: `TestHubFrameWorkDoesNotRepeat` (a frame lists its
  rows once; a second frame computes no label), `TestSeedShowsRowsAndIsNotAnOverview`,
  and the benchmarks `BenchmarkHubView300`, `BenchmarkHubKey300`,
  `BenchmarkHubOverview300`.

## On a quiet machine (2026-12-25, merged build, load 2 to 3)

300 sessions, daemon running, the programs run in turn; median (min) in ms:

| | before | v0.1.122 | Claude Code 2.1.355 |
|---|---|---|---|
| `sxh agents`, first frame (8 runs) | 580 (366) | 615 (374) | 815 (579) |
| `sxh agents`, list on screen | 1,158 (837) | 615 (374) | 952 (579) |
| a key typed at the first frame, until it shows | 144 (88) | 345 (198) | 72 (24) |
| ← in a session, key to list (6 runs) | 331 (233) | 56 (35) | not repeated |

Still open: the key typed at the first frame. The start-up answers that
arrive then are handled one by one, each with a frame.
