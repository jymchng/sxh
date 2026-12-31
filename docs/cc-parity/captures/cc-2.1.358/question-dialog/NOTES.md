# The question dialog (Claude Code 2.1.358, OWN-139)

Made 2026-12-31 with the parity harness (recording stub, no network, a new
home a run), tmux at 120, 100, 60 and 44 columns and 14 to 60 rows:
`scripts/parity/gen-oddscreen.py`, scenarios `scrask` to `scrask8`, one
screen after every key. `dialogs.txt` has a few of them whole.

What was learned: `docs/cc-parity/knowledge/14-tui.md`, "The question
dialog". Tests: `question_keys358_test.go`, `question_small_test.go`,
`question_other_test.go`, `TestWrapRows`.
