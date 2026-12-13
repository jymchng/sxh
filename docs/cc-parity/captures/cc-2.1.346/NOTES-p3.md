# Gap wave P3 probes of Claude Code 2.1.346 (2026-12-13)

How every capture in the folders below was made: the linux-x64 binary of
the named version (2.1.346 unless a file name says 2.1.340 or 2.1.345),
`env -i` with HOME and CLAUDE_CONFIG_DIR on a fresh copy of the onboarded
parity home, `ANTHROPIC_BASE_URL` on a local recording stub of the
Messages API (a gateway host, not api.anthropic.com), a dummy API key,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, a dead `HTTPS_PROXY`. Never
logged in. `-p "say hi"` unless stated; terminal sessions ran in tmux on a
private socket, 110x40.

The `*.json` files are one recorded request each, shortened and scrubbed:
long texts are cut ("… [N characters in all]"), `tools` lists names only,
uuids are zeros, the device id is 64 `d`, other 32-digit ids are `a`.
`body_keys` is the body's key order as sent.

| Folder | Facts | Notes |
|---|---|---|
| `auth-and-betas/` | 01:9, 16:36, D346-03 | [NOTES](auth-and-betas/NOTES.md) |
| `extra-body/` | 01:8, 09:93 | [NOTES](extra-body/NOTES.md) |
| `api-refusals/` | D346-20 | [NOTES](api-refusals/NOTES.md) |
| `title/` | D345-30 | [NOTES](title/NOTES.md) |
| `auto-memory-toggle/` | 02:44 | [NOTES](auto-memory-toggle/NOTES.md) |
| `memory-files/` | 02:47 | [NOTES](memory-files/NOTES.md) |
| `demo-mode/` | 16:34 (OWN-041) | [NOTES](demo-mode/NOTES.md) |
| `misc-env/` | 16:108 | [NOTES](misc-env/NOTES.md) |
