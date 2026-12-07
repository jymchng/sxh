# Agent panel and footer pills: Claude Code 2.1.337

Study of the subagent panel under the session footer and of the footer
row beside it, in Claude Code **2.1.337**, and how sxh matches it. Feeds
AGENT-06, AGENT-07, AGENT-08, AGENT-20 and BG-02 in
`docs/tui/research/requirements.md`. The earlier 2.1.335 study is
`docs/cc-parity/research/agents-panel-live.md`; where they differ this
document wins.

## 1. Method and captures

- Binary `/root/.local/share/claude/versions/2.1.337`, run in a private
  tmux server (`tmux -S <socket>`), 120x30 unless noted, an isolated
  `CLAUDE_CONFIG_DIR=$(mktemp -d)`, `ANTHROPIC_BASE_URL` on the local
  gateway, `--model gpt-6-luna`, auto mode.
- Hooks on every event (`hooks.log`) give the timeline: Agent launches,
  `SubagentStart`/`SubagentStop`, the `background_tasks` list of each
  `Stop`, and the task notifications.
- Subagents were held with `./slow.sh <seconds> <name>` (a script that
  sleeps), run by the agent in the foreground, so rows live for minutes.
- Captures: `docs/cc-parity/captures/agent-panel/claude-code/`, plain
  (`.txt`) and with escapes (`.ansi`):
  - `run1-*`: one background agent; Down while it ends.
  - `run2-*`: two agents (`general-purpose`, `Explore`); the walk with
    ↓/↑, Enter on an agent, Enter on `main`, Esc, `x` stop; the view at
    80, 63, 50, 40 columns.
  - `run3-*`: a background shell and three agents (one with a long
    description); the pill, its focus and the tasks dialog; one agent
    completing; main at 100, 80, 70, 63, 56, 50, 40, 30 columns; a draft
    in a child view.
  - `run4-*`, `run5-*`: the classic footer with a stashed draft
    (`← for agents`).

## 2. `← N agents` counts other sessions, never the subagents

The footer's agents hint (`$G`, fleet nudge store, bundle 2.1.337):

```js
for (let n of sessions) {
  if (n.id === ownSessionId) continue;        // the session itself is skipped
  if (finished(n.state)) { done++; ...; continue }
  live++; if (n.state.tempo === "blocked" && n.state.needs !== SEND_A_PROMPT) needsInput++;
}
```

The sessions are the agents view's fleet (other Claude Code sessions in
the same config), polled every 10 s. A subagent is not a fleet session.
So:

- `← N agents` (`← 1 agent`, `← 99+ agents`) is the number of **other
  sessions that wait for the user**. `← N done` (2.5 s) is the rise in
  other sessions that finished well; `← for agents` shows for 10 s after
  start while nothing waits.
- **Why the 2.1.335 capture read `← 3 agents` beside a panel of four
  rows.** The four rows were `main` and three subagents; the `3` came
  from three other sessions of the user's real config that were blocked
  on the user. It was not a count of the subagents: in capture
  `live-2026-12-03-agents-panel/24-done.txt` the panel lists two
  subagents and the footer still reads `← 3 agents`, and in every
  2.1.337 capture (isolated config, no other session) the footer shows
  no `← N agents` while one to four subagents run.
- sxh counts the hub's other sessions that need the user, skipping the
  session itself and every `subagent` entry (HUB-14). Unchanged.

## 3. The footer row beside the panel

Order, left to right (Claude Code 2.1.337):

1. the mode (`⏵⏵ auto mode on`), with `(shift+tab to cycle)` only while
   no pill shows (compare `run2-06-up` and `run3-06-up`);
2. the **background-tasks pill**;
3. the hints: `/tasks to see subagents`, `esc to interrupt` (or `esc to
   stop` in a child view), the agents hint (`← N agents`, §2), and
   `↓ to manage` last.

Example with every part: `⏵⏵ auto mode on · 6 background tasks ·
← 3 agents · ↓ to manage`.

### 3.1 The pill

| Running | Pill | Capture |
|---|---|---|
| agents only | none: the panel lists them; `↓ to manage` still shows | `run1-c`, `run2-launch-6` |
| one shell | `1 shell` | `run3-launch-8` |
| shells and monitors | `1 shell, 2 monitors` | (bundle) |
| a shell and three agents | `4 background tasks` | `run3-launch2-6`, `run3-06-up` |
| one agent of the four completed | `3 background tasks` | `run3-07-one-finish-1` |

The pill needs a task without a panel row (a shell or a monitor). Once
it shows, it counts the running agents with them.

