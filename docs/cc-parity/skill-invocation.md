# Running a skill or custom command (`/my-skill args`): Claude Code vs sxh

Study of Claude Code 2.1.337 (bundle strings and live runs in tmux,
2026-12-07) and the changes that align sxh with it. Owner report: in sxh,
choosing `/my-skill` in the slash menu and pressing Enter sent the whole
SKILL.md as the user's message; the transcript showed it as one huge
prompt. Requirement rows: CMD-57, CMD-58, CMD-59
(`docs/tui/research/requirements.md`). The integration owner's lifecycle
study (`hooks-lifecycle-study.md` §1, recorded separately the same day)
found the same facts; where it adds one (hook payloads, the `Skill` tool)
it is cited as **H**.

Evidence sources:

- **B**: Claude Code 2.1.337 bundle (`strings -n 6` of
  `/root/.local/share/claude/versions/2.1.337`; names are minified and
  change between releases, they are quoted to make the evidence findable).
- **L**: live Claude Code 2.1.337 in tmux (120x30), an empty
  `CLAUDE_CONFIG_DIR`, `ANTHROPIC_MODEL=gpt-6-luna` through the local
  gateway. A logging proxy in front of the gateway kept every
  `/v1/messages` body; the session JSONL was read from the isolated config
  directory. Project: `.claude/skills/my-skill/SKILL.md` (frontmatter
  `name`, `description`; a multi-line body with `$ARGUMENTS`),
  `.claude/commands/x.md`, `.claude/commands/xylo.md` (with
  `argument-hint`), `.claude/skills/noarg` (no placeholder),
  `.claude/skills/forky` (`context: fork`). Kept in
  `captures/skill-invocation/`: screens (`01-menu-my.txt`, `02-menu-tab.txt`,
  `05-done-args.txt` and `.ansi`, `06-ctrl-o.txt`, `12-queued.txt`,
  `13-queued-done.txt`, `16-resumed.txt`, `18-fork.txt`,
  `export-head.txt`), the last user message of each request
  (`requests.json`) and the user rows of the session file
  (`session-user-rows.jsonl`).
- **S**: sxh tests (below).

## 1. What Claude Code does

### 1.1 Slash menu (L)

```
  ❯ /my-skill                   Greets a target in pirate style (test skill) (project)
────────────────────────────────────────────────────────────────────────────────
❯ /my
```

- **Tab** completes the highlighted entry to `/my-skill ` (with the
  trailing space; cursor column 12) and runs nothing.
- **Enter** on a partly typed name runs the highlighted entry at once,
  without arguments: `/my` + Enter showed `❯ /my-skill` and started the
  turn. An `argument-hint` does not change that (`/xy` + Enter ran
  `/xylo`).
- The label in parentheses is where the entry comes from (`(project)`),
  for skills and commands alike.

### 1.2 Transcript (L)

```
❯ /my-skill Blackbeard the Great

● Arrr, greetings to Blackbeard the Great! SKILLMARK

✻ Brewed for 3s · done 3:12 AM

❯ /my-skill

● Ahoy there! SKILLMARK
```

- The user row is the line as typed, on the user-message band, drawn like
  any prompt (`05-done-args.ansi`: the same grey band and white text as
  `❯ plain prompt: say OK`). There is no `⎿` row, no "Loaded skill", no
  collapsed text.
- The SKILL.md body, the "Base directory" line and the command tags are
  never drawn, **also in Ctrl+O** (`06-ctrl-o.txt`: the same row, plus the
  time and model line).
- A custom command looks the same: `❯ /x`, `❯ /x banana split`.
- `/export` writes `❯ /my-skill Blackbeard the Great` and the answer
  (`export-head.txt`). Up in the composer brings back
  `/my-skill Queued Quentin` (`history.jsonl` keeps `display: "/my-skill
  …"`).

### 1.3 What the model receives (L, B)

One user message. Its last two text blocks (`requests.json`):

```
<command-message>my-skill</command-message>
<command-name>/my-skill</command-name>
<command-args>Blackbeard the Great</command-args>
```

```
Base directory for this skill: /tmp/proj/.claude/skills/my-skill

# My Skill

Follow these steps exactly:

1. Reply with one short pirate greeting.
2. Mention the target: Blackbeard the Great
3. End the reply with the word SKILLMARK.

Do not use any tools.
```

- The tags block ends with a newline on the wire (Claude Code joins the
  two stored messages); the `<command-args>` line is left out when there
  are no arguments (B: `Co(e,n)` builds `<command-message>`,
  `<command-name>/…` and, only with `n`, `<command-args>`; the name has
  `<` escaped, the arguments go through the harness-tag escape).
- The second block is the expanded prompt: for a skill, `Base directory
  for this skill: <absolute skill directory>`, a blank line and the body
  after the frontmatter (its final newline kept); for a custom command the
  body only. There is no "Skill: name" line.
