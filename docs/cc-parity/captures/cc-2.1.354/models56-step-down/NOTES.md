# Step down of a family alias over two models (2.1.354)

Made 2026-12-22 for OWN-106, offline: `env -i`, a new HOME and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. Home paths
are replaced by placeholders of the same length.

`results.txt`: one `###` line per scenario file (its options), one `-` line
per variant with its options (cut at 900 characters), then each request
that carries tools as `-> model effort max_tokens [fast]`, in the order
it arrived, and the texts seen on screen or in the stream.

- sd: one `-p` turn; se, sg: several turns of a stream-json session (sg:
  after an answer of the model stepped down to). The script rules give
  the HTTP status of each model.
