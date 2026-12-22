# sandbox.filesystem.deny and .allow (OWN-112, 2026-12-22)

Claude Code 2.1.354 offline: a new `HOME` and `CLAUDE_CONFIG_DIR`, a dummy
API key, `ANTHROPIC_BASE_URL` on the parity stub (tests/parity/stub),
`HTTPS_PROXY` on a dead port, bubblewrap and socat on the `PATH`. The stub
answers each request with the next tool call; `-p --input-format stream-json`.
`B/w` is the project, `B/home` the home, `B/out` a folder beside them. The
settings files that a run needs are written by its `setup` line. User and
host names are replaced by placeholders of the same length.

Each line: `RUN` (result), `ERR` (refused or failed) or `ASK`, the call, the
result and what it changed on disk. "Can't create file at … .git/glab-cli"
in dn2 is a race with the project being set up again, not a decision.

- `dn1`, `dn2`: deny with and without `access: "write"`, allowRead, allow and
  allowWrite inside, links, `..`, renames, the file tools.
- `dw1`: denyWrite against a deeper allowWrite.
- `in1` to `in4`: entries that cannot be read, in deny and allow.
- `mg1` to `mg5`: the same from the managed tier (`--managed-settings`). A
  managed settings file in /etc was not measured.
- `mx1`, `mx2`: deny beside ask, with a saved yes.
- `pr1`: a project's entries. `ru1`: permission rules on a denied path.
- `st1`: the strict sandbox and a project's lists.
- `up1` to `up3`: relative paths, a project inside a denied folder.
