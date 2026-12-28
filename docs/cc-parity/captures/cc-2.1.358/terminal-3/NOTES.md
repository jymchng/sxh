# Terminal, third round (OWN-122)

Claude Code 2.1.358, 2026-12-28, in tmux (private socket), offline: an
isolated home and `CLAUDE_CONFIG_DIR`, a dummy API key,
`ANTHROPIC_BASE_URL` on the parity stub (`tests/parity/cmd/parity-stub`)
and `HTTPS_PROXY` on a closed port. Screens are `tmux capture-pane -p`,
trailing spaces removed. The home path is replaced by a placeholder
(`<cwd>`, `<home>`, `<config>`). sxh ran beside it with the same keys;
the facts are in `docs/cc-parity/knowledge/14-tui.md`, "Third round,
terminal (OWN-122)", and `04-permissions-and-modes.md`.

The stub answers a prompt by its name with one tool call; for the Bash
table each name carried one command (`--permission-mode default`, each
prompt refused with Esc before the next).

| File | What |
|---|---|
| `bash-second-answer.txt` | The second answer of the Bash permission prompt for some eighty commands, and what three of the answers wrote to `.claude/settings.local.json`. |
| `shell-header-time.txt` | The header and the result row of a running `sleep 25` (`Sleeping longer · Ns` and `$ sleep 25; echo slept (Ns)`), read from the screen as fast as the loaded machine allowed; only the changes are listed. |
| `context-mcp.txt` | `/context all` after one call of an MCP tool (a test server with four tools and instructions), the rows of later `/context` runs, and the count requests the stub received. |
| `mcp-image-and-plan.txt` | The detailed view of an MCP result with an image; ExitPlanMode called outside plan mode; a background agent's end and the row after its wake-up turn. 150 columns. |
