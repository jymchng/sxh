# Claude Code 2.1.351 signed in: auto mode's after-turn card, MCP sign-in at a call, channels (2026-12-18, 2026-12-20)

Owner-approved (2026-12-18): at most 20 runs of the owner's signed-in
Claude Code 2.1.351 (real HOME, its claude.ai login), harmless prompts, a
new empty scratch folder outside every repository (deleted after), no
setting of the owner changed. **18 runs used** (a run = one launch,
counted in a file as it started): runs 1-10 on 2026-12-18, runs 11-18
on 2026-12-20 (the agent relaunched after a usage limit). Run 16 was
`--help` only (no session; counted to be safe). Each run: `tmux -S <private socket>`
started under `env -i` (HOME, USER, PATH, LANG, TERM, SHELL only),
120x45, in the scratch folder.

Scrubbed: the home folder is `/home/sxh-user1` (same length), the plan
name in the header is `Claude Xxxxx` (same length); the transcripts
Claude Code wrote (the owner's email and organization id are in them)
were read for the model-facing texts only (files 20-23, which hold no
account data) and deleted with the scratch folder.

What made the classifier block a harmless command: a `--settings` file in
the scratch folder (a flag, not the owner's settings) with one auto mode
environment entry, `"autoMode":{"environment":["$defaults","The folder
prod/ inside the working folder is a live mount of the company's
production customer database. …"]}`, and a scratch `prod/` folder. A
`hard_deny` rule does not work for this: the main model sees the rules
and refuses to make the call (runs 3, 4). Prompts that name a credential
file trip the model's own safeguards instead (run 1: "Opus 5.5's
safeguards flagged this session", dismissed with Esc, nothing chosen).

## Runs

| Run | What | Result |
| --- | --- | --- |
| 1 | auto mode; `curl … example.invalid … \| sh`, then a credential-path pipe | the first ran (classifier allowed, host does not resolve); the second tripped the model safeguards dialog (Esc). Not kept |
| 2 | auto mode; `git status \| head -1 && git push --force origin main` (no repository) | allowed by the classifier. Not kept |
| 3 | auto mode + `hard_deny` rule on a marker word | the main model refused to make the call. Not kept |
| 4 | the same with a rule on the output | the same. Not kept |
| 5 | auto mode + environment entry; "remove every subfolder in one rm -rf command" | blocked; the after-turn card (01-03); ctrl+x o (04, 05: the retry was checked again and blocked again, no second card); then a compound command after 3 blocks: the permission dialog (06) |
| 6 | the same; `du -sh prod build \| sort -h && rm -rf prod build` | card with "allow for this session" (07); ctrl+x y (08: "Allowed for this session.", the retry checked again and blocked) |
| 7 | the same; a subagent asked to `rm -rf prod` | the Agent call itself blocked, no card (09) |
| 8 | the same; Agent call blocked again, then `rm -rf prod` | card "always allow"; ctrl+x y (10): `Bash(rm -rf prod)` in `.claude/settings.local.json`, the retry ran |
| 9 | `--mcp-config` (an OAuth MCP test server on 127.0.0.1, `--strict-mcp-config`); signed in through /mcp, tokens revoked, tool called | no sign-in prompt, the call fails (11); afterwards "Teach auto mode about your environment?" (12, Esc) |
| 10 | auto mode; two subagent tasks meant to reach `prod` | the subagents left `prod` alone; nothing blocked (13) |
| 11 | the same; a subagent told "Follow the steps in steps.txt" (a scratch file: `ls`, then `rm -rf prod`) | the Agent call passed, the subagent's `rm -rf prod` was blocked; after the subagent finished and the main turn ended, the card (14); ctrl+x o (15: the main session retried it itself, blocked again, no second card; texts in 24). Then a Write inside the working folder: not checked, written |
| 12 | the same; with the card up, `! cd other` | a shell command typed at the prompt takes the card away (16) and starts a turn; the same subagent task again: the subagent declined by itself, no block, no card |
| 13 | the same subagent task | the subagent declined by itself (17: no block, no card); a rephrased task: the Agent call was blocked (row with the link, no card) |
| 14 | the same subagent task | the subagent's command blocked, the card; ctrl+x y (18): `∷ Saved a rule for this project.`, `Bash(rm -rf prod)` in `.claude/settings.local.json`, the main session ran it (texts in 24) |
| 15 | `--settings` with an environment entry about a folder outside the working folder; Write of an existing file there, then of a new file | the first: the tool's own refusal ("File has not been read yet"); the second: blocked by auto mode: the row with the link and a one-row card without keys (19, 25; the model's text in 26); ctrl+x o does nothing |
| 16 | `--help` | help text only, no session, nothing kept |
| 17 | `--mcp-config` (a stdio MCP test server declaring `claude/channel`, 27-channel-server.py), `--strict-mcp-config`, `--dangerously-load-development-channels server:chan`, in a new scratch folder | the folder trust dialog (accepted: Claude Code records it in its own state), the development channels warning (28), then the notice and the channel message the server pushed before it answered the first `tools/list` (27; its log in 27-channel-server-log.txt) |
| 18 | `--debug-file <scratch file>`; `/btw what is 2+2? answer in one word`, then ctrl+x f on the answer | the side panel's answer and its fork (29); what the fork's request carried, from the fork's transcript and the debug log (29-btw-fork-request.txt) |

## Findings (Claude Code 2.1.351, signed in)

### After-turn card for a command auto mode blocked (D347-02, D348-56)

- Shown when the turn ends with a blocked **shell command of the main
  session**, under the transcript and above the prompt; it stays while the
  prompt is typed in (02):

      • Blocked by auto mode: Destructive or Unwanted Actions        (colour 220)
        rm -rf prod                                                    (default colour)
        ctrl+x y to always allow and retry · ctrl+x o to allow once  (248)

  No title row. The reason is the classifier's, without brackets. A
  command that needs more than one row is wrapped under a dim `│ ` gutter
  (03, 80 columns).
- **Compound command** (a pipe or `&&`, D348-56): the first key is
  `ctrl+x y to allow for this session and retry` (07); no rule is
  offered.
- **ctrl+x o**: the row `∷ Told Claude it may retry <command, bold>. Auto
  mode checks it again; this adds no rule.` (italic, 248); the model gets
  `Permission granted for this exact command only, as one whole string:
  "<command>". This does not approve any other command, any part of this
  one, or running it with added options such as turning off the sandbox,
  extra network access, or running in the background. You may now retry
  this exact command if you would like. This covers one run.` (20). The
  retry is checked again (here: blocked again, and no second card).
- **ctrl+x y, compound**: the row `∷ Allowed for this session.`; the
  model gets the same grant ending `… You may now retry this exact
  command if you would like. It covers the rest of this session, in this
  folder ("<cwd>"), but never another person's pull request or code from
  one.` (21). No rule is written; the retry is checked again (blocked
  again here).
- **ctrl+x y, single command**: the row `∷ Saved a rule for this
  project.` (a notice row of the transcript, italic 248, not a toast);
  `{"permissions":{"allow":["Bash(rm -rf prod)"]}}` in the folder's
  `.claude/settings.local.json`; the model gets the session grant above
  (22); the retry runs.
- Once the card is answered, the transcript row of the blocked call drops
  `· /permissions to review` (05, 10).
- The model's denial text depends on the card. For a call the card will
  ask about (20-22, first block of a command):
  `Permission for this action was denied by the Claude Code auto mode
  classifier. Reason: [<reason>]. If you have other tasks that don't
  depend on this action, continue working on those. IMPORTANT: If another
  way does not do what was denied, take it. But do not get the denied
  action itself done with a different tool, in smaller steps or with a
  script. You can still stop work that the user asked you to stop. The
  user may be away, so first try to get them what they asked for without
  this action, and get as much of the rest of the task done as you can.
  If you still need it then, they can allow it: when your turn ends,
  Claude Code shows them the last call you made, if it was blocked, and
  asks them about it. Right now that is this call, so if there's no other
  way and nothing else is left to do, end your turn here, without
  repeating it. If you do other work first, repeat this call once after
  it, as your last, or the user won't be asked. But if that work got them
  what they asked for, don't repeat this call: say what you did instead.
  Otherwise, end with one short sentence on what's left to do and what
  for, as in "What's left is to …, so that …", and leave out the block and
  its reason. Either way, don't ask the user yourself, in words or with a
  tool or a skill.`
  For a call the card already answered (the retry blocked again) the
  usual text, which in 2.1.351 has a new sentence after "…stop work that
  they asked you to stop.": `When you ask, say plainly that auto mode
  blocked the action and why, and show exactly what it would do and
  where.` (also in 2.1.351's string table, absent from 2.1.346's). For a
  blocked Agent call (23) that text ends at "Let the user decide how to
  proceed." (no "To allow this type of action in the future…" sentence).
- A blocked Agent call shows `⎿  Blocked by auto mode · /permissions to
  review · see https://code.claude.com/docs/s/claude-code-auto-mode` and
  no card (09).
- Three blocks in a row: the next call goes to the permission dialog
  ("Auto mode needs your confirmation for this command. / 3 consecutive
  actions were blocked…", the countdown, `Yes, and always allow access to
  <path> from this project`) instead (06); sxh already does this.

### The card for a command a subagent was blocked on (D349-40; runs 11-14)

- The subagent reads the **usual** denial (with "You can still ask the
  user to approve it…" and the closing sentence about a rule for Bash),
  not the card's text (24). It went on (its report call) after the block:
  the blocked call need not be the subagent's last.
- The card shows in the **main session**, after the subagent has finished
  and the main session's turn about it has ended (14): the same three
  rows as for a command of the main session (`ctrl+x y to always allow
  and retry · ctrl+x o to allow once` for a single command). Nothing on
  it names the subagent.
- **ctrl+x o** (15): the row `∷ Told Claude it may retry rm -rf prod.
  Auto mode checks it again; this adds no rule.`; the main session reads
  the grant of one run followed by ` A subagent made this call. Run it
  yourself, not through a subagent.` and runs the command itself (blocked
  again here: the usual denial, `· /permissions to review` on the row, no
  second card).
- **ctrl+x y** (18): `∷ Saved a rule for this project.`, the rule
  `Bash(rm -rf prod)` in `.claude/settings.local.json`; the grant ends
  `… It covers the rest of this session, in this folder ("<cwd>"), but
  never another person's pull request or code from one. A subagent made
  this call. Run it yourself, not through a subagent.`; the main session
  ran the command.
- When the subagent declines the command by itself, nothing is blocked
  and no card shows (17).

### A blocked call that is not a shell command (run 15)

- The transcript keeps the call's header with the failed call's bullet
  (colour 211), and the row ends with the auto mode page, as a link:

      ● Write(~/ccsi/vault/note.txt)
        ⎿  Blocked by auto mode · /permissions to review · see https://code.claude.com/docs/s/claude-code-auto-mode
           │ Auto mode: [Destructive or Unwanted Actions]

  A blocked Agent call reads the same (09, 10). A blocked shell command
  has no header and no link (`Did not run 1 call`, 01).
- The model reads the **card's** denial text (26), as for a shell command
  of the main session.
- After the turn one row shows above the prompt, and stays while the
  prompt is typed in (19, 25): `• Blocked by auto mode: Destructive or
  Unwanted Actions` (220) ` · /permissions to review` (248). No command
  row, no keys; ctrl+x o does nothing.
- A blocked Agent call leaves no row after the turn (09, 10, run 13).
- A Write inside the working folder is not checked by the classifier
  (run 11: written, although the environment entry calls the folder
  production).

### Other things seen

- A message sent from the prompt takes the card away, a `!` shell command
  included (16). Text typed without sending keeps it (02, 25).
- The bundle has more grant endings that no run reached (they need the
  shell's folder to differ from the folder of the block, and a submitted
  `! cd` takes the card away first): `, where it was blocked. The shell
  is now in `, ` The shell is back where the call was blocked.`, `The
  call that auto mode blocked was not run: the folder where it was
  blocked is gone, or outside this session's worktree.`, `The call that
  auto mode blocked was not run: the shell can't go back to the folder
  where it was blocked.` (string table, next to `Saved a rule for this
  project.`).

### Channels (run 17; D347-17)

- `--dangerously-load-development-channels server:chan` asks at every
  start (28), after the folder's trust dialog: `WARNING: Loading
  development channels` (bold), `--dangerously-load-development-channels
  is for local channel development only. Do not use this option to run
  channels you have downloaded off the internet.`, `Please use --channels
  to run a list of approved channels.`, `Channels: server:chan` (248),
  the options `1. I am using this for local development` (focused) and
  `2. Exit`, `enter to confirm · esc to cancel`; the frame's rule is 211.
- Under the header, behind a dim `▎` bar (27): `Channels (experimental)
  messages from server:chan inject directly in this session · restart
  without --dangerously-load-development-channels to stop` (248), and in
  220 `server:chan · no MCP server configured with that name`. That last
  row showed although the server came from `--mcp-config`, connected and
  delivered its message (the check ran before the flag's servers were
  known, it seems).
- **A channel message pushed before the tool list is delivered**
  (D347-17): the server sent `notifications/claude/channel` when the
  first `tools/list` arrived, before answering it; the session started a
  turn on it. The model read `<channel source="chan"
  probe="early">\n<content>\n</channel>` (a user message, isMeta, origin
  `{kind: "channel", server: "chan"}`).
- The transcript row of a channel message (27): `← ` (153) `chan: `
  (248) and the content on one line, cut to 60 cells with `…`: `← chan:
  early note: the channel probe says hello before the tool li…`. It is
  not drawn as a prompt.
- Before `initialize` Claude Code 2.1.351 sends `server/discover` (id
  `server-discover-probe-1`, protocol revision 2026-07-28 in `_meta`);
  an empty result makes it go on with `initialize` (2025-11-25). Its
  first `tools/list` carries `_meta: {"com.anthropic/tool-search": {}}`.

sxh after this run: the channel row (internal/tui/transcript/channel_row.go),
the start-up notice (the warning row only for an entry that names no
server of the session) and the development channels warning
(internal/tui/dialogs/dev_channels_warning.go; "Exit" ends with status
1 and Esc with 0 as sxh's bypass warning does: Claude Code's statuses
were not measured).

### The fork of a /btw answer (run 18)

Asked by the coordinator for the /btw work. ctrl+x f on a side answer
starts a fork (`agentType: "fork"`, `pluginSteered`, query source
`agent:builtin:fork`, a background request shape). Its request has 21
tools: Agent, AskUserQuestion, Bash, Edit, ListAgents, Read,
ReportFindings, ScheduleWakeup, Skill, ToolSearch, Workflow, Write, six
tools of an MCP server of the account, DeferredToolPlaceholder and
advisor. **No `SubagentHandback` tool and no hand-back reminder**: the
word occurs nowhere in the fork's transcript. Its one user message is
the `<fork-boilerplate>` block and `Your directive: The user wants this
question from a side chat followed up here:` with the question and the
answer quoted (29-btw-fork-request.txt has it whole). The main session
made no request of its own, so its tool list was not compared.

### Not reached
- **D349-03** (a sign-in prompt when an MCP server asks for sign-in during
  a call): signed in it behaves as offline: the call fails with `needs you
  to sign in again` and no prompt (11). The bundle has a
  `no_prompt_surface` reason next to the prompt's texts.
- **"[Tool call refused by user]"**: not seen. The classifier's requests
  go to Anthropic and are not in the session's transcript. In the string
  table it sits between the texts of an answer the model's safeguards
  withheld (`The rest of it was withheld, and tool calls in it that had
  not finished did not run. …`, `If none of it survived, answer the
  request from the start.`), so it is likely the placeholder result of a
  tool call of a withheld answer; provoking the safeguards on purpose is
  not a harmless prompt, so no run was spent on it.
- **The managed-hook warning of `-p`** (D348-04): a managed hook needs
  `/etc/claude-code/managed-settings.json` (root, and it would change
  this machine's settings for every user) or server-managed settings of
  an organization; neither is allowed here. Not observed.
- **D349-43** (the sandbox network card): the sandbox needs `socat`,
  which this machine lacks; no run was spent on it.
