# ExitPlanMode call rows: Claude Code 2.1.341 (OWN-014 P1)

## How the captures were made

2026-12-12, Claude Code 2.1.341 (the linux-x64 binary) in tmux on a private
socket (`tmux -S`), with HOME and CLAUDE_CONFIG_DIR set to a fresh copy of an
onboarded parity home under `/tmp/salvtui/c/<case>/home`, the workspace
`/tmp/salvtui/c/<case>/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API (it answers a prompt `cap-<name> go` with a
fixed script of text, thinking and tool calls), a dummy key, never logged in.
`*.txt` is `capture-pane -p`, `*.ansi` is `capture-pane -e -p` (colours).
The code read beside the captures is the 2.1.337 bundle (2.1.341 ships
bytecode; its strings were checked to be the same).

The stub calls a Write of a plan file under `~/.claude/plans` (or not, for
the "no plan" cases) and then ExitPlanMode; 100x40.

## Files and what they show

- `dialog.txt`: the approval dialog is open. The transcript has **no row
  for the ExitPlanMode call** while it waits.
- `approved.txt/.ansi`: answer 1 or 2. `● Approved Claude's plan` (the
  bullet in the plan colour, 256-colour 73; the text in the default
  colour), then dim (246) `  ⎿  Plan saved to: ~/.claude/plans/<name>.md ·
  /plan to edit`, then the plan as Markdown at indent 5, the whole plan.
  `approved-verbose`: after ctrl+o, the same rows (the Write above shows
  its full path).
  The approved call is removed from the API conversation; a system text
  "## Exited Plan Mode ..." follows (seen in the stub's request log).
- `rejected.txt/.ansi`: answer 3 with feedback typed. Dim `  ⎿  Rejected
  Claude's plan:` and the plan in a round box drawn in the plan colour
  (73), as wide as the plan's widest line and at least as wide as the
  title row. The feedback text is not drawn. No `●` row of its own: the
  `⎿` row hangs under the previous tool group.
- `esc.txt`: Esc at the dialog gives the same rejected rows.
- `rejected-long.txt`: a 30-line plan, rejected: **all 30 lines are in the
  box**. The earlier knowledge-base statement "cut at 4 lines" is not what
  2.1.341 draws.
- `no-plan-dialog.txt`, `no-plan-exited.txt`: ExitPlanMode with no plan
  file; "Yes" gives `● Exited plan mode`.
- `no-plan-no.txt`: no plan file and "No": the box holds `No plan found`.
- `ctrlc.txt`: the first Ctrl+C at the dialog changes nothing.

Not reproduced live: `Interrupted · no decision saved on Claude's plan:`
above the same box (a call whose result is missing after an interrupt);
the wording and layout are from the 2.1.337 code (the rejected renderer
with the "interrupted" flag) and the string is present in 2.1.341.

sxh reads "Claude" as "sxh" and draws these rows in
`internal/tui/app/interaction_items.go` (planRows); tests
`internal/tui/app/planrows_test.go`.
