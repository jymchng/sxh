# Bundled skills, 2.1.353 against 2.1.354

Made 2026-12-22 for OWN-106, offline: `env -i`, a new HOME and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. Home paths
are replaced by placeholders of the same length.

The prompt each skill sends for `/<skill> <arguments>` in `-p`, taken from
the request, 2.1.353 against 2.1.354.

- `unchanged.txt`: every case, same or changed.
- `claude-api_0.diff`: `/claude-api` without arguments.
- `doctor_prompt-audit.diff`: `/doctor prompt-audit`.

The skills' files as 2.1.354 unpacks them are in
`internal/bundledskills/skills/claude-api/files`. `update-config` differs
in its settings schema only. `keybindings-help` was not captured.
