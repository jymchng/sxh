# sxh implementation plan (integrated)

Status: **active** — owner: integration owner (this document is the single
source of truth for decisions, ownership and sequencing). Research inputs, all
in `docs/tui/research/`:

| Input | File | What it gives |
|---|---|---|
| Requirements checklist | `requirements.md` | 408 requirement rows (IDs `AREA-NN`), evidence class, applicability, priority, side; Appendix A maps every parity-matrix row to IDs |
| Backend audit | `backend-audit.md` | Go daemon inventory, defects B1–B18, design sketches D1–D25 (**the protocol contract**), hot files and ownership |
| TUI design | `tui-design.md` | renderer decision, screen anatomy and mockups, theme tokens, animation spec, input model, accessibility, package layout and Go contracts (§7) |
| Test plan | `test-plan.md` | four test layers, `daemontest` harness, fake-provider script format, PTY harness (proven), Make targets |

The Claude Code evidence lives in `docs/cc-parity/` (copied from a Rust-era
project: its "sxh today" columns and `crates/…` paths do **not** describe this
Go repository; the Go repository had no TUI when this plan started).

## 1. Goal

Ship `sxh`, a terminal client for the sxh daemon with Claude Code feature
and UI/UX parity for every applicable requirement, implemented over the public
protocol with daemon-authoritative state. Unimplementable rows are documented
with reason, impact and remaining work in `docs/tui/traceability.md`; the
result is not called 100% complete while any applicable row is open.

## 2. Decisions (resolves `requirements.md` §4 D1–D21 and design Appendix A)

