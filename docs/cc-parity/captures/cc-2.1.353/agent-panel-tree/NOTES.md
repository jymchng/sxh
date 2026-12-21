# Claude Code 2.1.353: the agent panel's tree of background agents (OWN-096, AGENT-37)

Probe of 2026-12-21 (agent bgtree). Claude Code 2.1.353
(`/root/.local/share/claude/versions/2.1.353`) ran offline in tmux
(`tmux -S /var/tmp/bgt/t.sock`, 120×40; `*.txt` is `capture-pane -p`,
`*.ansi` is `capture-pane -e -p`) under `env -i`, with a scratch HOME
`/var/tmp/bgt/cc/home` (not a real home), `CLAUDE_CONFIG_DIR` in it
(onboarding, the key question and the folder's trust answered in
`.claude.json` as the parity harness does), settings allowing `Bash`,
`Agent` and `Read`, `--permission-mode default` (auto mode's server check
does not pass a stub), a dummy API key, the parity stub
(`tests/parity/cmd/parity-stub`) as `ANTHROPIC_BASE_URL` with
`stub-script.json`, `HTTPS_PROXY` to a dead local port and
`NO_PROXY=127.0.0.1,localhost`. Paths under `/var/tmp/bgt` are scratch
paths; no capture holds a home path, a host name, a key or an e-mail
address.

