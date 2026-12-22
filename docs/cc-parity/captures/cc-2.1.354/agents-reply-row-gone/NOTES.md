# The reply box of `claude agents` when its row goes (D354-47)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

Three to five background sessions (`claude --bg`), the agents view in tmux,
the reply box opened with Space; then `claude rm <id>` of that session from
another shell.

- With text typed (`half a rep`): the box closes, the first row (the group
  header) is selected and the text is gone. What is typed next (`ly`) goes
  to the field for a new session, not to another session; Enter says `Too
  short. Describe the task`. The same for the last row and one in the
  middle.
- With an empty box: the box stays open on the row now at that place.

The screens were read, not kept.
