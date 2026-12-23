# Sideways scrolling of wide tables and code (2.1.354)

Made 2026-12-22 and 23 for OWN-112, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The user
name is replaced by one of the same length.

**It was never seen running.** `hs.a.1.txt` is a wide table and wide code
in fullscreen with `CLAUDE_CODE_HORIZONTAL_SCROLL=1`; `hs.a.67.txt` the
same screen after four sideways wheel events over the table (nothing
moves). The same with `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL=1`, the
renderer switches, `TERM` of ghostty, a terminal that answers as iTerm2
or kitty, and all cached feature flags of the test's own `.claude.json`
on. The changelog and the names in the bundle (`scrollSites`,
`CLAUDE_CODE_HORIZONTAL_SCROLL`) are all there is.
