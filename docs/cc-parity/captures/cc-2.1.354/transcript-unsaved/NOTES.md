# A transcript that cannot be saved (D354-32)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

Before the start, or during the session, something was put in the way of
`~/.claude/projects` or of the project's folder in it: a file, a broken
link, or no write permission (`chmod 500`).

Terminal, below the input box, after the first prompt (or once it breaks):

- a file or a broken link: `⚠ Can't save this conversation · check for a
  file or broken link blocking any part of ~/.claude/projects/<slug>`
- no permission: `⚠ Transcript writes are failing (permission denied —
  EACCES) · recent messages may not be saved for resume`

Print mode (text and stream-json), exit status 0: nothing for a file or a
link; without permission, on standard error: `Warning: Claude Code couldn't
save this session's transcript under <config folder> (permission denied,
EACCES). If you resume this session, some or all of this conversation may
be missing. Check that this system user can write to that folder and the
folders and files in it. If another user owns them, set CLAUDE_CONFIG_DIR
to a folder that only this user can open. To run without saving and without
this warning, use --no-session-persistence.`

Not measured: a full disk and a used-up quota (`no space left on device`
and `disk quota exceeded` are in the string table).
