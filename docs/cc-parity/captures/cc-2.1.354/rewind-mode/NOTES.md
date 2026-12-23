# /rewind: the list, its actions and the permission mode (2.1.354)

Made 2026-12-22 and 23 for OWN-112, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The user
name is replaced by one of the same length.

`screens.txt`, first part: prompts sent in auto, plan, accept edits and
manual mode, then `--continue` (and in the second half `/branch`), then
`/rewind` to each prompt from the last one back. `-> p-x from y` is the
prompt picked and the mode before; the next line is the footer after. The
current mode stays, but a plan mode prompt turns plan mode on, and a
prompt of another mode ends plan mode. In the run a prompt was sent in,
`/rewind` brings its own mode back (not in this file).

Second and third part: the list of twelve prompts at 120 by 40 and 80 by
20, the actions, and Esc on them (back to the prompt they were opened
for). Enter on `(current)` closes the list.