- Arguments (B: the substitution function next to `ARGUMENTS: ${…}`; L):
  `$ARGUMENTS` is the raw text, empty without arguments (`Mention the
  target: `); `$ARGUMENTS[N]` and `$N` are the N-th word **counted from
  0** and stay as written without that argument (H: `$0`, `$1` with
  `a.txt fast`; literal with no arguments); when nothing was replaced and
  arguments were given, `\n\nARGUMENTS: <args>` is appended to the body as
  it is (`/noarg extra words`: `…you were given.\n\n\nARGUMENTS: extra
  words`).
- B, the expansion (`Ht`, the prompt-command path): the result is
  `[user(content: tags), user(content: prompt, isMeta: true), …,
  attachment command_permissions]`, with `shouldQuery: true`.

### 1.4 Session file and resume (L)

`session-user-rows.jsonl`: two rows per invocation,

```json
{"origin": {"kind": "human"}, "content": "<command-message>my-skill</command-message>\n<command-name>/my-skill</command-name>\n<command-args>Blackbeard the Great</command-args>"}
{"isMeta": true, "turnCompanion": true, "rowSource": "local", "content": ["Base directory for this skill: /tmp/proj/.claude/skills/my-skill\n\n# My Skill\n…"]}
```

The first is the user's message (a string of the tags only); the second is
the hidden companion (`isMeta`). `claude --resume` draws the conversation
as it was: `❯ /my-skill Queued Quentin`, `❯ /xylo`, no bodies
(`16-resumed.txt`). The session title request used `/my-skill Blackbeard
the Great` and the skill's description, not the body.

### 1.5 Typed while a turn runs (L)

```
❯ /my-skill Queued Quentin
  ⎿  Queued · ctrl+x ctrl+s to send now
────────────────────────────────────────────────────────────────────────────────
❯ Press up to edit queued messages
```

The session file records `queue-operation enqueue` with the **line**
(`"/my-skill Queued Quentin"`), not the prompt: the command is expanded
when it leaves the queue. It ran after the turn, as a turn of its own,
with the same two blocks (`13-queued-done.txt`, `requests.json`). This is
the rule of `midturn-queue.md` Q3a (a queued slash command is not
delivered mid-turn and is not batched).

### 1.6 `context: fork` skill (L)

```
❯ /forky zed
  ⎿  Running in the background as @forky
● Agent "/forky zed" finished · 3s
● FORKMARK zed
```

The subagent is named after the skill and described by the line typed;
its prompt is the `Base directory…` block alone (no tags). For the main
conversation this is a local command record (`<local-command-caveat>`,
`/forky zed`, `<local-command-stdout>Running in the background as
@forky</local-command-stdout>`); the result arrives as a task
notification.

### 1.7 Hooks and the `Skill` tool (H)

`UserPromptSubmit` gets the raw line (`"prompt": "/my-skill some args"`),
then `UserPromptExpansion {expansion_type: "slash_command", command_name,
command_args, command_source}`. No Pre/PostToolUse: no tool is involved.
The model-invoked `Skill` tool shows `● Skill(my-skill)` / `⎿  Loaded
skill` and returns `Launching skill: my-skill` with the base-directory
block as a text block of the same user message.

## 2. Parity table

| # | Behaviour | Claude Code 2.1.337 | sxh before | sxh after |
|---|---|---|---|---|
| S1 | Menu row | `/my-skill  description (project)` (L) | `(skill)` for every skill | The source, as for commands (`(project)`, `(user)`, the plugin) |
| S2 | Tab / Enter on a menu row | Tab completes `/my-skill `; Enter runs the entry at once (L) | Same | Same (test added) |
| S3 | Transcript after `/my-skill args` | `❯ /my-skill args`, then the answer; no body, no tags, also in Ctrl+O (L) | The whole rendered SKILL.md as the user message | `❯ /my-skill args`; the prompt is a hidden `context` item, in the detailed view too |
| S4 | What the model gets | One user message: the command tags block, then the prompt block (L, B) | One text: `Skill: <name>\nBase directory…\n\n<body>` | The same two blocks, byte for byte (tags with the trailing newline; prompt without the `Skill:` line) |
| S5 | Custom command, MCP prompt | Same tags, the body only (L) | The body as the user message | Same as S3/S4 |
| S6 | Arguments | `$ARGUMENTS`; `$ARGUMENTS[N]`/`$N` from 0, literal when missing; `\n\nARGUMENTS: …` appended to the unchanged body (L, B, H) | `$1`…`$9` from 1, missing ones empty; the body's trailing newlines trimmed before `ARGUMENTS:` | As Claude Code (**changes existing templates: `$1` is now the second argument**) |
| S7 | Stored conversation, resume | The tags as the user's row, the prompt as an `isMeta` companion; resume draws the line (L) | The prompt as the user message | `user_message {text: "/my-skill args", slash_command: {name, args}}` + `context {source: "command"}`; resume, another client and the hub draw the line |
| S8 | Export, composer history, title | The line (L) | The prompt | The line; `session.export` (Markdown, text) leaves the prompt out, JSONL keeps it |
| S9 | Typed while a turn runs | Queued as its line with the `Queued` hint, expanded and run after the turn, alone (L) | Rendered at once (shell expansions ran against the unfinished turn) and queued in the daemon as the whole prompt | Queued in the TUI as `❯ /my-skill args`, rendered and submitted when the turn has ended; a queued command turn in the daemon is never delivered mid-turn and nothing joins it |
| S10 | `context: fork` skill | `❯ /forky zed`, `⎿ Running in the background as @forky`; the subagent is named after the skill (L) | A toast; the subagent was named `skill forky` | The same two rows as a local command record; the subagent is named after the skill and described by the line |
| S11 | UserPromptSubmit hook | The raw line (H) | The whole prompt | The raw line (`Turn.input`) |
| S12 | `/init` | `❯ /init`; the prompt is the hidden companion (B: a prompt command like a skill) | The daemon's prompt as the user message | A command turn: `❯ /init`, the prompt hidden |

