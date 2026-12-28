# Headless, second round (OWN-122), Claude Code 2.1.358, 2026-12-28

How these were made. Claude Code ran as `claude -p hi …` with its own HOME
and CLAUDE_CONFIG_DIR, a dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL and
HTTPS_PROXY on a dead local port (so no request left the machine),
`CLAUDE_CODE_MAX_RETRIES=0`, stdin from /dev/null. Only stderr is kept.
The home path is written `<home>`. No key here is real.

- `apikeyhelper.txt`: the user settings' `apiKeyHelper` set to the command
  shown; the stderr line of each.
- `headers.txt`: the same against a local listener that answers 401 and
  prints the `authorization` and `x-api-key` headers it received (the
  helper printed `helper-key-value`, the variable held a dummy key shown
  as `<env key>`).
- `rules.txt`: `--allowedTools` and `--disallowedTools` with incomplete and
  unknown rules.
- `settings-order.txt`: `--settings` with several wrong types in one object.
- `hook-env.txt`: `env | grep ^CLAUDE` in a SessionStart hook.

The side-by-side runs are the parity scenarios (`scripts/parity/run.sh
--run '^(odd|errors|sdk|permtool|model|slash)'`), among them the new
`oddkinds` (one Bash command a run).
