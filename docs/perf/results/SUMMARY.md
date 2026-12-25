# Performance overhaul: summary for the owner

A running summary of the overhaul (docs/perf/overhaul-plan.md), newest
first. Each phase's detailed numbers are in `phase<N>-<stream>.md` in this
folder. Numbers come from a shared, often heavily loaded 8-core machine:
CPU time, counts and allocations are exact; wall times are ranges.

Decisions taken while the owner was away follow the owner's rule of
2026-12-16: "When in doubt, see what Claude Code does and follow it. Make
decisions also to improve performance. If the two are in conflict, follow
Claude Code." Each one is listed under "Decisions taken" with its evidence.

---

## Phase 2: streaming and history (OWN-073)

Started 2026-12-16 evening, while phase 1's last daemon stream finishes.

- **P2-TUI (running):** cached block layouts, a frame redrawn only when something changed (O-TUI-1: app-side dirty flag, chosen because Claude Code has no equivalent and it needs no Bubble Tea change), long lists and code fences streamed line by line, search indexed in the background, and the daemon's tool summaries where they save work.
- **P2-WIRE (merged on dev, 4c1a3cc7; ships with the next release):** details in `phase2-wire.md`.
  - No streamed text lost: in the 4,000-chunk flood test, a stalled reader lost 65 % of the text before and 0 % now (adjacent deltas merged, never dropped). The CI guard's loss bound is now 0 %.
  - Compact delta frames, encoded once per event: about 98 bytes per streamed token on the TUI link (478 before); publish → TUI 0.45 ms p95 (1.3 ms; target ≤ 5 ms).
  - Tail snapshot and paging: attach of a 5,000-item session in tail mode 11.7 ms (490 ms full; target ≤ 50 ms); a page of 200 older items 7.1 ms. No migration needed, the existing indexes serve every query.
  - Start-up requests 32 → 28 (attach is one call instead of five). The TUI still loads the full history until P2-HIST.
  - Decisions taken (owner away): old clients also get merged deltas (they lost text before); the first delta of each stream stays a full frame because the compact form has no turn id, which the TUI needs.
- **P2-HIST (after P2-WIRE):** the TUI loads the last ~200 items and pages older ones in.

---

## Phase 1: the state model (OWN-072), released as v0.1.97

Released 2026-12-16 (main ci 49892831863 green on attempt 1; release 49895398445, 10 assets). Main's ci failed twice before that, and each failure was fixed at its cause, not re-run:
- Run 49855389438: (1) the memory hook re-resolved each written file through the fact cache, which the write had just invalidated (77 → 2 file-system calls per 20-tool turn; the hook now uses the path the tool resolved); (2) stopping the daemon during the two-phase start exited 1 as a failed start; it is now a clean stop.
- Run 49875517232: `TestModsSamplesToastStatusBand` — a real race made possible by phase 1's parallel reads: the TUI's `mods.list` answer, built before a plugin set its status, arrived after the status event and erased the status row (3/30 failures under load). The TUI now drops a list answer overtaken by live events and reads again (30/30 on pty and tmux). I kept `mods.list` on the parallel lane: the ordered lane only narrowed the window and cost 1.7 s at start-up.

The first two failures, for the record:
- `TestFactCacheCallBudget`: file checks that the last session-state pass routed through the workspace fact cache still reach the disk on every tool call (about 77 per 20-tool turn); my merge check missed that package.
- `TestReadyFailureReportedAsStartFailure`: stopping the daemon while it is still recovering (two-phase start) exits 1 with "context canceled" instead of shutting down cleanly. A real bug, seen only with CI's timing.

Final phase-1 targets met: context figure 2.1 ms of CPU at 2,000 items (≤ 5 ms); Enter → request 35–41 ms at 2,000 items (≤ 80 ms); TUI per-event cost flat to 5,000 items.

Goal: costs stop growing with session length. Owner decision O-DMN-1:
every database write stays immediate (no batched writes).