## 3. How sxh does it

- **Protocol** (feature `command_invocation`, `docs/protocol/extensions.md`
  "Running a command"): `commands.render {invocation: true}` renders the
  prompt Claude Code's way; `turn.submit {input: "/my-skill args",
  command: {name, args, prompt}}` starts a **command turn**. `Turn.input`
  is the line; `Turn.metadata` has `command_name` and `command_args`; the
  prompt is never part of the public `Turn`.
- **Daemon**: the turn writes the `user_message` with `slash_command` and
  a `context` item of source `command` (`internal/application/command_turn.go`).
  `agent.HistoryToMessagesWith` maps the pair onto the two text blocks
  (`internal/runtime/agent/command.go`, `history.go`), live and when the
  history is rebuilt. A queued command turn is not eligible for mid-turn
  delivery or send now and starts alone (`midturn.go`, `actors.go`).
- **TUI** (`internal/tui/app/customcmds.go`): the submitted text is the
  line; the command rides on the submit options. The `user_message` of a
  command turn is drawn as typed; the `context` item of source `command`
  is not drawn. Typed while a turn runs, the command waits in the client's
  queue (`midturn.go`) and is rendered when it leaves it.
- **Older daemons** (no `command_invocation`): the TUI renders without
  `invocation` and submits the prompt as the input, as before.

Tests (S): `go test ./internal/extensions/module -run 'TestCommandTurn'`
(the provider request: two blocks, tags and prompt; items; queue; rebuilt
history; validation; the capability), `-run TestSkillFork` (subagent
name), `go test ./internal/extensions -run 'TestRenderTemplate|TestRenderShell'`
(arguments), `go test ./internal/tui/app -run
'TestSkillInvocation|TestSkillMenuEnterAndTab|TestForkedSkillRecord|TestInitIsACommandTurn|TestDaemonInitProducesATurn|TestGoldenSkillInvocation'`
(submit options, transcript, Ctrl+O, queue, older daemon, golden screens
`skill-invocation_*`). Live, against the gateway in tmux:
`scripts/e2e-skill-invocation.sh`.

## 4. Remaining differences

- **UserPromptExpansion hook**: Claude Code runs it after UserPromptSubmit
  for a slash command (H). sxh has no such hook event; the command's name
  and arguments are in the turn metadata for whoever adds it.
- **`Skill` tool (model-invoked)**: sxh returns the skill's text as the
  tool result (`Skill: <name>\nBase directory…`); Claude Code returns
  `Launching skill: <name>` and adds the base-directory block as a text
  block of the same message, with a re-invocation line the second time
  (H). The screen rows match (`Skill(name)`, `Loaded skill`).
- **Skill frontmatter of the turn**: Claude Code applies a command's
  `allowed-tools` and `model` to the turn (a `command_permissions`
  attachment); sxh returns them from `commands.render` and applies the
  effort only.
- **Named arguments** (frontmatter `arguments:` giving `$name`
  placeholders, B) are not supported.
- **Fork record**: Claude Code also sends the model a
  `<forked-skill-launch>` JSON line with the agent id; sxh records the
  `Running in the background as @name` line only.
- **Built-in prompt commands**: `/init` is a command turn now (`❯ /init`,
  the prompt hidden). The other built-in commands that send a prompt of
  their own (through the command host's `Submit`) still send it as the
  user message; they can use the same `turn.submit {command}`.
- **Ctrl+O**: Claude Code adds a time and model row under each user row in
  the detailed transcript; unrelated to commands, not changed here.
