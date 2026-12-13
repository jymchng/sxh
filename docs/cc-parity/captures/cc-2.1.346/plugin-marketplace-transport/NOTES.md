# GitHub marketplace transport (Claude Code 2.1.346, live; code 2.1.337)

Probe, 2026-12-13, scratch home (`env -i HOME=<copy>`,
`CLAUDE_CONFIG_DIR=<copy>/.claude`), no SSH key and no credentials in it:

    claude plugin marketplace add sxh-probe-nonexistent-owner-zz9/nonexistent-repo-zz9
    CLAUDE_CODE_PLUGIN_PREFER_HTTPS=1 claude plugin marketplace add sxh-probe-nonexistent-owner-zz9/nonexistent-repo-zz9

The repository does not exist, so nothing was cloned. The outputs were
read on the terminal and not kept as files.

What was seen:

- The CLI prints `Adding marketplace…` and then
  `✘ Failed to add marketplace: <message>`. The progress lines of the
  fetch (`Cloning via SSH: …`, `SSH not configured, cloning via HTTPS:
  …`) are not printed by `claude plugin marketplace add`.
- Without the variable the message is the both-attempts text,
  HTTPS first (SSH is not set up in the scratch home):
  `Fetching the marketplace from GitHub failed on both attempts. HTTPS
  (https://github.com/<repo>.git): <git's message>` then a blank line
  and `SSH (git@github.com:<repo>.git): <git's message>`.
- With `CLAUDE_CODE_PLUGIN_PREFER_HTTPS=1` the message is the HTTPS
  error alone: SSH is not tried.

From the 2.1.337 code (the same strings are in 2.1.346):

- `eSn()`: `CLAUDE_CODE_REMOTE` or `CLAUDE_CODE_PLUGIN_PREFER_HTTPS`
  set: HTTPS only, progress `Cloning via HTTPS: <url>`.
- `F$e()`/`L1n()`: SSH is "configured" when
  `ssh -T -o BatchMode=yes -o ConnectTimeout=2 -o StrictHostKeyChecking=yes git@github.com`
  (3 s limit) exits with code 1 and prints "successfully authenticated".
- `EUt`: the order is SSH then HTTPS when configured, HTTPS then SSH
  otherwise. Log lines `SSH configured for GitHub, using SSH for <repo>`
  and `SSH not configured for GitHub, using HTTPS for <repo>`; progress
  `Cloning via SSH: git@github.com:<repo>.git` or
  `SSH not configured, cloning via HTTPS: <url>`; on a failure
  `<A> clone failed, retrying with <B>: <url>`.
- `xLo`: when both fail and the two messages differ, the both-attempts
  text above; when they are equal, the first error.

sxh: `internal/plugins/market/github.go`, `TestGitHubMarketplaceTransport`.
