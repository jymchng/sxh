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
