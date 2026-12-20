# Claude Code 2.1.351: the Bash sandbox, live (2026-12-20)

Agent `sandbox` (OWN-076, OWN-092). Claude Code 2.1.351 and sxh were run
side by side, offline, against the parity stub (`tests/parity/cmd/parity-stub`),
on Linux with bubblewrap 0.11 and socat. The owner approved installing
both: bubblewrap system-wide, socat unpacked in the user's `~/.local/bin`
and put first on `PATH` for Claude Code.

## How the captures were made

- Scratch `HOME` and `CLAUDE_CONFIG_DIR`, a dummy `ANTHROPIC_API_KEY`,
  `ANTHROPIC_BASE_URL` = the stub, `HTTPS_PROXY`/`HTTP_PROXY` = a dead port,
  `NO_PROXY=127.0.0.1,localhost`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`.
- Print mode: `tests/parity/cmd/parity-run -scenarios <dir>` with the
  scenario files kept in `print/scenario-*.json` (sbx8 and sbx8b: Monitor,
  sbx9 and sbx10: `excludedCommands` matching) (`claude -p "<prompt>"
  --output-format stream-json --verbose`, the settings of each variant as
  the user settings file). `print/runs.txt` is a summary of every Claude
  Code run: arguments, settings, the tool call, its result, the
  `tool_use_result` and `tool_result_meta` of the stream, the
  `permission_denied` line and the result line.
- `section-*.txt`: the first part of the `role: "system"` message that
  follows the first user message, up to `# Environment`, for eight
  settings variants (`print/scenario-sbx2.json`, the `s-*` variants).
  `bash-tool.json`: the Bash tool of the same request.
- `tui/*.txt`: `tmux -S <private socket> capture-pane -p` of the terminal
  program at 120x45 (colours removed), driven with `send-keys`.
- Scrubbed: the scratch home is `/home/user`, the project
  `/home/user/project`, the real home `/home/sxh-user1` and the host name
  `host-xxxxx` (same lengths), the proxy tokens of `ALL_PROXY` and the
  dummy key are placeholders.

## A fact about this machine

`kernel.apparmor_restrict_unprivileged_userns=1`: Claude Code's
`apply-seccomp` helper fails here (`apply-seccomp: write
/proc/self/setgroups (nested userns is capability-restricted; caller must
provide CAP_SYS_ADMIN): Permission denied`), so every sandboxed command
would fail. `sandbox.network.allowAllUnixSockets: true` skips that helper,
and every Claude Code run here has it (`Seccomp: 0` in `/proc/self/status`).
`enableWeakerNestedSandbox` does not help. sxh's own seccomp filter works
on this machine (`Seccomp: 2`).

## What was seen

### The model's text

- With the sandbox on, the system message after the first user message
  starts with `## Bash command sandbox` (`section-base.txt`), before
  `# Environment`. The Bash tool's description says nothing about the
  sandbox. With the sandbox off, or when it cannot start, there is no
  section.
