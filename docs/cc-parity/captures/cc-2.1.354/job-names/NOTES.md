# Names and status summaries of background sessions (2.1.354)

Made 2026-12-22 and 23 for OWN-112, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The user
name is replaced by one of the same length.

`claude --bg "Fix the parser of the calculator and tell me when it is done"`;
the model runs one Bash command, then answers.

- `names-over-time.txt`: the name in `state.json` and in
  `claude agents --json` while the command runs (1) and after the turn (2),
  then the requests with time, model and max_tokens. `ok`: the label
  request is answered with `"Calculator Parser"`; `bad`: with "I cannot
  name this"; `long`: with six words; `named`: started with `-n mine`.
- `requests-fgh.txt`: the requests by environment. f:
  `ANTHROPIC_DEFAULT_HAIKU_MODEL=claude-sonnet-4-5` and an extra body of
  `{"inference_geo":"us","foo":1}`; g: Haiku 4.5 as small model and
  `inference_geo` null; h: the same with `""`.

Not measured: api.anthropic.com without a base URL (which small model it
takes there).
