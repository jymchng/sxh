# Up with a slash command in the queue (D354-33)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

`up.sh` queues the inputs behind a slow turn, then presses Up twice.
`screens.txt` has the screens (`#### a|b|c`: what was queued).

- `!` input is never taken back.
- Of the rest, Up takes the entries behind the last slash command that has
  a message behind it: `/clear`, `after` gives `after`; `b`, `/clear`,
  `mid`, `/compact`, `after` gives `after`, and the next Up `mid` and
  `/compact` above it. `b`, `/clear` and `/clear`, `/compact` come back
  whole.
- With a draft in the box nothing is taken when the first entry would be a
  slash command: Up then goes to the history.
