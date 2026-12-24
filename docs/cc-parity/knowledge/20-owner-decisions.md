# sxh owner decisions measured against Claude Code

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). Facts are about Claude Code 2.1.337 unless a line names another version. Each fact gives the bundle symbol or string (minified names belong to the version they were read from), the study it comes from, and sxh's status. The facts are grouped by the set of studies they were collected from; the same fact can appear under two groups when two studies record it.

## From docs/tui/plan.md and docs/tui/research/ (requirements, backend audit, TUI design, test plan)

### Owner decisions in plan.md (D1–D21, A1–A5) relative to CC

- D1 one binary `sxh` with subcommands (as `claude mcp`, `claude doctor`); daemon `sxh-daemon`; hub inside `sxh` (`←` from empty composer, `sxh agents`) | adopts CC<br>source: [tui/plan.md#D1](../../tui/plan.md)
- D2 Ctrl+T toggles todos | adopts CC<br>source: [tui/plan.md#D2](../../tui/plan.md)
- D3 hub keys as CC; no Ctrl+Q | adopts CC (but R#HUB-11 lists Ctrl+q)<br>source: [tui/plan.md#D3](../../tui/plan.md)
- D4 paste collapse &gt;800 chars / &gt;3 lines, `<pasted_content>` tags | adopts CC; Alt+V expand-in-place is sxh's<br>source: [tui/plan.md#D4](../../tui/plan.md)
- D5 bypass always in the cycle (2026-12-03); no auto | deviates; superseded 2026-12-07 by PERM-27/30 (CC cycle, auto built)<br>source: [tui/plan.md#D5](../../tui/plan.md)
- D6 plan mode enforced in daemon with read-only shell allow-list | deviates (CC uses classifier/review)<br>source: [tui/plan.md#D6](../../tui/plan.md)
- D7 subagents foreground by default; branch carries no processes | superseded 2026-12-08: subagents run in the background as in Claude Code 2.1.337 (plan.md D7; noted 2026-12-24). Before: deviates (CC background; documented processes follow)<br>source: [tui/plan.md#D7](../../tui/plan.md)
- D8 rewind in place with retained history | adapted from CC (CC cuts conversation)<br>source: [tui/plan.md#D8](../../tui/plan.md)
- D9 daemon queue; Up takes back; after Esc queue runs next; send now = steer | adopts CC<br>source: [tui/plan.md#D9](../../tui/plan.md)
- D10 drafts/stash client-local; history JSONL | sxh choice<br>source: [tui/plan.md#D10](../../tui/plan.md)
- D11 CC 2.1.335 instruction order (owner 2026-12-03) + AGENTS.md always loaded | adopts CC with deviation<br>source: [tui/plan.md#D11](../../tui/plan.md)
- D12 file memory store; `#` not a shortcut (removed upstream); `/remember` | adopts CC file layout; `/remember` is sxh's<br>source: [tui/plan.md#D12](../../tui/plan.md)
- D13 no inbound gating; `inbound_message` item | deviates (CC has crossSessionInbound gating)<br>source: [tui/plan.md#D13](../../tui/plan.md)
- D14 notifications off by default; title on | matches CC default behaviour<br>source: [tui/plan.md#D14](../../tui/plan.md)
- D15 headless exit codes 0/1/5/10/11/130; no wait for background | superseded 2026-12-10 for -p: Claude Code 2.1.339's exit codes (1 failure and not found, 0 SIGINT, 143 SIGTERM; 11 kept) and its wait for background work (plan.md D15)<br>source: [tui/plan.md#D15](../../tui/plan.md)
- D16 bounded composer; `@` workspace-only | deviates<br>source: [tui/plan.md#D16](../../tui/plan.md)
- D17 no dismissal transcript lines | deviates (CC writes `⎿ … dismissed`)<br>source: [tui/plan.md#D17](../../tui/plan.md)
- D18 no managed tmux | matches CC (none)<br>source: [tui/plan.md#D18](../../tui/plan.md)
- D19 real live usage only | adapted (CC estimates chars ÷ 4)<br>source: [tui/plan.md#D19](../../tui/plan.md)
- D20 no command palette (CC has none) | adopts CC (R#CMD-50 still lists a palette)<br>source: [tui/plan.md#D20](../../tui/plan.md)
- D21 JSON config under ~/.sxh, keybindings in CC shape, themes `{base, overrides}`, plans daemon-owned, ctrl+g opens plan | adopts CC shapes<br>source: [tui/plan.md#D21](../../tui/plan.md)
- A1 CC structure, glyphs, motion; own name, wordmark, verbs, accent amber 179/136 | deviates on brand<br>source: [tui/plan.md#A1](../../tui/plan.md)
- A2 no model name on footer, `ctx N%` right status (2026-12-04); statusLine JSON stdin 300 ms debounce | adopts CC (no model) + adds ctx %<br>source: [tui/plan.md#A2](../../tui/plan.md)
- A3 live area pinned; real cursor | the cursor part was replaced on 2026-12-10: the caret is drawn as Claude Code's reverse-video cell, the terminal cursor hidden and parked on it (plan.md A3; noted 2026-12-24). Before: deviates<br>source: [tui/plan.md#A3](../../tui/plan.md)
- A5 fullscreen only + linear mode | deviates (CC has classic)<br>source: [tui/plan.md#A5](../../tui/plan.md)
- PERF-WIRE-15 context figure: refreshed after each model call (and each compaction), debounced 150 ms; sxh-daemon pushes it as `context.changed` to subscriptions that accept it, the TUI stops reading `session.context` per turn | adopts CC (CC computes its token warning in-process from the last API usage, so it moves at each model call)<br>source: owner decision 2026-12-17 (OWN-075), [perf/prd-02-wire.md#PERF-WIRE-15](../../perf/prd-02-wire.md)
