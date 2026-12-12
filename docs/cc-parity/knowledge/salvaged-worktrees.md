# Salvaged worktrees (2026-12-12)

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). Owner
instructions OWN-011 ("Are all the dead subagents in the worktrees saved
their findings or research on claude code in the repository?") and
OWN-013 ("always clean stale worktrees") in `REQUIREMENTS.md`.

Thirteen worktrees belonged to agents that were no longer running. None
was stale under the rule in `CLAUDE.md` (Git and worktrees): each had
commits that `dev` lacks, uncommitted work, or unrecorded findings. This
page records, per worktree, what was there, the salvage commit that
preserves it on the worktree's own branch, a classification of every
unique commit and salvaged change, the Claude Code facts added to the
knowledge base, and a recommendation for the integration owner, who
removes the worktrees. No worktree or branch was removed by the salvage.

Classes: **(a)** already on `dev` in another form; **(b)** superseded by
later work or an owner decision; **(c)** still missing and wanted;
**(d)** unknown.

## Preservation

Every uncommitted or untracked file was committed as found to the
worktree's own branch ("salvage: uncommitted work of <agent> as found on
2026-12-12") and pushed; nothing was force-pushed, nothing went to `main`
or `dev`. Before committing, the files were scanned for home paths, host
names, API keys and e-mail addresses.

| Worktree | Branch | Head after salvage | Salvage commit | Notes |
|---|---|---|---|---|
| `agent-a4d96f3423a10b9a5` | `worktree-agent-a4d96f3423a10b9a5` | `a0965ce1` | none needed | clean, already pushed |
| `agent-a6874176a7a5e6ff6` | `worktree-agent-a6874176a7a5e6ff6` | `7908bd10` | `7908bd10` | `.ccq/`; the home path in four helper scripts scrubbed to `/home/sxh-user/` (same length); `main-req.md` is byte-identical to a `requirements.md` blob already in history (`c0d0938a`), so it adds no storage |
| `agent-a7ddb11efa1950729` | `worktree-agent-a7ddb11efa1950729` | `328979cc` | `328979cc` | also pushed the merge `bc3223ec`, which had not been pushed |
| `agent-a7f64b7d0ae6dec58` | `worktree-agent-a7f64b7d0ae6dec58` | `43581eaf` | none needed | clean, already pushed |
| `agent-a8f4336a79dd1b01c` | `worktree-agent-a8f4336a79dd1b01c` | `8b62cdd8` | `8b62cdd8` | hook stack WIP (11 files) |
| `agent-aad22c97d03c192b8` | `worktree-agent-aad22c97d03c192b8` | `d0f0b4c5` | `d0f0b4c5` | theme/transcript WIP (7 files) |
| `agent-abe17e58f178b4eda` | `worktree-agent-abe17e58f178b4eda` | `8d08f07a` | `8d08f07a` | memory/permission WIP (7 files); the `/home/dev/...` path in a test is a fixture, not a real home |
| `agent-ac64ec364cd4ec0a4` | `worktree-agent-ac64ec364cd4ec0a4` | `e83a7c9f` | `e83a7c9f` | `.audit/`; left untracked: `.audit/gotest.json` (1.6 MB `go test -json` output, a test artifact), so `git worktree remove` needs `--force` |
| `agent-bg3f-b` | `worktree-agent-bg3f-b` | `8a0c7ecf` | `8a0c7ecf` | the push also carried 30 local commits that were already on `dev` |
| `agent-ccgaps` | `worktree-agent-ccgaps` | `abc3a643` | `abc3a643` | the session transcript `07-12-2026-0152-sxh.txt` (no home path, host name, key or e-mail in it) |
| `agent-partd` | `worktree-agent-partd` | `27cc944f` | `27cc944f` | first push of the branch (`-u origin HEAD`); the commit body lists the file stat of its parent merge by mistake, the commit content is the salvaged work |
| `/tmp/sxh-gh-docs` | `docs/private-release-download` | `f51fe90d` | none needed | clean, already pushed |
| `/tmp/sxh-private-installer` | `fix/private-release-installer` | `9046d0ad` | `9046d0ad` | README, docs and `install.sh` WIP |

