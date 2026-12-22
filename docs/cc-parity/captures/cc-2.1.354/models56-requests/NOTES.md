# Requests of the 5.6 models and their aliases (2.1.354)

Made 2026-12-22 for OWN-106, offline: `env -i`, a new HOME and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. Home paths
are replaced by placeholders of the same length.

`results.txt`: one `###` line per scenario file (its options), one `-` line
per variant with its options (cut at 900 characters), then each request
that carries tools as `-> model effort max_tokens [fast]`, in the order
it arrived, and the texts seen on screen or in the stream.

- mm, st, sv: `--model` ids and aliases, the `model` setting, plan mode.
- su, sub: built-in subagents under each parent (Explore, Plan,
  general-purpose, statusline-setup): the child's request is the one with
  another model.
- ca: `DISABLE_PROMPT_CACHING_<FAMILY>`; sil: the silence nudge; sf: a
  fast session whose model is refused.

Mythos 5.2, Fable 5.2 and the ids of the 5.5 models are unchanged against
2.1.353. The requests of two parallel subagent turns can arrive in either
order.
