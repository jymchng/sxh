# Claude Code agent panel: live observation (2026-12-03)

Claude Code **2.1.335**, run in a private tmux server, 120x40, `--model sonnet`,
in a throwaway git copy of the sxh-test sample project. Live run requested by
the owner. Captures (redacted: plan name, user name, sandbox and task paths):
`docs/cc-parity/captures/live-2026-12-03-agents-panel/`. Feeds AGENT-03,
AGENT-06, AGENT-07, and AGENT-08 in `docs/tui/research/requirements.md`.

Two scenarios:
- three short background agents (captures 01–08);
- three agents that each run `sleep 150` (captures 10–24).

All keys were sent with 2.5 s between presses. With 0.8 s, the screen
lagged one key behind (captures 02–06), so those captures show no
selection at first.

## 1. Spawn block (captures 01, 10)

While launching:

```
● Running 2 agents… (ctrl+o to expand)
   ├ Summarise calc.py
   │ ⎿  Initializing…
   └ List tests in test_calc.py
     ⎿  Initializing…
```

Once all are started, the block collapses to:

```
● 3 background agents launched (↓ to manage)
   ├ Summarise calc.py
   ├ List tests in test_calc.py
   └ Run tests and report failures
```

The main turn then ends with `✻ Waiting for 3 background agents to finish`.

## 2. Panel under the footer (captures 01, 11)

```
  ⏵⏵ auto mode on (shift+tab to cycle) · ← 3 agents · ↓ to manage
  ● main
  ◯ general-purpose  Alpha: count calc.py lines                          42s · ↓ 29.7k tokens
  ◯ general-purpose  Beta: count test_calc.py lines                      41s · ↓ 29.7k tokens
  ◯ general-purpose  Gamma: print python3 version                        40s · ↓ 29.6k tokens
```

- **The `main` row** is always first. The session being viewed is `●` and
  **bold**; every other row is `◯` in dim grey (SGR 38;5;246).
- **The middle text** starts as the agent's description. Once the agent
  works it becomes its live activity (`Running sleep via Monitor`,
  `Counting lines in test_calc.py`, `Checking background sleep status`).
  The description reappears in the rule title when the agent is viewed.
- **A blocked agent** shows structured text instead of the counters:
  `waiting on 1 shell · Gamma: print python3 version · since 6:33 AM`.
- **Right column:** `<elapsed> · ↓ <tokens> tokens`. The token count is
  absent for the first seconds (`0s`, `17s`).
- **Finished agents leave the panel** at once (capture 23: Beta gone). The
  footer flashes `/tasks to see subagents` (capture 07). When all have
  finished, the panel is gone and Up recalls history again (capture 08).
- **Exception: the agent being viewed stays** after it finishes, with its
  timer frozen (capture 24: Alpha at `3m 29s` while Gamma keeps counting).

## 3. Focus and keys

| State | Footer row above the panel | Keys |
|---|---|---|
| Composer focused, viewing main (11) | `⏵⏵ auto mode on (shift+tab to cycle) · ← 3 agents · ↓ to manage` | ↓ (empty composer) moves focus into the panel |
| Panel focused, an agent row selected (13, 16) | `enter to view · x to stop · ctrl+x ctrl+k to stop all agents` | ↑/↓ move the `❯` marker; Enter views; `x` stops |
| Panel focused, `main` selected while viewing an agent (17, 19) | `↑/↓ to select · enter to view` | Enter returns to main |
| Panel focused, the viewed row selected (15, 21) | `↑/↓ to select · ctrl+x ctrl+k to stop all agents` | no `enter to view` on the row already shown |
| Panel focused, back on main after Enter on `main` (20) | `↑/↓ to select` | focus stays in the panel |
| ↑ from the `main` row (18) | the footer returns to the mode line, here with `6 background tasks · enter to view tasks` | focus leaves the panel |
| Esc in the panel (22) | `⏵⏵ auto mode on · 6 background tasks · esc to stop · ← 3 agents · ↓ to manage` | focus returns to the composer; the view stays on the agent |

- **The selected row** gets a `❯` in column 0, with the marker and the
  row's text in light blue (SGR 38;5;153), as in capture
  `21-view-alpha.ansi.txt`.
