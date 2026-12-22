# Which model runs under availableModels and deniedModels (2.1.354)

Made 2026-12-22 for OWN-105. Offline: `env -i` with a scratch HOME and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on a local stub
that records each request, `HTTPS_PROXY` on a dead port, `claude -p`.
User settings came from `--settings`, managed ones from
`--managed-settings`. 2.1.353 ran the same cases where only the default
models differ (its defaults are the 5.5 models). Home path, host name and
ports are replaced.

- `probes.sh.txt`: the cases (settings, managed settings, arguments).
- `results.txt`: the models requested, stdout and stderr of each.
  a: default model; b, e, f, g: `model:` of a skill or command; n: a named
  model and plan mode; h, i, j: exact lists, pinned families, windows; k:
  `/model` typed with `-p`; p, q: subagents; r: hooks and the small, fast
  model; s, t: fallback models and the step after a 404; u: how entries
  match.

The facts are in `knowledge/09-settings-and-configuration.md`, "Model
allowlists in 2.1.354". Not probed: the interactive `/model` screen,
startup notices of an interactive session, Bedrock and Vertex.
