# Fast mode and Opus 5.6 (2.1.354)

Made 2026-12-22 for OWN-106, offline: `env -i`, a new HOME and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. Home paths
are replaced by placeholders of the same length.

`results.txt`: one `###` line per scenario file (its options), one `-` line
per variant with its options (cut at 900 characters), then each request
that carries tools as `-> model effort max_tokens [fast]`, in the order
it arrived, and the texts seen on screen or in the stream.

- gp, fq: which model a `-p` session with `fastMode` uses, by where the
  setting and the model come from (user `settings.json`, project, local,
  `--settings`, environment, `availableModels`).
- fm, fw: terminal sessions of the harness: `/fast`, `/model`, the
  picker's line and the notices about ten seconds after the start.
- el, em, en: effort settings of other files than the user's.

`CLAUDE_CODE_SKIP_FAST_MODE_NETWORK_ERRORS=1` makes fast mode available
without an account; `Use /fast to turn on fast mode (Opus 5.5).` in the
picker was seen with it only.