- **Enter on an agent row** switches the conversation view to that agent.
  Focus **stays in the panel**, with `❯` on the row just opened. The user
  can keep moving with ↑/↓ and Enter to visit other agents or return to
  main, without leaving the panel.
- **Esc while viewing an agent with the composer focused** reads `esc to
  stop` in the footer: it would stop the viewed agent. It does not return
  to main. The way back is ↓ into the panel, ↑ to `main`, Enter.

## 4. Viewing an agent (captures 15, 21)

```
· Imagining… (1m 33s · ↓ 30.5k tokens)
──────────────────────────────────────────────── Beta: count test_calc.py lines ─
❯ Message @general-purpose…
────────────────────────────────────────────────────────────────────────────────
  ↑/↓ to select · ctrl+x ctrl+k to stop all agents
  ◯ main
  ◯ general-purpose  Loading the Monitor tool                 1m 33s · ↓ 65.3k tokens
❯ ● general-purpose  Counting lines in test_calc.py           1m 32s · ↓ 30.5k tokens
  ◯ general-purpose  waiting on 1 shell · Gamma: … · since 6:33 AM
```

- **The transcript** is the agent's own: its tool rows and spinner. The
  header block (logo, model, cwd) stays at the top.
- **The rule over the composer** carries the agent's description on the
  right, where main shows the project label.
- **The composer placeholder** is `Message @<agent type>…`.
- **The panel stays** with the same rows. The viewed agent is `●` and bold;
  `main` becomes `◯`.

## 5. Notices in main's transcript (capture 20)

- A background agent that pauses on its own background work produces
  `● Agent "Gamma: print python3 version" is waiting on its own background
  work · 1m 16s` in main's transcript, and the main model then answers it.
- These notices never appear as queued user messages. sxh currently shows
  them as `❯ <task_notification …>` with `Queued · ctrl+x ctrl+s to send
  now`; that is being fixed in stream COMP-Q.

## 6. Differences in sxh today (main at `053d11b`)

| # | Claude Code | sxh | Row |
|---|---|---|---|
| 1 | The panel stays while viewing an agent: `◯ main` plus siblings, the viewed row `●` and bold | The panel lists children of the *viewed* session, so a child view (no children) shows no panel. The owner's screenshot shows only `› Viewing general-purpose · … · esc to return`. | AGENT-08 |
| 2 | Enter on a row keeps focus in the panel, with `❯` on the opened row | Focus returns to the composer | AGENT-07 |
| 3 | `main` row selectable; Enter on it returns to main | Return through Esc on an empty composer or `/back` | AGENT-07, AGENT-08 |
| 4 | ↑ from `main` leaves the panel | to verify | AGENT-07 |
| 5 | Footer hint depends on what is selected (table in §3) | to verify against `hub/footer.go` | AGENT-07 |
| 6 | Finished rows leave at once, but the viewed row stays, frozen | sxh keeps a `✔` row for 5 s (an adapted choice in AGENT-06) | AGENT-06 |
| 7 | Middle text switches from the description to live activity | to verify | AGENT-06 |
| 8 | `● Agent "<desc>" is waiting on its own background work · <dur>` notice | not modelled (AGENT-11) | AGENT-11 |
| 9 | Esc in an agent view with the composer focused stops the agent (`esc to stop`) | Esc on an empty composer returns to the parent | AGENT-08 (adapted: keep, see note) |

On item 9, Claude Code's Esc is the interrupt key everywhere, so stopping
the viewed agent is consistent with it. sxh's Esc-to-return is an
adaptation recorded in AGENT-08. The panel route (↓, ↑ to `main`, Enter)
must work either way. Whether Esc should follow Claude Code exactly is
left to the owner's parity rule, which says copy it.

## 7. When notifications leave (owner report, 2026-12-03)

The owner reported that agent hub notifications in sxh never disappear,
for example `cannot archive the session you are attached to`. This
section records how Claude Code 2.1.335 retires each kind of
notification, read from the binary (`cc-strings.txt`, character offsets
in brackets). It also records what sxh did and what changed (branch
`worktree-agent-a98cfcd3b94d80d07`).

### 7.1 Claude Code