### Landed on dev

| Stream | What it did | Key numbers (before → after) |
|---|---|---|
| Start-up (PERF-BOOT-11) | The daemon binds its socket and answers health and capabilities first; recovery, resumed turns and queued messages load in the background behind a gate. | Socket ready after launch: median ~0.3–0.85 s → ~0.2–0.4 s. Time to the prompt unchanged (the TUI needs a session, which waits for recovery: phase 3's `session.open` fixes that). |
| Connection (PERF-WIRE-10..12) | Requests run in parallel, in order within each session; events carry their full records; tool events carry summary fields. | A request of session B behind a slow write of session A: waited → 1 ms. TUI start-up reads: 1.6–1.9 s each → 19–290 ms. TUI requests per turn: 12 → 4. |
| Session state, part 1 (PERF-DMN-10 partial, -11, -12) | Per-session state object; hooks and notices read the call's state instead of the database; history mapped incrementally. | At 2,000 items: context % refresh 300–380 ms → 15–18 ms; Enter → request 789 → 488 ms; mapping a new round 175–650 ms → 2 ms. |
| Stale label fix (BG-32) | Rows of a cancelled or interrupted turn always match a fresh render. Claude Code draws those rows from the final records (knowledge 14-tui.md), so this matches it. Two more cache gaps found by the new check (rows after a rewind) fixed too. | No visible change except in rare late-event orders, where the screen now shows what a resume would. |
| TUI (PERF-TUI-10..12, -15, PERF-GUARD-08) | Items decoded once; typed change events; the block list is rebuilt only for the changed turn. | At 5,000 items: new item 48.5 → 0.14 ms; command output chunk 43–45 → 0.06 ms (flat from 100 to 5,000). Typing while streaming at 1,000 items: echo 94 → 28 ms. |

### Merging or in progress

- **Workspace (PERF-DMN-14..17, PERF-GUARD-09), merged:** the `~/.sxh` mirror writes only what changed; a workspace fact cache kept exact by inotify; outbox and checkpoint pruning. Long session (~2,300 items): homestore ~50 % → ~5 % of daemon CPU; turn time 22–31 s → ~3.5 s; file-system calls per tool call ~870 → ~110.
- **Session state, part 2:** tool list, system prompt parts and context estimate cached with change counters; modules read the call's state; usage hashing (now ~17 % of daemon CPU) made incremental; turn and approval records attached from memory.


### Decisions taken

- Migrations of the workspace stream renumbered 0060/0061 → 0057/0058 (unreleased; dev ended at 0056).
- Two-phase start-up: module `Init` stays before the socket answers (capabilities must list the same modes as before); the pid file is written after recovery (`sxh daemon restart` relies on it); the readiness pipe sends a second byte after recovery so a failed start shows today's message.
- The TUI does not use the daemon's new tool summary fields yet: it renders every tool item and needs the full decode anyway, now done once per item.

---

## Phase 0: guards and quick wins (OWN-071), released as v0.1.96

| Where lag was felt | Before | v0.1.96 |
|---|---|---|
| Typing while an answer streams (100-turn session) | 115 ms typical, 829 ms worst | 35 ms typical, 71 ms worst |
| One streamed word reaching the screen | 8–16 ms, growing with the session | about 1 ms, flat to 2,000 items |
| Daemon CPU per tool call | 410–500 ms | 115–225 ms |
| Database statements per tool call | about 550 | about 100 |
| Enter to the request leaving the daemon | 0.6–1.1 s | 0.08–0.3 s |
| A quick request behind a slow one | up to 1.5 s | under 2 ms |
| `sxh -p` after its answer | about 2 s | about 0.1 s |
| Idle daemon | 4–9 % CPU, 22 queries a second | about 0.2 % CPU, no queries |

Owner decisions: the vendored chroma copy was left out; the context figures refresh after each model call.

Agents view (OWN-121): [hub-open.md](hub-open.md).
