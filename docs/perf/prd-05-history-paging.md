# PRD-05: Attach and resume in O(screen), the full history still reachable

Owner instruction OWN-070; owner decision D1 ("load the recent part and
page older items in as you scroll; also make decoding faster"). Evidence:
research/wire.md W3, W8; research/startup.md F7, S5;
research/tui.md (attach rebuild cost, F2).

## 1. Problem

- Attach fetches `events.latest`, `session.get`, `conversation.history`
  (all items), `turn.list` (all turns) and `permission.list` as separate
  RPCs; `link.Attach` takes 0.61 s at 1,000 items and 2.9–4.2 s at 5,000
  (4.2 MB), of which the raw socket needs 0.3 s.
- `pkg/client` decodes the answer three times (2.4–3.7× one decode, 7×
  the allocations).
- One launch attaches several times: `sxh -c -p` fetches the history 3×
  (~4 MB at 300 turns).
- `session.snapshot` exists but is unused and itself scans the whole
  history (299 ms at 5,000 items).
- The TUI then rebuilds blocks for every item and decodes every tool
  result (PRD-01 F2).

Resume, `/resume`, `/clear`, session switching and every reconnect are
O(history).

## 2. Goals

1. Attach and resume cost O(what is on screen): one request, a bounded
   tail.
2. The whole conversation stays reachable exactly as today: scrollback,
   the `ctrl+o` transcript, search, `/export`, `/copy`, rewind pickers
   (Claude Code shows the whole transcript on resume).
3. Decoding of any large answer costs one decode (D1).

## 3. Budgets

| Metric | Today | Target |
|---|---|---|
| Attach at 5,000 items (laptop) | 2.9–4.2 s (study machine) | ≤ 50 ms |
| Bytes on attach at 5,000 items | 4.2 MB | ≤ 200 KB |
| History downloads per launch | 3–7 | 1 tail |
| Scrolling up into unloaded history | n/a | next page visible ≤ 100 ms after the viewport nears the top; no jump of the scroll position |
| `/export` of a 5,000-item session | full fetch today | complete output, identical bytes |

## 4. Requirements

- **PERF-HIST-01 Tail snapshot.** `session.snapshot {tail_items: N}`
  returns the session, the last N items (N covers at least two screens
  at the current size; default 200), the turns and approvals those items
  reference, the pending approvals, `items_total`, and the cursor to
  continue from. Feature `session_snapshot_tail` (PRD-02 PERF-WIRE-16).
- **PERF-HIST-02 Paging.** `conversation.list {before_seq, limit}`
  returns older items with their turns. Feature
  `conversation_list_before`.
- **PERF-HIST-03 Indexed snapshot.** The snapshot no longer scans the
  history to find the last compaction (PRD-03 PERF-DMN-06/07; PRD-02
  PERF-WIRE-07).
- **PERF-HIST-04 One attach per launch.** Configuration steps attach
  without a snapshot; the snapshot is fetched once (PRD-04 PERF-BOOT-05;
  later inside `session.open`, PERF-BOOT-10).
- **PERF-HIST-05 Unloaded history in the TUI.** `internal/tui/state`
  records "items before seq S not loaded". The transcript asks for the
  previous page when the viewport comes within one screen of the top of
  the loaded items, and inserts it above without moving what is on
  screen. While a page loads, nothing extra is drawn (no placeholder
  row), so screens stay identical to today once loaded.
- **PERF-HIST-06 Whole-history consumers load what they need.** Search,
  the `ctrl+o` transcript view when scrolled or searched to the top,
  `/export`, `/copy` of old messages, the rewind and fork pickers, and
  any other feature that reads older items, page in the rest first
  (in the background, PRD-01 PERF-TUI-17), and produce exactly today's
  output.
- **PERF-HIST-07 One decode (D1).** `pkg/client` decodes results once
  into the caller's type (PRD-02 PERF-WIRE-02); the TUI decodes each
  item's derived fields once (PRD-01 PERF-TUI-10).
- **PERF-HIST-08 Old daemons.** Without the features, the TUI uses
  today's full attach.

## 5. Must not change

- What the user sees on resume, in scrollback, in `ctrl+o`, in search
  and in `/export`, byte for byte, once the items are loaded.
- Durable event replay: the subscription cursor starts after the
  snapshot, as today.

## 6. Owner decisions

- D1 decided. Open detail for review at implementation: whether a
  terminal's native scrollback (linear mode, or a terminal without
  alt-screen) needs the whole history printed at resume. Linear mode
  prints rows as they come; if it must print the whole history at resume
  (as Claude Code's non-fullscreen renderer does), it loads it all first
  in that mode only.

## 7. Verification

- Benchmarks `WireClientDoHistory/{sdk,direct}/{1000,5000}` and attach
  at 1,000 / 5,000 items; bytes on attach.
- A TUI test: resume a 5,000-item session, scroll to the very first item,
  and compare the rendered transcript with today's full-attach rendering
  at three widths.
- `/export` and search over a paged session equal today's output.