- `Filesystem: {"read":{"denyOnly":[…],"allowWithinDeny":[…]},"write":{"allowOnly":[…],"denyWithinAllow":[…]}}`:
  each list is cut at 50 entries (`"... and 137 more (truncated for prompt
  size)"`); `allowWithinDeny` is written when empty too
  (`section-credsnone.txt`); the working directory is `"."` and the
  session's temporary directory `"$TMPDIR"`. The credential stores
  (`~/.ssh`, `~/.aws`, `~/.config/gcloud`, `~/.azure`, `~/.okta`,
  `~/.vault-token`, `~/.terraform.d/credentials.tfrc.json`, `~/.terraformrc`,
  `~/.gnupg`, Claude Code's `.credentials.json` and `.device-keys.json`) are
  listed whether they exist or not, and `~/.ssh/known_hosts` and
  `allowed_signers` in `allowWithinDeny`.
- Variants: `allowUnsandboxedCommands: false` (`section-noescape.txt`: other
  bullets; the schema keeps `dangerouslyDisableSandbox`);
  `network.strictAllowlist` (`section-strictnet.txt`: no `allowed_domains`
  sentences); `network.deniedDomains` (`section-denied.txt`: a `Network:
  {"deniedHosts":[…]}` line); `ignoreViolations` (`section-ignore.txt`: an
  `Ignored violations: {…}` line); `credentials.preset: "none"`
  (`section-credsnone.txt`: no Credentials paragraph);
  `filesystem.disabled` (`section-fsdisabled.txt`); `filesystem.denyRead`,
  `allowRead`, `allowWrite`, `denyWrite` (`section-fs.txt`: in the lists).
  `network.allowedDomains` (not strict), `excludedCommands`,
  `allowUnixSockets`, `enableWeakerNestedSandbox` and the permission mode
  change nothing in it.
- The Bash schema with the sandbox on has `allowed_domains` (string array,
  at most 100 of at most 260 characters; `bash-tool.json`); without the
  sandbox it has not. `dangerouslyDisableSandbox` is always there.

### Print mode (`print/runs.txt`)

| Case | Result |
|---|---|
| write inside the project (`sandbox/in`) | runs, `permission_decision {accept, config, reason_type: "other"}` |
| write outside (`sandbox/out`) | `Exit code 1`, the shell's `Read-only file system`; no `<sandbox_violations>` block; `is_error: true`; the decision stays `accept/other` |
| read of a `denyRead` file (`sandbox/read`) | `cat: /etc/issue: Permission denied`; a denied directory lists empty |
| `/tmp` (`sbx2/p-tmp`) | read-only; `$TMPDIR` is writable |
| host not allowed, http (`sandbox/netno`) | stdout `Connection blocked by network allowlist`; the `tool_use_result` has the block as `stderr`: `<sandbox_violations>\ndeny network-outbound example.org:80 (user denied)\n</sandbox_violations>`; `is_error: false`; `tool_result_meta` has `remedy: {kind: "sandbox_violation"}`; no `permission_denied` line, `permission_denials` empty |
| host not allowed, https (`sbx2/p-https`) | `curl: (7) CONNECT tunnel failed, response 403` and the block |
| host on `deniedDomains` | the line ends `(host is on the deny list)` |
| `strictAllowlist` | `(host is not on the allow list)` |
| allowed host that cannot be reached | `Bad Gateway` (502), no block |
| `ignoreViolations` | the matching line is left out |
| `dangerouslyDisableSandbox` (default, acceptEdits, also with `--allowedTools Bash`) | refused: result and `permission_denied` message `Run outside of the sandbox`, `decision_reason_type: "sandboxOverride"` |
| the same, `--permission-mode bypassPermissions` | runs unsandboxed, `accept/mode` |
| the same, `--permission-mode auto` | goes to the classifier (offline: `Auto mode is unavailable…`) |
| the same, `allowUnsandboxedCommands: false` | runs sandboxed |
| `--permission-mode dontAsk`, sandboxed command | runs (`accept/other`) |
| `excludedCommands: ["date"]`, `date > file` | stays sandboxed (a redirect); so does `date +%Y`: the pattern `date` is the whole command, as a Bash rule |
| `excludedCommands` matching (`sbx9`, `sbx10`): `["touch *"]`, `touch /outside` | excluded: the ordinary Bash check runs, and `-p` refuses with `touch in '<p>' needs approval. The path is outside the working directories for this session ('<ws>'). Allowing runs the command as written.`; `touch inside.txt` the same with the "inside" text |
| `["touch"]`, `["touch *"]` or `["touch:*"]`, `touch /outside; echo rc=$?` | sandboxed (`accept/other`, `Read-only file system`): every command of a chain must match |
| `["touch *"]`, `touch /outside && id -u`, `FOO=1 touch /outside; …` | sandboxed |
| `["touch *","echo *"]`, `touch /outside; echo rc=$?` | excluded; refused with `A variable in this command can't be checked before it runs` (the ordinary Bash check of `$?`) |
| `["echo *"]`: `echo $HOME` | excluded: `accept/subcommandResults` (the read-only check allows it; a sandboxed one is `accept/other`) |
| `["echo *"]`: `echo rc=$?` | excluded; refused with the variable text |
| `["echo *"]`: `echo $(id -u)`, `cd /tmp && echo hi`, `echo hi \| cat`, `echo hi > file` (inside or outside) | sandboxed (`accept/other`): a command substitution, a `cd`, a command that does not match, a redirect |
| `["echo *","cat"]`: `echo hi \| cat` | excluded (`accept/subcommandResults`) |
| the variable refusal's `permission_denied` line | `decision_reason_type: "other"` |
| Monitor, sandbox with auto-allow (`sbx8`, `sbx8b`): `echo tick > mon.txt; cat mon.txt` | starts, `accept/other`; notification `<status>completed</status><summary>Monitor "watch in" stream ended</summary><event>tick</event>` |
| Monitor, `echo tick > /var/tmp/x && echo wrote \|\| echo refused` | starts, `accept/other`; event `refused` (the write is refused by the sandbox), then "stream ended" |
| Monitor without auto-allow, `echo tick > mon.txt; cat mon.txt` | refused: `Output redirection to '<ws>/mon.txt' needs approval. The path is inside the working directories for this session ('<ws>'), and Claude Code asks before a shell command creates, changes or removes files there.` |
| `allowed_domains` in the call (`sbx3/hosts-default`, `hosts-auto`) | default mode: ignored, the host is refused as without it. Auto mode: not observable offline (the classifier cannot run: `Auto mode is unavailable…`); the parameter's own description says "Auto mode only: the list is reviewed together with the command and, if approved, applies to this one command; in any other mode it is ignored." |
| read-only commands (`ls; id -u`) | `accept/other`: auto-allow answers before the read-only check |
| no socat on `PATH` (`sandbox/nosocat-in`) | stderr `⚠ Sandbox disabled: sandbox is enabled but dependencies are missing: socat not installed · install missing tools (e.g. apt install bubblewrap socat) or see https://code.claude.com/docs/en/sandboxing` / `  Commands will run WITHOUT sandboxing. Network and filesystem restrictions will NOT be enforced.`; `sandbox_enabled: false` in `system/init`; no section |
| the same with `failIfUnavailable` (`sandbox/nosocat-fail`) | exit 1, no request: `Error: sandbox required but unavailable: <reason>` / `  Refusing to start without a working sandbox (see sandbox.failIfUnavailable).` |

Not explained: a command whose `grep` pattern holds `^TMP=`
(`env | grep -E '^TMP=' ; cat /proc/self/status | head -1`, `sbx7/d`, and
the longer `sbx5/full`) is not auto-allowed: Claude Code answers `This Bash
command contains multiple operations. The following part requires approval:
grep -E '^TMP=' ; cat /proc/self/status` or `cat in '/proc/<pid>/status' was
blocked…`. `env | grep -E 'a|^b'` and every other part alone are
auto-allowed (`sbx6`, `sbx7`). The cause is in Claude Code's reading of the
command, not in the sandbox; sxh auto-allows these.

### The terminal program (`tui/`)

- `/sandbox` (`sandbox-mode.txt`, `sandbox-overrides.txt`,
  `sandbox-config*.txt`): the menu row reads `✔ sandbox enabled
  (auto-allow), fallback allowed (⏎ to configure)`; tabs `Mode`,
  `Overrides`, `Config`; the option in force is marked `✔` (green) and has
  the cursor; `Learn more: <url>` dim under each text. The dialog opens
  with the focus on the tab row: footer `↓ to navigate · ←/→ to switch ·
  esc to close`, Enter and Up do nothing; Down moves into the list:
  `↑/↓ to navigate · ←/→ to switch · enter to select · esc to close`; Up on
  the first option returns to the tab row. Config: `Excluded commands:`,
  `Reads denied:`, `Reads allowed anyway:`, `Writes allowed:`, `Writes
  denied:`, `Hosts allowed:`, each label bold with its colon, the values in
  one column two spaces after the longest label, wrapped at spaces; footer
  `←/→ to switch · esc to close`.
- A call with `dangerouslyDisableSandbox` (`escape-plain.txt`,
  `escape-approval.txt`): the prompt is titled `Bash command ·
  unsandboxed` and offers `1. Yes`, `2. Yes, and switch to auto mode ·
  auto mode handles these prompts for you`, `3. No`: no rule and no
  directory. Under the command, behind a dim bar (`│`), stands why
  the command needs approval when it names a path (`touch in '<p>' needs
  approval. The path is inside the working directories for this session
  ('<dir>'), and Claude Code asks before a shell command creates, changes
  or removes files there.`), in the text colour, wrapped short of the pane:
  at 120 columns a line that would be 119 wide is broken and one of 114
  stands (sxh wraps the text at the width less five).
- The same command without `dangerouslyDisableSandbox`, sandbox on with
  regular permissions (`ask-regular.txt`): titled `Bash command`, no
  barred text, and four answers: `1. Yes`, `2. Yes, and always allow
  access to <dir> from this project`, `3. Yes, and switch to auto mode ·
  …`, `4. No`.
- A host not allowed (`net-dialog.txt`): offline, Claude Code 2.1.351
  holds the connection (curl ends with `Exit code 28` after its own
  timeout) and shows `Network request outside of sandbox` / `Host:
  example.org` / `Do you want to allow this connection?` / `1. Yes` /
  `2. Yes, and don't ask again for example.org` / `3. No, and tell Claude
  what to do differently`. Answering Yes after the command ended allows the
  host for the session (the next attempt reads `Bad Gateway`), nothing is
  retried (`net-dialog-after-yes.txt`). The card of 2.1.349's changelog
  ("fails at once, a card asks after the turn, Ctrl+X O / Ctrl+X Y") did
  not appear offline; it is behind a server-side flag. sxh keeps the card.
- A refused write (`out-transcript.txt`): the transcript shows `⎿  Error:
  Exit code 1` and the shell's line. No `⧈ Sandbox blocked` notice
  appeared in the 12 seconds after the command (the screen was read twice
  a second).
