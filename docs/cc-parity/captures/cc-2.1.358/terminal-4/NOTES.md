# Terminal, fourth round (OWN-122)

Claude Code 2.1.358, 2026-12-28, in tmux (private socket), offline: an
isolated home and `CLAUDE_CONFIG_DIR`, a dummy API key,
`ANTHROPIC_BASE_URL` on the parity stub (`tests/parity/cmd/parity-stub`)
and `HTTPS_PROXY` on a closed port. Screens are `tmux capture-pane -p`,
trailing spaces removed, empty rows squeezed. sxh ran beside it with the
same keys; the facts are in `docs/cc-parity/knowledge/14-tui.md`, "Fourth
round, terminal (OWN-122)". The colour screens of this round are in
`../colours/screens` (see its NOTES).

The stub answers `hello…` with `Done.` at once and `zwait …` with a text
after 150 s (a session that stays at work).

| File | What |
|---|---|
| `status-auto-mode-server.txt` | The `Auto mode server` row of `/status` after each change of the permission mode. |
| `two-agents.txt` | Two background agents that end in two wake-up turns, and the time row after the second. |
| `agents-80.txt` | A session started with `--permission-mode default`, one prompt, ← (the agents view), then three tasks typed there: `zwait one`, `zwait two`, `hello again`. 80×34. |
| `bg-session-opened.txt` | Enter on the `done.` row of that view (the session `hello again` started): `@claude · <folder>` in the header, the recap row, the name on the prompt's rule, and manual mode. |
| `agents-80-alt-up.txt` | Back in the view (←), alt+↑: the cursor on the group's header. |
| `agents-80-help-header.txt` | `?` with the cursor on a header. |
| `agents-80-ctrl-x.txt` | Down twice, Ctrl+X on a row under Working: the session is stopped and listed under Completed. |
| `agents-60.txt`, `agents-60-help-row.txt` | The same view after the window was made 60 columns wide, and `?` on a session's row. |