**The notification store** [47347976–47355300]. Toasts, hints and
warnings above the prompt all go through one store
(`addNotification`/`removeNotification`/`processQueue`). It holds one
`current` notification, a `queue`, and `pinned` notifications.

- **Lifetime.** Each shown notification gets a timer of
  `timeoutMs ?? HRo`, where `HRo = 8000` (8 s). When the timer fires,
  `current` is cleared and the next queued notification is shown. The
  next one gets its own full timeout.
- **`priority: "immediate"`.** The new notification replaces `current`
  at once. A replaced notification that was not immediate goes back to
  the head of the queue. A replaced immediate notification is dropped,
  as are notifications whose key the new one `invalidates` (function
  `G`).
- **Other priorities wait their turn.** The order is
  `r3t = {immediate: 0, high: 1, medium: 2, low: 3}`; within a priority,
  first come, first served (function `Q`).
- **Long notifications give way.** A notification whose timeout is at
  least `gt = 3600000` (1 h), for example hints with `timeoutMs:
  2147483647`, is shown only when nothing shorter waits. When a short
  notification arrives, the long one is requeued.
- **Duplicates.** A notification whose key is already shown or queued
  is ignored, unless it carries `fold`. With `fold`, it merges into the
  existing one; if that one is on screen, its timer restarts.
- **Other mechanics.** `invalidates: [keys]` drops those keys from the
  screen and the queue. `pinned` notifications stay until
  `removeNotification`.
- **Call sites.** In a sample of the 26 `addNotification({key:…})` call
  sites, 10 are immediate and 11 medium. 14 rely on the 8 s default; the
  rest pass 3 s, 5 s, 10 s, 15 s or "until replaced".

**The agents view (fleet view) hint line** [47945304, 48080452–48092707].
The line under the dispatch input is a single `hint`/`error` slot in the
editor store, not a notification.

- Most hints have no timer: the slot is cleared when the query changes
  (each keystroke) or when the view is unmounted.
- Two hints have timers. `esc again to clear` lasts `MRo = 800` ms, and
  `Cleared · ctrl+y to restore` lasts 5 s.
- The delete confirm (`ctrl+x again to archive`, and `stopped · ctrl+x
  again to archive` after a kill) disarms after 2000 ms, and its text
  leaves with it.
