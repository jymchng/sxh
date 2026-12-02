# sxh-tui progress log

Running log of the sxh-tui build (Claude Code parity terminal client for sxh).
Newest entry first. Plan and ownership: `docs/tui/plan.md`. Requirement status:
`docs/tui/traceability.md`. Working rules: `AGENTS.md` / `CLAUDE.md`.

## 2026-12-02 19:20 — Phase 1 launched; foundations in flight

**On `main`**
- `414e51f` agent prompt (`docs/cc-parity/SXH-TUI-AGENT-PROMPT.md`).
- `435213c` integrated plan (`docs/tui/plan.md`), research
  (`docs/tui/research/`: 408-row requirements checklist, backend audit with
  defects B1–B18 and protocol contract D1–D25, TUI design, test plan),
  traceability matrix generator (`scripts/gen-traceability.py`).
- Working rules in `AGENTS.md` and `CLAUDE.md`; this log.

**Research (done)**: requirements, backend audit, TUI design, test plan.
Key findings: the Go repository had no TUI; the daemon lacked modes, plan,
questions, usage, queue, fork/rewind, processes, subagents, messaging,
memory, extensions; several blocker bugs (approval-wait events, wedged
sessions after crash, zombie connections on long replay, SDK dropping
durable events, debug `println` on stderr). PTY harness (`creack/pty` +
`x/vt`) proven; renderer decision: fullscreen alt screen + linear mode.

**In flight (worktree branches, all pushed to origin)**

| Stream | Branch | State |
|---|---|---|
| Phase 0: blocker fixes, seams, queue core, lineage schema, fake scripts, `daemontest` | `worktree-agent-a946669ad89ba982e` | 12 commits; finishing route modules, actor seams, loop hooks, seams guide; 4 seam gaps reported by BE-C forwarded |
| TUI-1: foundation vertical slice (`cmd/sxh-tui`, `internal/tui/**`) | `worktree-agent-af81bb463cede3a2f` | 3 commits (term/theme/anim/layout/state, composer, keymap) |
| BE-A permissions, modes, plan, questions, trust | `worktree-agent-ab317fbb15b43e57b` | building pre-seam parts |
| BE-B turns, steering, compaction, fork/rewind, snapshot | `worktree-agent-a84516e8ac0140295` | building pre-seam parts |
| BE-C models, effort, usage/cost, SDK | `worktree-agent-a4920ada80c48a82f` | **waiting for Phase 0** (catalog, discovery, fallback, pricing, usage store done) |
| BE-D1 workspace, `!` shell, instructions, memory, todos, styles | `worktree-agent-aa4d0997c39ba568e` | building pre-seam parts |
| BE-D2 commands, skills, hooks, MCP, plugins | `worktree-agent-ac40406cc83807352` | building pre-seam parts |
| BE-E1 processes, monitors, schedules, goal | `worktree-agent-a896fb3c5a0faf16c` | building pre-seam parts |
| BE-E2 subagents, messaging, hub data | `worktree-agent-a8415fa757b1822b0` | building pre-seam parts |

**Next**: merge Phase 0 → notify BE-* to merge `main` and wire seams;
merge TUI-1 → launch TUI-2…TUI-6 (Fable); then E2E (PTY, tmux, live
gateway `gpt-6-luna`).

**Tests**: baseline `go test ./...` green (46 packages) before work started.
