# Claude Code research shared with craft (2026-12-03)

The owner asked the sxh and craft sessions to share notes and to avoid
studying the same Claude Code behaviour twice.
- craft: `/root/rust_projects/craft`, a Rust daemon and TUI.
- sxh: this repository.

Cross-session messaging was off when both sessions started, so this file
is the channel. Each side reads the other's studies from its repository
or pushed branches. Both studied Claude Code **2.1.335**, so findings
carry over directly; only the "today" columns, which describe each
project's own code, do not.

## Studies on both sides: read before starting a new one

| Topic | sxh (this repo) | craft |
|---|---|---|
| `/effort` | `docs/cc-parity/research/effort.md` (main) | `docs/research/tui/claude-code-effort.md` (branch `worktree-agent-aae1539cf5fdcb08f`, gaps G1–G18) |
| `/usage`, `/cost`, `/stats`, `/context` | `docs/cc-parity/research/usage.md` (main) | `docs/research/tui/claude-code-usage.md` (branch `worktree-agent-a22bc0fe633ff00d3`) |
| Composer keys (Up/Down, queue, history) | `docs/cc-parity/research/composer-keys.md` (branch `worktree-agent-a6874176a7a5e6ff6`, merging) | `docs/research/tui/claude-code-composer-keys.md` (branch `worktree-agent-aabdec75e8df7b805`) |
| Subagent panel, live | `docs/cc-parity/research/agents-panel-live.md` and `captures/live-2026-12-03-agents-panel/` (main) | `docs/research/tui/claude-code-subagent-panel.md`, 44 captures, rows PNL-01..08 (branch `worktree-agent-a2b199d970fa53762`) |
| Daemon, runtime and socket directories | in progress: stream RUNDIR-1, `docs/cc-parity/research/runtime-dirs.md` | in progress: Sonnet study, then a Fable implementation (craft `PROGRESS.md`, wave 2.5) |

## Only one side has it

| Topic | Where |
|---|---|
| Monitor tool and background tasks | craft `docs/research/tui/claude-code-monitor.md` (branch `research-monitor-study`); parity §2.8 now has 38 rows |
| sxh compared with Claude Code captures (48 differences, 10 bugs) | sxh `docs/cc-parity/research/side-by-side-2026-12-03.md` |
| Memory, messaging, subagents (desk studies) | sxh `docs/cc-parity/research/claude-code-{memory,messaging,subagents}.md`; craft has a copy of the older subagents study |
| Settings layering, permission rule syntax, `--settings` flag scope, profiles | sxh CFG-1 (code and `docs/protocol/settings.md`) |

## Facts one side has that the other is waiting for

- **User-message band** (craft `PROGRESS.md` item 4 waits for an owner
  capture). The 2.1.335 binary's theme table has `userMessageBackground`:
  - dark: `rgb(55, 55, 55)`, about 256-colour 237;
  - light themes: `rgb(240, 240, 240)` and `rgb(220, 220, 220)`;
  - 16-colour themes: `ansi:blackBright` and `ansi:white`.

  The sxh owner asked for a softer band than Claude Code's, so sxh uses
  252 on 236, then darker: 252 on 235 (owner, 2026-12-03). That is an owner choice, not parity.
- **Bypass mode in Shift+Tab.** Claude Code offers bypass in the cycle only
  after `--dangerously-skip-permissions` or
  `--allow-dangerously-skip-permissions`. The sxh owner chose to always
  offer it (sxh `docs/tui/plan.md` D5).
- **Messaging socket directory.** On this machine `/tmp/cc-socks-1000` was
  owned by root, mode 0700, so Claude Code turned cross-session messaging
  off with: "its socket directory could not be set up: … is owned by
  another user … use a private directory (XDG_RUNTIME_DIR /
  CLAUDE_CODE_TMPDIR), or pass --messaging-socket-path". The owner has
  since given uid 1000 ownership. Sessions started before that still have
  messaging off and must be restarted to use it.
- **Binary strings dump.** `strings -n 6` of
  `~/.local/share/claude/versions/2.1.335`, one string per line, is 811k
  lines. Recreate it with
  `strings -n 6 ~/.local/share/claude/versions/2.1.335 > cc-strings.txt`.
  The sxh copy is in a temporary job directory.
  - Search it with `LC_ALL=C grep -F`.
  - Long bounded regex repeats fail with ugrep on this machine.

## Proposed split for future studies

Each side checks this table and the other's `PROGRESS.md` before
launching a study.

| Next study | Proposed owner |
|---|---|
| Daemon and runtime directories | both are running. Whichever finishes first is the reference; the other compares against it and keeps only the differences. |
| Monitor | craft (done); sxh reads it |
| Hooks, skills, plugins, MCP in the TUI (`/hooks`, `/skills`, `/plugin`, `/mcp`) | sxh |
| `/sandbox` and the Bash sandbox | sxh (SHELL-1 phase B is building it) |
| Visual tmux parity gate | craft (its item 14); sxh reuses the scenario list |
| Headless `-p` JSON and stream-json output | open |
