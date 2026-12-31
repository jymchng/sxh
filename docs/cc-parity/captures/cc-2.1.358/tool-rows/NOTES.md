# Rows of unusual tool calls (Claude Code 2.1.358, OWN-139)

Made 2026-12-31 with the parity harness (recording stub, no network, a new
home a run), tmux: `scripts/parity/gen-oddscreen.py`, scenario `scrtool2`.
`rows.txt` has each call's rows, and with `-ctrlo` its detailed view.

What was learned: `docs/cc-parity/knowledge/14-tui.md`, "Tool rows". Tests:
`TestWriteAndEditRows358`, `TestBashDetailedRows358`,
`TestCheckInputControlCharacters`, `TestUnseenEditNote`.