| # | Decision |
|---|---|
| D1 | Binary `sxh` (`cmd/sxh`): the TUI is its default action and the former CLI commands are its subcommands (REL-1, owner decision 2026-12-03; it was a separate `sxh-tui` binary before, and the daemon `sxhd` is now `sxh-daemon`). The hub is a screen inside `sxh` (`←` from an empty composer, `sxh agents` opens it directly). |
| D2 | **Ctrl+T toggles the todo checklist** (Claude Code). Background work: `↓` focuses footer pills, `/tasks` (alias `/bashes`) opens the tasks pane. |
| D3 | Hub keys follow Claude Code where observed (`←`/`→`, Enter attach, Space peek, `x` stop, Ctrl+T/R/X as documented in HUB research); no Ctrl+Q. |
| D4 | Paste collapse: `[Pasted text #N +L lines]` when a paste is **> 800 chars or > 3 lines** (Claude Code documented); expanded on send between Claude Code's `<pasted_content id="xxxx">` tags (docs/protocol/turns.md §7); Alt+V expands in place. |
| D5 | Permission modes v1: `default` (shown as manual), `acceptEdits`, `plan`, `dontAsk`, `bypassPermissions`. Shift+Tab cycles `default → acceptEdits → plan → bypassPermissions → default`. **Owner decision (2026-12-03): bypass is always in the cycle, whatever the launch flags** (Claude Code offers it only after `--dangerously-skip-permissions` or `--allow-dangerously-skip-permissions`; sxh accepts both flags). The daemon still decides (admin or `permissions.allow_bypass`, and `permissions.disableBypassPermissionsMode`); a refusal shows a toast and the cycle moves on to `default`. No `auto` (needs a classifier; n.a.) (*since then:* `auto` mode exists, with its classifier: `internal/permissions/automode`, `sxh auto-mode`, and Shift+Tab reaches it). Plan approval option 1 is `Yes, and auto-accept edits`. |
| D6 | Plan mode is enforced in the daemon (`permissions.Service.Check`): tools whose `Effects` are `edit`/`execute` are denied with a reason naming `ExitPlanMode`, except shell commands on a read-only allow-list (`ls cat head tail wc grep rg find git status/log/diff/show/branch …` with no redirections/pipes to writers), which follow normal rules. |
| D7 | *Superseded 2026-12-08 (Claude Code 2.1.337 parity):* subagents of an interactive session always run in the background; under `-p` the main session's run in the background unless `run_in_background: false`, a nested subagent's in the foreground unless `run_in_background: true`; `background: true` in an agent's frontmatter forces the background, `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS` the foreground. A branch/fork does not carry processes. *Confirmed live against 2.1.339 (2026-12-10, teams7):* the interactive Agent schema has no `run_in_background` and every call backgrounds ("Backgrounded agent", "Waiting for 1 background agent to finish", then the notification turn); `-p` offers it and backgrounds by default (`task_started` `is_backgrounded: true`, then `task_notification`). The daemon already matched; 2.1.339's launch text (`output_file:`) and `<output-file>` are now sent too. |
| D8 | Rewind is **in place with retained history**: items after the boundary are soft-hidden (`rewound_at`), excluded from model context, recoverable; files restored from pre-image snapshots. Fork (`/branch`, `/fork`) is a separate operation creating a new session. |
| D9 | Queued input uses the **daemon queue** (`turn.submit{queue:true}`, QUEUED turns visible to every client). Up on an empty composer takes the newest queued turn back (`turn.queue.remove` + text into composer). After Esc interrupt, queued turns stay queued and run next (Claude Code). "Send now" = `turn.steer`. |
| D10 | Drafts and stash are client-local (`~/.sxh/tui/drafts.json`); prompt history is a local JSONL file tagged with workspace and session, merged with the session's `user_message` items. |
| D11 | Instruction files: **owner decision (2026-12-03): Claude Code 2.1.335's exact order and passes** (`docs/cc-parity/research/claude-code-memory.md` §7): managed file and rules, user files and rules, then every directory from the top of the filesystem down to the workspace (not stopping at the git root): `CLAUDE.md`, `.claude/CLAUDE.md`, sxh's `AGENTS.md`/`.sxh/instructions.md`/`.sxh/AGENTS.md`, `.claude/rules`, `.sxh/rules`, `CLAUDE.local.md`, `.sxh/instructions.local.md`; rules in directory order; nested worktrees skip the main repository's project files; `@path` imports 4 levels deep, first occurrence wins; on-demand order as Claude Code. User files `~/.sxh/{instructions.md,AGENTS.md,rules}` (and `~/.claude/{CLAUDE.md,rules}` when `instructions.read_claude_user` is true). All found files are loaded (sxh adaptation: AGENTS.md is not only a fallback). |
| D12 | Memory: daemon-managed **files** (Anthropic memory-tool semantics) under `<data_dir>/projects/<slug>/memory/` and `<data_dir>/memory/user/`; `/memory` lists and opens them; `#` is not a shortcut (removed upstream); `/remember [type] <text>` adds a note. **Owner decision (2026-12-03): the D12 file store is kept**; no database memory store, so MEM-08..MEM-11 are n.a. **Owner approved (2026-12-03):** `/remember` saves at once and shows similar notes already saved (MEM-14). |
| D13 | Messaging: no inbound gating; every message is framed as data, never as user consent (approvals still go to humans). **Owner approved (2026-12-03):** the conversation item is `inbound_message` (not `agent_message`) and the `tree` relation covers siblings (MSG-01). |
| D14 | Desktop notifications off by default; bell/OSC 9/777 opt-in in config. Terminal title on by default. |
| D15 | Headless `sxh -p "<prompt>"`: text/json/stream-json output, exit codes 0 ok / 1 error / 5 not found / 10 turn failed / 11 approval needed but unavailable / 130 interrupted (superseded 2026-12-10 by Claude Code 2.1.339's codes, measured by the parity harness: a failed turn and a missing session exit 1, the result still printed; SIGINT exits 0 after `Execution error`; SIGTERM exits 143; 11 stays, sxh only); does not wait for background processes (superseded 2026-12-10: as Claude Code 2.1.339, measured with the parity scenarios agent and bgbash, -p waits after a completed turn for the session's background agents, commands and monitors, runs each notification turn with its own result, and stops waiting after CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS idle (10 minutes), naming what keeps running); previously "does not wait for background processes (they stay daemon-owned; the result lists them)", see above. |
| D16 | Composer bounded to max(3, rows/3) with internal scroll; `@` completion limited to workspace roots. |
| D17 | Dialog dismissal leaves no transcript line (sxh rule: no local-only transcript entries); a toast is shown when useful. |
| D18 | Managed tmux mode: out of scope (no Claude Code counterpart). |
| D19 | Live usage is real: the daemon emits `usage.recorded` per model call; token counters, `ctx N%`, `/usage` and hub cost read only those. Missing data is omitted, never shown as 0. |
| D20 | No separate command palette (Claude Code has none); the `/` menu is the palette. |
| D21 | Config files are JSON under `~/.sxh/` (`$SXH_CONFIG_DIR`; versions up to 0.1.27 used the XDG directories, which are not read any more and are moved by hand: `docs/cc-parity/claude-storage.md` §7): `tui.json` (settings; *since 0.1.29* not read any more: the client's preferences are in the settings files and `~/.sxh.json`, docs/tui/README.md), `keybindings.json` (Claude Code shape: contexts → `{key: action|null}`), `themes/<name>.json` (`{base, overrides}`). Plan files: `<data_dir>/plans/<session-id>.md`, daemon-owned, `ctrl+g` opens in `$EDITOR`, saved back through `plan.update`. |
| D22 | **`sxh config` (sxh only; owner request 2026-12-12)**: `path`, `init`, `get`, `set`, `unset`, `add`, `remove`, `list`, `keys`, `describe`, `edit`, `validate` over `internal/settings` (no daemon needed); `init` writes a working `~/.sxh/settings.json` and the annotated `settings.example.jsonc` embedded in the binary. `config` is no longer a prompt word (difference from Claude Code 2.1.339, which removed `claude config`). Study: `docs/tui/research/config-management.md`; CFG-18..23. |
| A1 | Identity: structure, glyphs, grammar, motion and interaction follow Claude Code; brand differs: name `sxh`, own block wordmark, own spinner verb list, accent token **amber** (`179 #d7af5f` dark / `136` light) instead of Claude's salmon. Everything is themeable. |
| A2 | Footer right status shows `ctx N%` when usage data is known, and no model name (owner decision 2026-12-04, as Claude Code; until then `<model> · ctx N%`); `statusLine.command` (JSON on stdin, 300 ms debounce) replaces it when configured. |
| A3 | Live area pinned above the composer. The caret is drawn as Claude Code 2.1.341 draws it: a reverse-video cell in the style of the run under it (less a colour that would hide it), in the prompt, the hub's inputs and the question's text field; the terminal cursor is hidden but parked on that cell for IMEs and screen readers; linear mode keeps the terminal cursor (owner decision 2026-12-10, replacing "real terminal cursor in the composer"). |
| A4 | `daemonlink` decodes wire JSON into its own types; contract tests compare against `internal/protocol/dto` fixtures. |
| A5 | Renderer: fullscreen alternate screen only, plus **linear mode** (screen reader / `TERM=dumb` / non-TTY) — design §1. |

## 3. Architecture

### 3.1 Daemon (Go, `internal/…`)

Phase 0 adds seams so feature work lands in new files:
route modules (`internal/server/routes_<area>.go` with per-route role and
session resolver), `event.RegisterEphemeral`, registered item types, a
`sessionCommand` actor interface, application `Module`s, agent-loop `Hooks`,
`tools.CallContext`, tool `Effects`, `builtin.ToolProviders`, set-based
migrations, `session.configure`, the daemon turn queue
(`Services.EnqueueInput`), session lineage columns, rich fake-provider scripts,
and `internal/testutil/daemontest`. See `docs/architecture.md` (seams guide)
after Phase 0 merges.

### 3.2 Protocol contract

`backend-audit.md` §6.1 D1–D25 is the contract for new methods, events, tables
and payloads. Implementers may refine names/fields but must document the final
shape in `docs/protocol.md` and advertise a `runtime.capabilities.features`
string per capability; the TUI feature-detects with those strings and shows the
unavailable form (dimmed, reason named) when absent.

### 3.3 TUI (`cmd/sxh`, `internal/tui/…`)

Package layout, dependency rule, state ownership, message flow and contracts:
`tui-design.md` §7. Key rules: views are pure; the UI never mutates daemon
state locally (intents → RPC → events); state is applied idempotently by
sequence; reconnect replays from the cursor; all untrusted text passes
`term.Sanitize`.

## 4. Workstreams, ownership, sequencing

Every implementer works in its own git worktree/branch; the integration owner
reviews, merges and pushes (at first to `main`; since 2026-12-09 to `dev`,
and `main` moves forward to `dev` for `ci` and a release: CLAUDE.md). Two implementers
never own the same file at the same time; shared-file edits (go.mod, Makefile,
docs/protocol.md sections) are small and merged by the integration owner.

| Wave | ID | Scope | Owns | Depends on |
|---|---|---|---|---|
| 0 | **BE-0** Phase 0 | bug fixes B1–B17, seams, queue core, lineage schema, provider usage/reasoning, `session.configure`, fake scripts, `daemontest` | hot files listed in audit §7.0 | — |
| 0 | **TUI-1** foundation | vertical slice: `cmd/sxh`, `term theme layout anim keymap state daemonlink transcript composer statusline app`, permission pane, help/`?`, slash menu framework, linear mode skeleton, headless program tests | `cmd/sxh`, `internal/tui/**` | existing protocol (feature-gates new capabilities) |
| 1 | **BE-A** permissions & interactions | D1 modes, D2 grants/rules/approval context, D3 questions + plan approval (`ask_user_question`, `ExitPlanMode`, `WAITING_FOR_INPUT`), D4 trust | `internal/permissions/*`, `internal/interactions/*`, routes/dto/methods/events `*_permissions.go`, `*_interactions.go`, migrations 0003–0005 | BE-0 |
| 1 | **BE-B** turn control & history | D22 remainder, D23 steering, D9 compaction + context, D11 fork/rewind/snapshots, D12 rename/export, D24 server + `session.snapshot`, `artifact.get` | `loop.go`, `actors.go`, `turn.go` (sole owner), `internal/history/*`, migrations 0006–0007 | BE-0 |
| 1 | **BE-C** models, usage, SDK | D8 model list/effort/provider switch, D10 usage records + cost + `session.usage`, D24 SDK (`pkg/client` typed API, reconnect, sequence checks) | `internal/providers/*` adapters, `pkg/client/*`, migration 0008 | BE-0 |
| 1 | **BE-D** workspace & extensions | D5 files/git, D6 `!` shell, D7 instructions, D17 memory, D14 todo, D18 commands/skills, D19 hooks, D20 MCP | `internal/workspace/{files,git_status}.go`, `internal/{instructions,memory,extensions,hooks,mcp}/*`, tools `todo/memory/skill`, migration 0009 | BE-0, BE-A (trust gate API) |
| 1 | **BE-E** processes & agents | D13 processes + monitors, D15 subagents (`task` tool, tree, attention mirroring), D16 messaging, D21 schedules (`/loop`), `/goal` evaluator | `internal/{procs,agents,scheduler,goals}/*`, tools `process/task/send_message`, migrations 0010–0012 | BE-0 |
| 2 | **TUI-2** composer & keys | history/Ctrl+R scopes, kill ring, undo, stash, paste collapse, `$EDITOR`, vim, `@` files, `!` mode, queue UI + take back + steer, keybindings file + chords + diagnostics | `internal/tui/composer`, `internal/tui/keymap` | TUI-1, BE-B, BE-D |
| 2 | **TUI-3** approvals, modes, plan | Shift+Tab + mode footer, scoped approvals, approve-and-switch, amend/comment, plan pane, question pane, `/permissions`, trust dialog, todo panel | `dialogs/{permission,plan,question,permissions,trust}`, todo view | TUI-1, BE-A, BE-D |
| 2 | **TUI-4** sessions, model, context | resume picker (preview, rename), `/rename /branch /fork /rewind` + Esc Esc, `/model /effort`, `/compact /context /usage /cost /status /config /theme /export /copy /diff /memory /init /skills /mcp /hooks` and custom commands | `dialogs/{model,resume,context,usage,status,config,theme,diff,rewind,memory,…}` | TUI-1, BE-B, BE-C, BE-D |
| 2 | **TUI-5** background, agents, hub, messaging | footer pills + focus, `/tasks` with live output + stop, subagent rows + transcript view, agents panel, hub screen (peek/reply/approve), message lines, monitor/schedule rows | `dialogs/{tasks,agents}`, `internal/tui/hub` | TUI-1, BE-E |
| 2 | **TUI-6** transcript & terminal | Ctrl+O detail view, transcript search, prompt jumps, mouse selection + copy, OSC 52/native/tmux clipboard, `[` print, `$EDITOR` view, sticky header, themes (light, daltonized, ANSI, custom), reduced motion, linear/screen-reader mode, title/progress/notifications | `internal/tui/{transcript,linear,theme,term}` | TUI-1 |
| 3 | **E2E** | PTY harness (`creack/pty` + `x/vt`, tmux optional), scenarios at 120x40, 80x24, 60x20, 40x12, live smoke against the OpenAI-compatible gateway (`localhost:4000`, `gpt-6-luna`) | `tests/tui/**` | all |
| 4 | **CONFIG-CLI** `sxh config` | D22, CFG-18..23 | `internal/cli/config*.go` (client side), `internal/settings/configcli` (the command, run by `sxh-daemon config`: ARCH-01), `internal/settings/example`, `internal/settings` (exported helpers only), `cmd/sxh/root.go` (removedWords), `docs/configuration.md`, `docs/cli.md`, `docs/getting-started.md`, example embedding | — |

Acceptance for every workstream: code + tests merged, `gofmt`, `go vet`,
`go build ./...`, `go test ./...` green, `docs/protocol.md` updated for new
methods/events, capabilities advertised, traceability rows reported with
implementation file and test names.

### Performance overhaul, phase 3 (OWN-075, docs/perf/overhaul-plan.md phase 3)

| Stream | Requirements | Owns |
|---|---|---|
| P3-BOOT | PERF-BOOT-05, -06, -10, -12, -13 (PERF-HIST-04 done in P2-HIST) | `cmd/sxh` (tui.go, session.go, launchflags.go, profile.go, resumeat.go, headless.go, linear.go), `internal/server` (new `session.open` route file), `internal/tui/daemonlink`, `internal/tui/app` start-up hooks |
| P3-WIRE | PERF-WIRE-15, -17 | `internal/server` (routes_settings, routes_core, event emitters), `internal/application` (derived-state push), `pkg/client`, `internal/tui/app` change hooks for `context.changed` |
| P3-GUARD | PERF-GUARD-11 (manual and nightly `perf` workflow) | `.github/workflows/perf.yml`, `scripts/perf` |

### Performance overhaul, phase 2 (OWN-073/074, docs/perf/overhaul-plan.md phase 2)

| Stream | Requirements | Owns |
|---|---|---|
| P2-TUI | PERF-TUI-13, -14 (O-TUI-1: app-side dirty flag), -16, -17, -18 | `internal/tui/transcript`, `internal/tui/state`, `internal/tui/app`, `internal/tui/composer` |
| P2-WIRE | PERF-WIRE-13, -14, -16; PERF-HIST-01..03 | starts after P1-STATE2 lands: `internal/runtime/agent` (publish merge), `internal/server`, `pkg/client`, `internal/history` |
| P2-HIST | PERF-TUI-19; PERF-HIST-04..08 (TUI side) | after P2-WIRE's paging API: `internal/tui/daemonlink`, the transcript's unloaded-history model |

### Performance overhaul, phase 1 (OWN-072, docs/perf/overhaul-plan.md phase 1)

O-DMN-1: writes stay immediate (PERF-DMN-13 dropped; PERF-DMN-14 without debounce).

| Stream | Requirements | Owns |
|---|---|---|
| P1-STATE | PERF-DMN-10, -11, -12 | `internal/application` (except `daemon.go` boot split), `internal/runtime/agent`, `internal/history`, `internal/storage/sqlite` (sessions, conversation, history), the modules' hook seams (`internal/extensions/module`, `internal/modules/**` call sites of SessionGet / SettingsForSession) |
| P1-WS | PERF-DMN-14, -15, -16, -17, PERF-GUARD-09 | `internal/homestore`, `internal/settings`, `internal/instructions`, `internal/workspace` (new if needed), `internal/storage/sqlite` (outbox, snapshots/checkpoints, migrations), the hook store path (report edits needed in `internal/application` to the integration owner) |
| P1-WIRE | PERF-WIRE-10, -11, -12 | `internal/server` (dispatch, conn, subscribe, lanes), `internal/events/dispatcher`, `internal/protocol`, `pkg/client` (new optional fields), `internal/tui/daemonlink` (reading inline records), `docs/protocol*` |
| P1-TUI | PERF-TUI-10, -11, -12, -15, PERF-GUARD-08 | `internal/tui/state`, `internal/tui/transcript`, `internal/tui/app` (consumers of changes) |
| P1-BOOT | PERF-BOOT-11 | `cmd/sxh-daemon/main.go`, `internal/application/daemon.go` (Open/Start split), a ready gate in a new file in `internal/server` |

Cross-stream seams go through the integration owner: P1-WIRE's inline records need the committed records from the event publish path in `internal/application` (P1-STATE's files): P1-WIRE adds the field and its reading side; the publish-side change is a small, separate commit agreed through the integration owner.

