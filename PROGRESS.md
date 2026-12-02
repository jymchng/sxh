# sxh-tui progress log

Running log of the sxh-tui build (Claude Code parity terminal client for sxh).
Newest entry first. Plan and ownership: `docs/tui/plan.md`. Requirement status:
`docs/tui/traceability.md`. Working rules: `AGENTS.md` / `CLAUDE.md`.

## 2026-12-02 21:45 — BE-D1 merged

- `1561647` BE-D1: workspace file listing (`@` mentions), git status/diff
  (`/diff`), `!` user shell (busy-session output held durably in migration
  0009 and appended at turn end, exactly once, across restarts), instruction
  discovery with imports/rules/on-demand activation, memory file store and
  tool, `todo_write`, output styles, extra roots, worktree sessions. SDK
  helpers, `docs/protocol/{workspace,memory}.md`, L3 tests incl. restart and
  authorization. Gaps recorded in traceability (MEM-15 staleness, MEM-17
  memory CLI/viewer, role-gated `/add-dir`, no per-turn diff sources).
- Checks on `main`: gofmt (tracked files), vet, build, traceability and full
  `go test ./...` pass. Note: run `gofmt -l $(git ls-files '*.go')` at the
  repo root locally, because agent worktrees live under `.claude/worktrees/`.
- TUI-2/3/4 notified with the merged API.

## 2026-12-02 20:25 — Phase 0, TUI-1 and docs pass 1 merged; agents relaunched on Opus 5.5

**Landed on `main`**
- `dc58eba` Phase 0: blocker fixes B1–B18, extension seams (modules, route
  modules, feature registration, commit hooks, coded errors, caller identity,
  session-create checks, turn-start hooks, event listeners, generic
  `session.configure`), turn queue, lineage, lossless SDK streams,
  single-instance lock, `internal/testutil/daemontest`, seams guide.
- `63dbc85` TUI-1: `sxh-tui` foundation vertical slice (`internal/tui/**`,
  `cmd/sxh-tui`). Live-checked in tmux against `gpt-6-luna`: streaming, tool
  call, real approval pane, Ctrl+O expand, resize, resume, interrupt, clean exit.
- `bfbaf33` `daemonlink.RegisterGate` for per-feature capability gates.
- `74c4213` docs pass 1 (Sonnet): `doc.go` for every package, SDK examples.
- `770b536` rules: relaunch on Opus 5.5 when Fable is rate-limited.
- Checks on `main`: gofmt clean, vet, build and full `go test ./...` pass.

**In flight**
- The Fable rate limit stopped all 14 implementation agents at ~20:15; per owner
  instruction they were relaunched immediately on **Opus 5.5**. The seven
  backend streams and E2E take over their previous worktrees and branches;
  TUI-2…6 (composer/keys, approvals/modes/plan, sessions/model/context,
  background/agents/hub, transcript/terminal/a11y) start fresh.
- Subagent `git push` is sometimes refused by the auto-mode classifier; the
  integration owner pushes worktree branches.

## 2026-12-02 19:45 — all backend streams pre-staged; waiting on Phase 0

- All seven Phase 1 backend streams finished their seam-independent work
  (pure packages, storage, migrations 0003–0013, unit tests, protocol doc
  drafts) and pushed; each is paused with a `WAITING FOR PHASE 0` report.
- Phase 0 landed route modules, authz fixes, lossless outbound queue, gap
  backfill, single-instance lock (B17); finishing `daemontest`, seams guide,
  and follow-up seams requested by the streams (feature registration, coded
  errors, caller identity in validators, pre-create check, generic
  `session.configure` keys, turn-start hook, session listener, usage-event
  enrichment, effort `xhigh`, cross-key validation, module pattern).
- Decisions recorded: file edits ask in default mode (Claude Code parity);
  rewind restores to before the chosen prompt; no automatic model turns after
  a daemon restart; busy-session `!` output persisted durably; plugins off
  until enabled and bound to a digest.
- New on `main`: GitHub workflows (`ci.yml` with pty/tmux/no-tmux TUI E2E,
  race, coverage, golden and traceability checks; `release.yml`; `live.yml`;
  dependabot). tmux is the first-class E2E backend; tests skip cleanly
  without tmux.
- Also running: TUI-1 foundation, E2E harness (Fable), package docs pass 1
  (Sonnet).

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
