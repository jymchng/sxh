# Phase 2 results: history in pages (stream P2-HIST)

PRD: [prd-05-history.md](../prd-05-history.md) (PERF-HIST-04, -05, -06,
-08, §6), [prd-01-tui-render.md](../prd-01-tui-render.md) (PERF-TUI-19).
Branch `worktree-agent-p2-hist`, base `a91de344` (dev). Daemon side:
P2-WIRE (`session.snapshot {tail_items}`, `conversation.list
{before_seq}`), unchanged here.

## How it was measured

Before = the attach before this stream: the whole history
(`link.Attach`, the same call `a91de344` makes) or a test binary built
from an `a91de344` worktree; after = this branch. Shared 8-vCPU VM; the
load average is given with each wall time. Allocation counts and bytes
are exact; `cpu-ns/op` is process CPU.

```sh
SXH_PERF=1 go test ./internal/tui/daemonlink -run TestHistPerfAttach -v
go test ./internal/tui/transcript -run '^$' -bench 'BenchmarkHist' -benchtime 5x
SXH_PERF=1 SXH_PERF_TURNS=200  go test ./tests/tui/ -run 'TestPerfStreamAndType$/120x40' -v   # 1,000 items
SXH_PERF=1 SXH_PERF_TURNS=1000 go test ./tests/tui/ -run 'TestPerfStreamAndType$/120x40' -v   # 5,000 items
```

## Attach (`TestHistPerfAttach`: SDK call, decode and `state.Session.Load`)

Real daemon (`daemontest`), the seeded history of the wire study
(markdown answers, 30-line tool outputs). 5 runs each, load 1.4-3.6
(another test run beside it).

| Items | Attach | Wall p50 (max) | Read | Frames | Allocs | Allocated | Live after GC |
|---|---|---|---|---|---|---|---|
| 1,000 | whole (before) | 108 ms (205 ms) | 836 KB | 4 | 20,296 | 15.3 MB | 2.20 MB |
| 1,000 | tail 200 (after) | 85 ms (197 ms) | 168 KB | 4 | 5,347 | 2.8 MB | 0.46 MB |
| 5,000 | whole (before) | 909 ms (1.50 s) | 4.18 MB | 4 | 95,388 | 79.7 MB | 6.13 MB |
| 5,000 | tail 200 (after) | 19 ms (108 ms) | 169 KB | 4 | 5,391 | 2.8 MB | 0.47 MB |

The tail's cost does not depend on the session's length: the 5,000-item
attach reads, allocates and keeps what the 1,000-item one does.

## First frame (`BenchmarkHistFirstFrame`: Load, Sync, first View at 120x40)

perfSession turns (prompt, Bash with 60 lines, Read, Markdown answer),
load 1.1-1.3, 5 runs each.

| Items | Before (whole) | After (tail 200) |
|---|---|---|
| 1,000 | 83 ms cpu, 6.0 MB, 12,890 allocs | 20 ms cpu, 1.6 MB, 5,172 allocs |
| 5,000 | 392 ms cpu, 29.7 MB, 51,732 allocs | 22 ms cpu, 2.0 MB, 5,708 allocs |

`BenchmarkHistPrepend` (one 200-item page put in front of a scrolled
5,000-item session, then Sync and View): 34 ms cpu, 14.4 MB, 80,006
allocs (load 18): the journal reset rebuilds the block list once per
page, as a Load does; it runs once per 200 items scrolled.

## End to end (`TestPerfStreamAndType`, real binary, pty, 120x40)

`PERF resume`: from starting `sxh --resume <id>` to the ready screen,
the process CPU and resident memory at that point.

| Items | Build | Ready | CPU to ready | RSS (peak) | Load |
|---|---|---|---|---|---|
| 1,000 | before (3 runs) | 306-421 ms | 230-500 ms | 46.5-46.8 MB | 1.3-8.7 |
| 1,000 | after (3 runs) | 372-391 ms | 460-600 ms | 44.8-45.6 MB | 1.0-7.0 |
| 5,000 | before | 1.304 s | 810 ms | 62.1 MB | 7.2 |
| 5,000 | after | 477 ms | 570 ms | 32.6 MB | 5.2 |

At 1,000 items the two builds are within the machine's noise (the
process start, the daemon's answers and the first frames dominate; a
traced run confirmed the resumed TUI asks for no older page). At
5,000 items the resume is 2.7 times faster and holds half the memory;
after, the 5,000-item resume costs about what the 1,000-item one does.

The rest of the scenario (idle typing, streaming, typing while
streaming) is unchanged within noise: 5,000 items, after: echo p50
36 ms p95 38 ms, stream 10.2 s wall, 5.17 s CPU; before (load 7, a
33 ms ticker late by 40 ms p50): echo p50 15 ms p95 190 ms, stream
23.7 s wall, 7.48 s CPU.

## Guards

- `TestPrependMatchesFullLoadScenarios`, `TestPrependKeepsTheScreen`
  (transcript): after every page, the journal, the incremental and
  settled blocks, sessionFacts, the frame and search caches equal a
  full rebuild; the final view equals a full load at 40, 120 and 250
  columns; the screen does not move.
- `TestHistoryPageKeepsTheScreen` (app): page up through a 300-turn
  session attached with a 40-item tail; every screen equals the fully
  loaded session's.
- `TestAttachTailPagesToTheFullHistory` (daemonlink, real daemon):
  `AttachOnly` makes no history call, the tail attach is one
  `session.snapshot`, paging equals a full attach, an old daemon gets
  the full attach.
- `perf_rpc_guard_test.go`: start-up RPCs unchanged at 28 (one
  `session.attach`, one `session.snapshot` with the tail).