- **Focus.** ↓ from the composer focuses the pill first: reverse video
  over the pill's text alone, and the last hint becomes `enter to view
  tasks` (`run3-01-down`). Enter opens the tasks dialog.
- **Width.** The mode and the pill are state: they are never shortened
  with `…`. The hints are cut from the end with `…` (`↓ to m…` at 50
  columns), and a hint with no room is dropped (40 columns:
  `⏵⏵ auto mode on · 3 background tasks`). Only when the row is narrower
  than mode and pill does the terminal cut the pill itself, with no
  ellipsis (30 columns: `⏵⏵ auto mode on · 3`).
- **A draft** hides the hints but keeps the pill (`run3-12-draft-in-view`).
- **`/tasks to see subagents`** shows for 30 s after a background agent
  completed and left the panel (`run1-down1`, `run3-07-one-finish-1`,
  gone by `run3-07-one-finish-4`).

### 3.2 While the panel has the focus

The selected row's hint replaces the whole row (mode and pill included):

| Selected | Hint |
|---|---|
| `main` while main is viewed | `↑/↓ to select` |
| `main` while an agent is viewed | `↑/↓ to select · enter to view` |
| a running agent | `enter to view · x to stop` |
| a stopped or failed agent | `enter to view · x to clear` |
| the viewed agent | `↑/↓ to select` |

`· ctrl+x ctrl+k to stop all agents` follows an agent row's hint while
more than one agent runs and the terminal is at least 90 columns wide
(`run3-03-down`, `run2-02-down` vs `run2-03-down`).

## 4. Keys

- **↓** on the composer's last row (empty or not, outside history) moves
  the focus to the footer: the pill if any, else `main`. Further ↓ walk
  `main` and then the agents; ↓ on the last agent stays.
- **↑** walks back; ↑ from `main` (or from the pill) returns to the
  composer (`run2-06-up`, `run3-06-up`).
- **Enter** on the pill opens the tasks dialog (`run3-15-tasks-dialog`).
  Enter on an agent views it (`run2-14-view-agent`): the transcript is
  the agent's, the rule shows its description, the composer reads
  `Message @<type>`, the row turns `●` and `main` `◯`; the focus stays in
  the panel on that row. Enter on `main` returns to the main
  conversation (`run2-20-enter-main`), the focus still in the panel.
- **x** stops the selected running agent: the row stays with
  `stopped · <elapsed>` and the hint reads `x to clear`
  (`run2-22-x-stop`); x again removes it.
- **Esc** returns the focus to the composer and keeps the view
  (`run2-17-esc`).

## 5. The rows

```
  ● main
  ◯ general-purpose  Two: wait 150 and a much longer description to test … 1m 43s · ↓ 12.2k tokens
  ◯ general-purpose  Three: wait 200                                       1m 34s · ↓ 12.2k tokens
```

- A blank row separates the footer and the panel.
- `main` first, then one row per agent in start order. The viewed row
  is `●` and bold, the others `◯` and dim; the selected one has `❯` in
  column 0 and the suggestion colour.
- Columns: the agent type as wide as the widest type; the activity
  (the description until the agent reports one) cut with `…`; the
  status `<elapsed> · ↓ <tokens> tokens` right-aligned in a column as
  wide as the widest status, two columns from the right edge. The token
  part is absent for the first seconds.
- Narrow: the activity shrinks first (`Tw…` at 50 columns); with no room
  for it the status follows the type after one space and is cut at the
  edge (`◯ general-purpose 1m 56s · ↓ 12.2k to…` at 40 columns).
- A completed agent leaves at once (the viewed one stays, its timer
  frozen); a stopped or failed one stays 30 s with its outcome.

## 6. sxh

sxh draws the panel, the pill and the row as above (internal/tui/hub
panel.go and footer.go; internal/tui/app/cmd_footer.go). Tests:
`internal/tui/hub/panel_test.go`, `TestTUI5FooterWithPanelAsClaudeCode`,
`TestTUI5PanelPillWalk`, the `tui5_panel-*` goldens, and the e2e
`TestAgentPanelStaysInChildView`.

Matched in this pass beyond the panel itself:

- **Shells of subagents.** Claude Code lists a subagent's running Bash
  command under Shells in the tasks dialog (`running · general-purpose
  subagent`) and counts it in the pill (`run3-13-down`, three tasks:
  main's shell, the agent, the agent's shell). sxh children are sessions
  of their own, so the daemon now tells the parent how many background
  shells a child runs (ephemeral `subagent.shells`, feature
  `subagent_shells`, with the processes), and `subagent.progress` carries
  the command of the child's running `execute_shell` call. The pill
  counts both, and the tasks dialog lists them under Shells with
  `running · <type> subagent`; x stops a background one (`process.stop`
  as controller on the child) and moves a foreground command to the
  background before stopping it (`tool.background`, then `process.stop`).
- **An agent's view keeps main's pill** (`run3-11-esc-view-finished`):
  the pill is counted on the root, whose processes and monitors are
  polled with its `session.tree` while a child is viewed.

Not drawn, by owner decision (2026-12-07): the update notice
(`√ Update installed · /restart to apply`, right-aligned on the footer
row).

Below 40 columns sxh shows its `Terminal too small` screen (a global
minimum of 40x12), so Claude Code's 30-column cut inside the pill has no
sxh counterpart; from 40 columns up the row is cut like Claude Code's.
