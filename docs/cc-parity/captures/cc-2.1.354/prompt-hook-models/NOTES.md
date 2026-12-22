# The models of a prompt hook on Stop

Claude Code 2.1.354, offline (2026-12-22, OWN-106): `env -i`, a new `HOME`
and `CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port. Scripted
answers. The files list, per request, what was new in its messages; the
user name in paths is replaced by a placeholder.
`CLAUDE_CODE_MAX_RETRIES=1`.

- `requests.txt`: per case the models of the requests in order; the
  first is the turn itself.
- Without a `model` the hook runs on the session's model behind a
  gateway and on Haiku with the first-party URL. Any failure moves on:
  hook model, session model, then the older models of the session's
  alias, or `--fallback-model`. A session model given by its full id
  has no older ones.
- `model: opus` in a hook is sent as it is.