### Performance overhaul, phase 0 (OWN-071, docs/perf/overhaul-plan.md §2)

| Stream | Requirements | Owns |
|---|---|---|
| P0-TUI | PERF-TUI-01..05, PERF-WIRE-06 (TUI side), PERF-GUARD-01, -07 (TUI paths) | `internal/tui/app` (push.go, composer menus, context refresh), `internal/tui/transcript`, `internal/tui/composer` |
| P0-DMN | PERF-DMN-01..07, PERF-WIRE-07, PERF-GUARD-02 | `internal/storage/sqlite`, `internal/application` (except agents.go), `internal/extensions/module`, `internal/events/dispatcher`, `internal/history`, `internal/workflow`, `internal/trust`, migrations |
| P0-WIRE | PERF-WIRE-01..05, PERF-GUARD-03, -04, -05 | `internal/server`, `pkg/client`, `internal/tui/daemonlink` (except autostart.go), `internal/application/agents.go` (runTap only) |
| P0-BOOT | PERF-BOOT-01..04, -07..09, PERF-GUARD-06, -10 | `cmd/sxh`, `cmd/sxh-daemon`, `internal/netx`, `internal/tui/daemonlink/autostart.go`, syntax-highlighting registration, `docs/troubleshooting.md` |

Shared files (`docs/protocol*.md`, `docs/tui/traceability.json`, `REQUIREMENTS.md`, `PROGRESS.md`, `CHANGELOG.md`) are edited by the integration owner at merge; streams report their rows.

## 5. Test strategy

`test-plan.md`: L1 model unit + golden views (120x40, 80x24, 60x20, 40x12),
L2 headless `tea.Program` into the `x/vt` emulator, L3 protocol/daemon tests on
`daemontest` (reconnect, concurrent clients, authorization, persistence across
restart), L4 PTY end-to-end of the real binaries. Live smoke tests against the
local OpenAI-compatible gateway are opt-in (`SXH_LIVE_OPENAI=1`).

## 6. Traceability

`docs/tui/traceability.md` maps every requirement ID to status
(`done`/`partial`/`gap`/`n.a.`), implementation and tests. The integration
owner updates it at every merge from the implementers' reports.
