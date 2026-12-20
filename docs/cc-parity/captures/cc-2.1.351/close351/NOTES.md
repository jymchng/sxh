# close351: closing the side-by-side harness (2026-12-18 to 2026-12-20)

Claude Code 2.1.351 (`~/.local/share/claude/versions/2.1.351`), offline:
scratch `HOME` and `CLAUDE_CONFIG_DIR`, a dummy `ANTHROPIC_API_KEY`,
`HTTPS_PROXY` on a dead local port. Paths are replaced (`/tmp/probe-ws`,
`/RUN`); no key, host name or e-mail address is in the files.

## /feedback and /bug switches (`feedback-*.txt`)

Interactive, in tmux (`tmux -S <socket>`, 120x40), `ANTHROPIC_BASE_URL`
on a dead port (no model call is made), the folder trusted in advance;
the command typed, Enter, the screen captured 3 s later
(`capture-pane -p`).

| File | Environment | Typed | Answer |
|---|---|---|---|
| feedback-a.txt | `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` | /feedback | `/feedback has been disabled via the CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC environment variable` |
| feedback-b.txt | none of the three | /feedback | the form `Submit feedback / bug report`, `Describe the issue` |
| feedback-c.txt | all three set | /feedback | `… via the DISABLE_FEEDBACK_COMMAND environment variable` |
| feedback-d.txt | traffic variable and `DISABLE_BUG_COMMAND=1` | /feedback | `… via the DISABLE_BUG_COMMAND environment variable` |
| feedback-e.txt | all three set | /bug | `/bug has been disabled via the DISABLE_FEEDBACK_COMMAND environment variable` |
| feedback-f.txt | `DISABLE_BUG_COMMAND=1` | /bug | `/bug has been disabled via the DISABLE_BUG_COMMAND environment variable` |

So the order is DISABLE_FEEDBACK_COMMAND, DISABLE_BUG_COMMAND,
CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC, and each switch turns both
commands off. The commands stay in the `/` menu.

## The guide agent's prompt (`guide-prompt.txt`)

From the parity harness (`scripts/parity/run.sh --run '^guide'`,
scenario `tests/parity/scenarios/guide.json`): the claude-code-guide
subagent's request, its third system block (after the billing block and
the identity line). Two runs: the scenario as it is (every harness run
sets `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`), and a one-off variant
with the variable empty (not kept in the scenario file). What the file
shows:

- the block starts with the agent's prompt, no newline before it (the
  main conversation's second block starts with one);
- the last guideline is the issues page when /feedback is off and
  `direct the user to use /feedback …` when it is on;
- the "Available custom skills" list is in the order of Claude Code's
  command list: its bundled skills, the built-in plugin's
  plugin-authoring, then the built-in prompt commands init, statusline,
  security-review, insights, team-onboarding; with the variable unset
  /design-sync is listed too;
- the privacy paragraph ("You must treat information you learn about the
  user …") is sent only with the variable set (also absent from the
  main prompt of plain/api-all-traffic.json).

## The Bash text in auto mode (`bash-text-auto-mode.tsv`)

From the full harness run of 2026-12-20: every run whose requests carry
`safeguards`, with its model, whether the auto-mode notice ("While auto
mode is active: …") is in the request, whether the notice has the Bash
paragraph ("You can do much of your work through the Bash tool …"), and
whether the Bash tool's description has the bullet "- IMPORTANT: Avoid
using this tool to run `cat`, `head`, `tail`, `sed`, `awk`, or `echo`
commands, …". The bullet is absent exactly where the notice has the Bash
paragraph (claude-opus-5-5 in auto mode); every other run of the harness
(about 90, all modes and models) has it.

## The order of results with a background agent (`agent-result-order.txt`)

`claude -p --output-format stream-json --verbose`, scenarios `agent`
(the main turn's last answer held 1.5 s by the stub, so the subagent
ends first) and `agent/slow-sub` (the subagent's answer held 2.5 s, so
it ends after the main turn). Each line is one stdout message.

- Subagent first: the first result is written when the main turn ends
  and counts the three calls made until then (300 input tokens); the
  notification turn's result has the fourth call in
  `model_usage_since_last_result`.
- Subagent last: the first result is held until the notification turn
  has ended; it is built when written (modelUsage of the whole run,
  `model_usage_since_last_result` with all four calls,
  `subagent_stats.completed` 1), and the second result's
  `model_usage_since_last_result` is `{}`.

## Probes beyond the harness (2026-12-20)

Made with the harness runner on scratch scenario files (not in the
repository): `parity-run -cc <2.1.351> -sxh <sxh> -scenarios <dir>`,
the stub as in every harness run, scratch HOME and working directory.

- `models/`: `plain` with `--model <id>` for ten models, default and
  auto mode (`-p --output-format json`). `<model>.system.txt` is the
  last system block Claude Code sent (memory path replaced by
  `/SCRATCH/...`); `models.tsv` has one row per run: effort, whether a
  message carries `output_config` (per-turn-control), the betas, which
  prompt, how the notices go, whether the agent listing ends with the
  sentence on parallel agents, the tool texts' wording, the auto-mode
  Bash paragraph and the Bash bullet.
- `after-tool-results.txt`: a scenario of five tool rounds (one Bash
  call, two Bash calls in one response, one Bash, one Read, one Bash),
  `-p --output-format stream-json --allowedTools Bash,Read --model <id>`
  for claude-fable-5-1, claude-mythos-5-1, claude-opus-5,
  claude-opus-5-5 and claude-sonnet-5: the layout of each request's
  messages. It shows the total tokens reminder in a system message with
  the cache breakpoint, and the request-only note of claude-fable-5-1
  and claude-mythos-5-1.
- In the same runs, the two Bash calls of round two (`echo two-a`,
  `echo two-b`) came back second call first in all five Claude Code
  runs, in the stream and in the next request; and the Read's
  `permission_decision.reason_type` was "rule". sxh differs in both
  (docs/cc-parity/knowledge/03-tools.md, last two lines).
- After the fixes sxh's requests matched Claude Code's in these runs
  except for owner decisions (attribution, product name, feedback URL,
  init's AGENTS.md), the two points above and timed footer hints.