- Refusals are drawn on the row itself (`deleteRefusals`, "not
  removed · <reason>"), not in the hint line.

**The footer hint `$G`** [61173567]. It tracks other sessions through the
fleet nudge store `W5t` [43797005].

- **Polling.** `W5t` polls every `sweepMs = 1e4` (10 s), only while some
  other session is live and the terminal is focused. It excludes its own
  session. It counts `needsInput` (state `blocked`, except "send a prompt
  to start") and `succeeded` (ended with success).
- **`← N done`.** When `succeeded` rises and nothing needs input, the
  footer shows `← N done` for `hee = 2500` ms (2.5 s). The `N` is in the
  success colour and ` done` is dim. `N` is the rise since the last poll,
  not a running total. It is skipped with reduced motion or a screen
  reader (`Mp()`).
- **`← N agents`.** While `needsInput > 0`, the footer shows this
  persistently, because it is a state, not a notification. The count is
  coloured for 2.5 s: warning when the count changed, success when a
  session finished. After that it is dim.
- **`← for agents`.** Shown while nothing needs input, until
  `agentsHintExpired`: `B1e`, `JCn = 1e4`, 10 s after mount [62199146].

**Summary.** Every agent notification is retired by time, by the
condition that raised it going away, or by typing. The only state that
stays is "N sessions need you", and its colour fades to dim after 2.5 s.
Dismissal is global, not per session: the counts are fleet-wide, and
viewing a session does not clear `← N done`, which simply times out.

### 7.2 sxh before the fix, and what changed

| Notification | sxh before | Claude Code | Now |
|---|---|---|---|
| Hub hint line (`cannot archive…`, `renamed`, `archive failed: …`, `grouped by state`, …) | one string, never timed; cleared only by some keys | single slot cleared on typing; notifications 8 s | `statusline.Notices` queue with the store's rules: key feedback is immediate (8 s); app results queue at high priority and end the progress notice; typing clears all but progress |
| `x again to archive` | text stayed after the 2 s arm lapsed | disarms after 2 s with its text | lasts as long as the arm; `stopped · x again to archive` re-arms for 2 s, otherwise plain `stopped` |
| `Press Ctrl-C again to exit` | text stayed after the 800 ms window | `Press … again to exit` lasts as long as the pending exit | 800 ms |
| `dispatching…`, `renaming…` | until replaced | (shown on the row) | long notice: gives way to short ones and ends at its result |
| Repeated dispatch failures | replaced | `fold` merges same-key notifications | fold: the newer failure replaces the older one |
| `← N done` | 10 s, cumulative, failed and interrupted sessions counted, shown beside `need you` | 2.5 s, the rise in succeeded sessions, hidden while any session needs input, none with reduced motion | as Claude Code |
| `← N need you` | warning colour for as long as anything waits | count coloured 2.5 s, then dim | as Claude Code (wording `need you` kept, HUB-04) |
| `← for agents` | 10 s | 10 s | unchanged |
| Row flashes (HUB-14) | 240 ms / 400 ms | (sxh addition) | unchanged |
| Main-view toasts (`m.toasts`) | one slot, each with its own 2–10 s, newest wins | queue, 8 s default, per-site timeouts | unchanged; see below |

The main-view toasts already expire. Each call site passes its own
duration, and a newer toast replaces the older one. That matches the
store's behaviour for immediate notifications, which most feedback
toasts are. Claude Code's 8 s default applies only where a call site
gives no timeout, and every sxh site gives one. Matching each site's
timeout and priority to its Claude Code counterpart (129 call sites) is
a separate sweep. The shared `statusline.Notices` queue is ready for it.

Still open:

- **Fork notices.** The fork notice panels (`kit.Notice`, from `/fork`
  and `/branch`) close on Esc or when new transcript items arrive, not
  by time. They are transcript-adjacent, not hub notifications, and are
  left as they are.
- **Footer polling.** sxh refreshes the footer counts through the event
  feed (250 ms debounce), with a 30 s overview poll as the safety net.
  Claude Code polls every 10 s while other sessions are live. The feed
  makes sxh at least as fresh, so the poll interval is not changed.

## 8. Agent detail, tasks rows and commands in an agent's view (live, 2026-12-09)

Claude Code 2.1.339 driven in tmux on 2026-12-09 (a scratch project, a
`general-purpose` agent running one long Bash call), plus the bundle of
2.1.337 where a text is quoted from code. sxh follows all of it (branch
`worktree-agent-agents2`).

### 8.1 `/tasks`

- **One running agent and nothing else**: `/tasks` opens that agent's
  detail directly, not the list.
- **Nothing running**:

  ```
  Background
  No tasks currently running
  ❯ Earlier in this session (3)
  Enter to show · Esc to close
  ```

- **Rows of ended agents** (under "Earlier in this session"):
  `Sleep job   general-purpose · started 4m ago · last active 3m ago`,
  `Long job    stopped · general-purpose · started 3m ago`. A failed one
  reads `failed · <type> · started …`.
- **Rows of running agents**: `running · <model>`; `needs input` while
  the agent waits for an approval or an answer.

### 8.2 Agent detail

```
Long job
general-purpose · 32s · 22.5k tokens · 1 tool · Haiku 5.5

Progress
› Bash(python3 -c "import time; time.sleep(280)")

Prompt
<the prompt, two lines>

← to go back · x to stop · f to foreground · Enter/Space to close · Esc to close
```

- The stats line is `type · elapsed · tokens · N tools · model`; the
  branch follows for an agent isolated in a worktree.
- `Progress` lists the last five tool calls as `Tool(argument)`, the
  newest marked `›`, older ones indented.
- A finished agent shows its result and the hint `← to go back ·
  Enter/Space to close · Esc to close`.
- Enter and Space close the detail (they do not open the agent's view).
- After a stop: the transcript notice `● Agent "Long job" was stopped by
  user` and the footer hint `↓ to resume subagent`.

### 8.3 An agent's view

- The view opens with a subtle `› From main` row right above the agent's
  prompt (colour 246; the prompt keeps its `❯` and band):

  ```
  › From main
  ❯ Run the Bash command python3 -c "import time; time.sleep(90)" …

    Running 1 shell command · 31s…
    ⎿  $ python3 -c "import time; time.sleep(90)" (29s)
  ```

- Composer placeholder `Message @general-purpose…`; panel hints `enter
  to view · x to stop` and `↑/↓ to select`.
- **Commands typed in the view** (also in the documentation, "Observe and
  steer running forks"):
  - `/btw`, `/back`, skills and custom commands stay in the view.
  - `/model` and `/fast` are not run: a notice says `/model changes the
    main conversation's model, not this agent's` (`/fast`: `… fast mode,
    not this agent's`), and the typed text stays in the composer.
  - `/compact`, `/clear` and `/rewind` ask first:

    ```
    /compact acts on the main conversation, not this agent
      Run /compact on the main conversation
    ❯ No, cancel
    Enter to confirm · Esc to cancel
    ```

  - Every other built-in command (`/context`, `/help`, …) leaves the view
    and runs on the main conversation.

### 8.4 Waiting notice (bundle 2.1.337, `enqueueAgentNotification`)

A background agent that stops while a shell of its own still runs is
announced to the parent model with a `<task-notification>` whose summary
is `Agent "<description>" is waiting on its own background work`, status
`completed`, and the note `This agent stopped with background work of its
own still running. It may resume on its own when that work completes or
reports, and the same task-id notifies again if it does; the result below
may be interim.` The transcript row is `● Agent "<description>" is waiting
on its own background work · <elapsed>`.

### 8.5 Fork rules and the fork gate (bundle 2.1.337)

- A fork that forks: `Fork is not available inside a forked worker.
  Complete your task directly using your tools.`
- A fork with `isolation: "remote"`: `Fork cannot use isolation: "remote"
  — a remote session cannot inherit the conversation context. Omit
  isolation (or use "worktree"), or spawn a named agent type for remote
  work.`
- `CLAUDE_CODE_FORK_SUBAGENT=0` removes `fork` from the Agent tool: the
  description says `When using the Agent tool, specify a subagent_type
  parameter to select which agent type to use. If omitted, the
  general-purpose agent is used.`, and interactive sessions offer
  `run_in_background` again.
- `/subtask` is started by the user and is not counted against the limit
  of running agents.

### 8.6 `--worktree --tmux` (bundle 2.1.337, `gca`, `Oi`, `XWr`)

- Errors before anything is created: `Error: --tmux requires --worktree`;
  `Error: tmux is not installed.` followed by the install hint of the
  platform (`Install tmux with: brew install tmux`; `Install tmux with:
  sudo apt install tmux (Debian/Ubuntu) or sudo dnf install tmux
  (Fedora/RHEL)`).
- Without a worktree name one is made up:
  `<swift|bright|calm|keen|bold>-<fox|owl|elm|oak|ray>-<4 base36>`.
- The tmux session is named `<repo folder>_<worktree branch>` with `/`,
  `.` and `#` replaced by `_`. Outside tmux: `tmux new-session -A -s
  <name> -c <worktree> -- <command>`; inside tmux: a detached
  `new-session -d` unless `has-session` finds it, then `switch-client`.
- ExitWorktree works on the session's worktree whether `--worktree` or
  EnterWorktree made it (one store, `ui()`). `keep` appends ` Tmux
  session <name> is still running; reattach with \`tmux attach -t\` and
  that name.`; `remove` runs `tmux kill-session -t <name>`.
- From a subagent with its own worktree both tools refuse:
  `ExitWorktree cannot be called from a subagent with a cwd override
  (isolation: "worktree" or explicit cwd) — it would mutate the parent
  session's process-wide working directory. This agent is already
  isolated; use Bash with \`cd\` for directory changes within it.`
- The client inside gets `CLAUDE_CODE_TMUX_SESSION`, `_PREFIX` (from `tmux
  show-options -g prefix`) and `_PREFIX_CONFLICTS` (the prefix is one of
  C-b C-c C-d C-t C-o C-r C-s C-g C-e) and shows at start `tmux session:
  <name> · detach with <prefix> d`, or `… <prefix> <prefix> d (press
  prefix twice - Claude uses <prefix>)`. sxh: `SXH_TMUX_*`, a start toast.
- Not taken over: iTerm2 native panes (`tmux -CC`), which sxh does not
  have (`--tmux=classic` is its only mode).
