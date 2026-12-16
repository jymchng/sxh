# sxh performance: PRDs and overhaul plan (OWN-070)

The owner reported that sxh "is feeling very laggy" and asked for a
thorough study and PRDs to greatly increase its performance, as the input
to "a plan for an overhaul or refactor to make sxh run faster"
(REQUIREMENTS.md OWN-070, 2026-12-16).

## Documents

| Document | What it is |
|---|---|
| [research/tui.md](research/tui.md) | Study: TUI rendering, input latency, idle CPU |
| [research/wire.md](research/wire.md) | Study: daemon ↔ client protocol, streaming, attach |
| [research/daemon.md](research/daemon.md) | Study: daemon runtime, SQLite, agent loop, hooks, idle |
| [research/startup.md](research/startup.md) | Study: launch, daemon boot, attach, `-p`, resume |
| [prd-01-tui-render.md](prd-01-tui-render.md) | PRD: a TUI whose per-frame and per-event cost does not grow with the session |
| [prd-02-wire.md](prd-02-wire.md) | PRD: a non-blocking, lossless, compact wire |
| [prd-03-daemon-state.md](prd-03-daemon-state.md) | PRD: in-memory session state, cheap writes, an idle daemon that sleeps |
| [prd-04-startup.md](prd-04-startup.md) | PRD: prompt in under half a second; `-p` that exits when done |
| [prd-05-history-paging.md](prd-05-history-paging.md) | PRD: attach and resume in O(screen), the full history still reachable |
| [prd-06-perf-guards.md](prd-06-perf-guards.md) | PRD: budgets that CI enforces, and profiling in the field |
| [overhaul-plan.md](overhaul-plan.md) | The plan: phases, ownership, order, risks |

## What makes sxh laggy, in one paragraph

Every layer recomputes from scratch, on every step, things that only
change rarely, and the recomputation grows with the session. The daemon
re-reads the session row ~400 times and re-parses every SQL statement per
tool call, rebuilds the whole model request before every call and to show
the context percentage, and writes one transaction per fact. The wire
answers one request at a time per connection, so one slow read (the
context percentage, 0.2–1.6 s) delays everything behind it, and attach
downloads and decodes the whole history three times. The TUI runs
`Update` and `View` for every message, and several per-message paths
JSON-decode every tool result in the session, so while a turn streams
into a long session the UI goroutine saturates and keystrokes queue for
100–300 ms. At start, a version-policy child process, a CA-store parse
and ~25 serialised requests sit in front of the first frame, and `-p`
waits 2 s after every answer.

## Headline numbers (study machine, 2026-12-16)

The machine was shared by the four studies (load average 1–42 on 8
vCPUs), so wall times are inflated 1.5–10×. Counts, bytes, allocations
and CPU-time ratios are exact; the studies report CPU time where it
matters.

| User-visible symptom | Today | Main causes | PRD |
|---|---|---|---|
| Typing while an answer streams into a long session | echo p50 ~100 ms, p95 170–300 ms (idle: 24–36 ms); > 1 core | `pushDesktopNotify` decodes the session per message; block-list rebuild per tool-output chunk; per-row key recomputation | 01 |
| A chatty command (`make`, `pytest`) in a long session | 26–136 ms per output chunk at 1k–5k items | full block-list rebuild per chunk | 01 |
| Gap between tool calls | 200–700 ms per call; 330–500 ms daemon CPU per call | session re-reads, SQL re-parsing, per-call rebuilds, write amplification | 03 |
| Enter to the request leaving the daemon | 0.3–1.1 s fresh; 1.8–2.7 s in long sessions | per-call rebuilds; O(history) notices and hashing | 03 |
| Any request behind a slow one | up to 1.1–1.6 s | one in-order lane per connection | 02 |
| Streamed text on a fast stream | 42–51 % of deltas lost until `message.created` | 256-frame queue drops deltas | 02 |
| `sxh` to the prompt (warm daemon / autostart) | 1.2–3.5 s / 2.3–4.5 s | version-policy child, CA parse, serial start-up chain | 04 |
| `sxh -p hello` | 3.0–4.7 s, answer at ~1.0 s | fixed 2 s grace wait | 04 |
| Resume / attach of a long session | 0.6 s at 1k items, 2.9–4.2 s at 5k | full history, decoded 3× in the SDK | 05 |
| `ctrl+o` then `/` search | 0.64 s (1k items), 3.55 s (5k) | renders the whole transcript on the UI goroutine | 01 |
| Idle daemon | 3.7–8.6 % of a core, 22 SQL statements/s | 10 ms and 50 ms polling timers | 03 |

What is already fine: idle TUI CPU (0.28 %), terminal output (cell
diffs, 1–2 KB/s while streaming), key-to-`Update` latency (0.25 ms), the
event bus (no contention), SQLite locking and fsyncs, goroutine counts.

## Owner decisions (2026-12-16)

| ID | Decision | Applies to |
|---|---|---|
| D1 | Resume loads the recent part of the history and pages older items in as you scroll; the scrollback, `ctrl+o` and `/export` stay complete. Also make decoding faster. | PRD-05, PRD-02 |
| D2 | Merge streamed deltas, never drop them; the delta `index` may skip, and the protocol says so. | PRD-02 |
| D3 | Answer requests on a connection in parallel, ordered per session. | PRD-02 |
| D4 | `-p`'s 2 s wait: check Claude Code live first and match it. Checked: `claude -p hi` 2.1.346 exits 0.02–0.10 s after the answer when no background work was started (knowledge 15-headless-and-sdk.md). So sxh drops the wait in that case. | PRD-04 |

Open for the owner: the "Owner decisions" sections of the PRDs list the
remaining points (Bubble Tea fork or app-side dirty flag; homestore
write timing; auto-mode verdict caching is *not* proposed).

## Rules every PRD follows

- **No visible change.** Every screen stays byte-identical
  (`internal/tui/**/testdata` goldens, `tests/tui` captures), and Claude
  Code parity holds (`docs/differences-from-cc.md`, `docs/cc-parity/`).
  Where a PRD changes visible behaviour it is to match Claude Code
  better (PRD-02 lossless deltas, PRD-04 `-p` exit), and it says so.
- **Protocol changes are additive** and advertised in
  `runtime.capabilities.features`; new TUIs fall back on old daemons and
  old clients keep working.
- **Stored data stays compatible**: forward migrations only.
- **Budgets are measured, then guarded** (PRD-06): deterministic counts
  (SQL statements, RPCs, decodes, bytes) are CI tests; timings are
  benchmarks with a calibration run.

## Requirement IDs

Each PRD's requirements use the area prefix `PERF-` plus the PRD:
`PERF-TUI-nn`, `PERF-WIRE-nn`, `PERF-DMN-nn`, `PERF-BOOT-nn`,
`PERF-HIST-nn`, `PERF-GUARD-nn`. They go into
`docs/tui/traceability.json` as the work lands.
