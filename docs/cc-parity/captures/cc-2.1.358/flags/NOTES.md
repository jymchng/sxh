# Claude Code 2.1.358 with server flags (OWN-122, 2026-12-28)

What Claude Code does when the flags a real account receives are on. An
offline run never fetches them, so every earlier capture shows the
defaults in the binary.

How: each run is isolated and offline as the other captures (`env -i`, a
new `HOME` and `CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL`
on the parity stub, `HTTPS_PROXY` on a dead port,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_AUTOUPDATER=1`).
The flags are seeded into the run's own `.claude.json` as
`cachedGrowthBookFeatures` (with `cachedGrowthBookFeaturesAt`), and
`CLAUDE_CODE_GB_DISK_CACHE_WHEN_TELEMETRY_OFF=1` is set: without that
variable a run with non-essential traffic off reads no saved flag
(2.1.337 `R$`, `getFeatureValueWithSource`: source "disabled"), and the
seeded and unseeded requests are equal byte for byte.

The values: the names and the boolean and number values of the
`cachedGrowthBookFeatures` of a signed-in account on this machine (1,720
of its 1,979 flags; no string, list or object value, no account data).
They are not in the repository; only the flags with an effect are named
in `docs/cc-parity/diff-2.1.355-2.1.358.md`.

Which flag: 11 runs, each with the flags whose index has one bit set,
give the flag of every difference at once; a difference that needs more
than one flag was reduced by halving the set until it stayed.

- `print.diff`: `claude -p "say hi"`, no flags against all.
- `terminal.diff`: a terminal session (tmux 120x40): start, one turn,
  `/status`, `/mcp`, `/help`, and its requests.
- `header-effort.txt`: `tengu_eager_garden` alone.
- `cache-pin.txt`: `tengu_basalt_spur`: where the cache marks sit.
- `end-conversation.txt`: `tengu_umber_kestrel`: the tool, its two calls
  and the screen; then the detailed view, `--continue` of the ended
  session (run again with the same `HOME`), `-p --continue` on it, `-p`
  with the flag, a call without the flag, the session file's records and
  a call in each of two turns (stub rules on the last user message).
- `notifications.txt`: `/notifications` with `tengu_eager_garden`: the
  empty panel with colours (`tmux capture-pane -e`), its keys, and the
  four ways tried to make an entry appear.
- `cron-durable.txt`: `tengu_kairos_cron_durable=false`.
- `tools.txt`: the tools that come with a flag.

The spinner verb, the placeholder example and the mascot differ from run
to run without any flag. Paths: the user is a placeholder of the same
length.
