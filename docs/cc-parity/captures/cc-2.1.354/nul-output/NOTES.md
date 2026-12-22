# NUL bytes in a command output (D354-65)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

The commands `printf 'a\0b\0\0c\0'`, `printf 'e\0rr' >&2; exit 3`,
`printf '\0'` and others: each NUL byte reaches the model as a space
(standard output and standard error alike), trailing ones are trimmed, and
an output of NUL bytes only reads `(Bash completed with no output)`. Other
control characters stay. The file a long output is saved to keeps them.