The script: `spawnparent please` makes main start one background agent
"Coordinate the kids" (P). P starts four background agents (K1 "Building
sxh binary", K2 "Searching auth code", K3 "Editing agent panel", K4
"Running keybinding tests") and then runs `sleep 420`. K1 starts two
background agents (G1 "Grand alpha work", G2 "Grand beta work") and runs
`sleep 380`; K2…K4 run `sleep 360`, G1 and G2 `sleep 400`. Every other
request (the background agents' progress summaries) gets the stub's
default text `Working on it`, which is why most activities read so.

| File | Keys | What |
|---|---|---|
| cc-04-view-child, cc-06-view-kid1 (top) | | the viewed agent's transcript: `› From main` (`› From another agent` for K1) above `❯ <its prompt>`, then `● 4 background agents launched (↓ to manage)` with `├`/`└` rows of the descriptions; the composer rule ends in the agent's description (`──── Coordinate the kids ─`) |
| cc-01-main | (after the prompt) | main view: `● main`, one row `◯ general-purpose (+6)  Coordinate the kids …  14s · ↓ 110 tokens`: `(+6)` counts every agent below P (4 + 2) |
| cc-02-focus-main | ↓ | `❯ ● main`, hint `↑/↓ to select` |
| cc-03-sel-child | ↓ | P selected: hint `enter to view · x to stop · ctrl+x ctrl+k to stop all agents`: stop-all with one row, because seven agents run (the count is over every agent, not the rows) |
| cc-04-view-child | Enter | viewing P: `◯ main`, `❯ ● general-purpose` (P, no `(+6)`), then `├ ◯ general-purpose (+2)` (K1), `├ ◯ …` (K2, K3), `└ ◯ …` (K4). The name column is 2 columns wider (17 + `(+2)`… = the widest of 2×depth + name + suffix) and the connector takes its first 2 columns, so the activity and status columns stay aligned |
| cc-05-sel-grandchild-row | ↓ | K1 selected: `❯ ├ ◯ general-purpose (+2)` |
| cc-06-view-kid1 | Enter | viewing K1: `◯ general-purpose` (P, depth 0), `❯ ├ ● general-purpose` (K1, no `(+2)`), `    ├ ◯` / `    └ ◯` (G1, G2: two spaces per level past the first, then the connector), `├ ◯` (K2); 7 rows, window of 5, `↓ 2 more` |
| cc-07-scrolled-bottom | ↓ ×4 | K3 selected (row 6 of 7): window rows 2-6, `↑ 1 more` at the end of the main row, `↓ 1 more` under. K1's parent (P) is above the window: K1, K2 and K3 have no connector and the full name column; G1 and G2 keep theirs (K1 is in the window) |
| cc-08-sel-grandkid | ↑ ×3 | G1 selected: `❯   ├ ◯ general-purpose`; the window is back at the top (it follows the selection, Claude Code's h4i) |
| cc-09-view-grandkid | Enter | viewing G1: `◯ general-purpose` (P), `└ ◯ general-purpose` (K1, the only listed agent of P now), `❯   ├ ● general-purpose` (G1), `    └ ◯` (G2). K2…K4 are not listed: only the viewed agent's own agents, its parent's (its siblings and itself) and its ancestors are |
| cc-10-grandkid-up2 | ↑ ×2 | P selected while G1 is viewed |
| cc-11-after-kids-done | ↓ Enter (K1 viewed), wait ~4 min | K2…K4, G1 and G2 completed and left at once; P and K1 completed too (glyphs green, 114; elapsed frozen) but stay listed: they are the viewed agent and its ancestor. Hint `↑/↓ to select` without stop-all (nothing runs) |
| cc-12-main-after-done | ↑ ↑ Enter | main: the panel is gone; footer `/tasks to see subagents` |

Two more runs, same set-up, waiting agents: `stub-script-waiting.json`
(P and K1 end their turn with a text while their agents run; K2…K4, G1
and G2 run `sleep 240`). `cc2-01-main-parent-turn-ended` is the main
view of the run before it (P's turn ended, K1 still in a Bash call).

| File | Keys | What |
|---|---|---|
| cc2-01-main-parent-turn-ended, cc3-01-main | (after the prompt) | P waits on its agents: `◯ general-purpose (+6)  waiting on 4 subagents · Coordinate the kids · since 3:24 AM`, no status column (the label, the agent's own description, since when; `subagent`, not `agent`) |
| cc3-02-view-parent | ↓ ↓ Enter | viewing P: K1 waits too, `├ ◯ general-purpose (+2)  waiting on 2 subagents · Building sxh binary · since 3:24 AM` |
| cc3-03-view-kid1 | ↓ Enter | viewing K1: its row and P's keep the waiting text |

The bundle of 2.1.353 holds bytecode and a string table only, so the code
was read in 2.1.337's (`.cc-bundles/bundle-2.1.337.js`, which already had
the tree; the captures show 2.1.353 does the same):

- `bPo(tasks, viewingId)`: the rows are the agents whose nearest listed
  ancestor (`Kb`) is the viewed agent or the viewed agent's parent, plus
  the viewed agent and its ancestors (`qDn`, the path); grouped under
  their listed parent, each group by `startTime`, depth first.
- `Kb` skips an ancestor that is a completed background agent not on the
  path (`z5o`): its agents move up to the next listed ancestor.
- `tlt`: the depth (listed ancestors); `nlt`: per agent, the agents below
  it that are not completed-and-quiet; `kMo(n)` = `` ` (+${n})` ``, not on
  rows of the path (`Sa.has(id) ? 0`).
- Label width `qs = min(28, max(4, 2*depth + width(name) + width(suffix)))`.
- Connector (`treeConnector`): when depth > 0 and the parent's row index
  is at least the window's start: `"  ".repeat(depth-1) + (a later row has
  the same parent ? nP.branch "├" : nP.last "└") + " "`; drawn dim unless
  the row is selected or viewed; the name box is `labelWidth - width(connector)`.
- Stop-all hint: `F(Object.values(tasks), DMo) > 1` (every running agent
  task, listed or not).
- Waiting row (`clt` → `Eat`): `label = "waiting on " + [NRn(shells and
  monitors: "1 shell", "2 monitors"), "N subagent(s)"].join(", ")`
  (just `waiting` when there is none); the row's activity is `[label,
  description, since <time>].join(" · ")` and the status column is empty.
