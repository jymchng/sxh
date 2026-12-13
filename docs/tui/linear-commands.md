# Slash commands in linear mode (OWN-048)

Claude Code's screen-reader mode is its whole interface drawn flat with
the classic renderer, so every slash command and dialog works there
(docs/cc-parity/knowledge/14-tui.md, "Gap wave P7"). sxh's screen-reader
mode is linear mode (`--linear`, `TERM=dumb`, a pipe, `axScreenReader`;
`internal/tui/linear`, `cmd/sxh/linear.go`, `cmd/sxh/linear_cmds.go`).
This page lists every slash command sxh has and how it works there.

## How a command runs in linear mode

| Form | What happens | Code |
|---|---|---|
| **native** | linear mode runs it itself | `cmd/sxh/linear_cmds.go` `command` |
| **shared** | the terminal UI's own command runs without a terminal (`app.StartCommand`, the engine of `sxh -p "/name"`): its record (`session.record_local_command`), its turn (`turn.submit`, a skill's command turn) and its daemon calls are the terminal UI's; the record prints when it lands (`you: /name args`, `output: …` or `error: …`), notices print as `notice: …`, text put on the clipboard goes through OSC 52 when the output is a terminal | `internal/tui/app/printcmd.go` `StartCommand`, `CommandRun` |
| **dialog** | the command's dialog is the terminal UI's own, drawn flat (rules and borders left out): whole when it opens, then only the rows that changed. The typed line is its keys: a digit chooses the option as in the terminal UI, text and Enter types it, Enter alone is Enter, Escape then Enter goes back or closes, the arrow keys typed at the line move; a `/command` leaves it. What the dialog then does (a record, a new session, a setting) is the terminal UI's | `CommandRun.Keys`, `linear.LineKeys`, `linear.Printer.DialogRows` |
| **cc** | Claude Code's screen-reader mode answers with a sentence: linear mode records the same sentence | `linearCCText` |
| **unknown** | Claude Code leaves the command out of screen-reader mode (it is enabled only in its fullscreen renderer): `Unknown command: /name` | `linearUnknown` |
| **refused** | no linear form: `/name isn't available in linear mode`; nothing goes to the model | `linearRefused` |

A command that hands the terminal to another program (the editor of
`/keybindings`, a file opened from `/memory`, the plan opened by `/plan
open`) runs it on the terminal as Claude Code's screen-reader mode does
(owner decision OWN-053): linear mode prints `status: the editor has the
terminal · linear mode reads again when it exits`, stops reading its
lines and printing while the program runs (`cmd/sxh/linear_input.go`
pauses its reader), then reads again and shows what the command did. The
editor is the terminal UI's: `$VISUAL`, then `$EDITOR`, then `vi`.

Long lists (owner decision OWN-054): as in the terminal UI, a digit
chooses options 1 to 9; further options are reached with the arrow keys
typed at the line (each press is one row), then Enter alone. Rows are not
renumbered.

A command with arguments that needs no dialog (`/model opus`, `/config
key=value`, `/export notes.txt`) runs as **shared**; the same command
without arguments opens its dialog where the terminal UI does. A
command that moves to another session (`/clear`, `/resume`, `/branch`)
attaches it and reads it out. A command that quits the terminal UI
(`/background`) ends linear mode with the exit line. A skill or custom
command typed while a turn runs waits for the turn, as a typed prompt
does (`warning: a turn is running; wait for it or type /interrupt`).

`/` alone, and `/help`, list the commands as plain text (built-ins, then
skills and custom commands, each with its arguments, its description and,
when it differs, how it works in linear mode); `/help <command>`
describes one. Any other `/word` that no command answers is Claude
Code's `Unknown command: /word` (with `Args from unknown skill: …`); a
path such as `/tmp/x` is a prompt.

## Built-in commands of the terminal UI

| Command | Linear mode |
|---|---|
| `/add-dir <path>` | shared; without a path, its dialog |
| `/agents` | shared (the removal notice, drawn flat) |
| `/approvals` | dialog |
| `/artifacts [open\|copy] [n]` | shared |
| `/auto-mode-setup` | dialog |
| `/autocompact [auto\|<tokens>]` | shared; without an argument, its dialog |
| `/autofix-pr` | shared, dialog when it asks |
| `/back` | refused (returns from a subagent's fullscreen view) |
| `/background` (`/bg`) | shared; linear mode ends, the session goes on |
| `/branch [name]` | shared; the branch is attached and read out |
| `/btw [question]` | shared; the answer panel is a dialog |
| `/bug` (`/share`), `/feedback [report]` | shared; without a report, its dialog |
| `/cd <path>` | shared |
| `/changelog` (`/release-notes`) | dialog |
| `/clear` (`/reset`, `/new`) `[name]` | shared; the new session is attached |
| `/color [name]` | shared |
| `/compact [instructions]` | shared (`session.compact`; the compaction prints as `status: conversation compacted`) |
| `/config` (`/settings`) `[key=value]` | dialog; with `key=value`, shared |
| `/context [all]` | shared, dialog where the terminal UI opens one |
| `/copy [n]` | shared (native clipboard tool; OSC 52 on a terminal) |
| `/diff` | native: the numbered list of changed files (OWN-034) |
| `/effort [level]` | shared; without a level, its dialog |
| `/exit` (`/quit`) | native |
| `/export [filename]` | shared; without a file name, its dialog |
| `/fast [on\|off]` | shared; without an argument, its dialog |
| `/focus` | cc: `Focus view needs the fullscreen renderer. Run /tui fullscreen to switch (this restarts and resumes your session).` (sxh leaves out "or set CLAUDE_CODE_NO_FLICKER=1 and restart": sxh does not read that variable, and its full TUI is always fullscreen) |
| `/fork [prompt]` | shared |
| `/goal [condition\|clear]` | shared |
| `/heapdump` | shared |
| `/help [command]` | native: the plain-text list |
| `/hooks` | dialog |
| `/hub` | refused (the agent hub is a fullscreen view) |
| `/ide [open]` | shared, dialog when it asks |
| `/insights` | shared (a prompt command) |
| `/interrupt` (`/stop`) | native |
| `/keybindings` | shared: the editor opens on the terminal (OWN-053), then the record |
| `/list-agents` (`/peers`) | shared / dialog |
| `/mcp [action] [server]` | dialog; with an action, shared |
| `/memory` | dialog; a file chosen there opens in the editor on the terminal (OWN-053) |
| `/model [model]` | dialog; with a name, shared |
| `/msg <session> <text>` | shared |
| `/output-style [style]` | shared (the list, or the switch) |
| `/permissions` (`/allowed-tools`) | dialog |
| `/plan [open\|description]` | shared, dialog where the terminal UI opens one |
| `/plugin` (`/plugins`, `/marketplace`) | dialog; with a subcommand, shared |
| `/powerup` | dialog |
| `/profile [name\|none\|show]` | shared; without an argument, its dialog |
| `/radio` | refused (an audio player with its own screen) |
| `/recap` | shared |
| `/reload-plugins`, `/reload-skills` | shared |
| `/remember [--user] [type] <text>` | shared; without text, its dialog |
| `/remove-dir <path>` | shared |
| `/rename` (`/name`) `[name]` | shared |
| `/resume` (`/continue`) `[id or search]` | dialog; with an id, shared; the session is attached and read out |
| `/rewind` (`/checkpoint`, `/undo`) | dialog |
| `/sandbox` | dialog; with `exclude`, shared |
| `/scroll-speed` | unknown (Claude Code enables it only in its fullscreen renderer) |
| `/skill-doctor` | shared |
| `/skills` | dialog |
| `/status` | dialog |
| `/statusline` | shared (a prompt command) |
| `/steer <message>` | shared |
| `/stickers` | shared |
| `/stop-agents` | shared |
| `/subtask <task>` | shared |
| `/tasks` (`/bashes`) | dialog |
| `/team-onboarding` | shared (a prompt command) |
| `/terminal-setup` | shared |
| `/theme` | dialog |
| `/todos` | dialog |
| `/tui [classic\|fullscreen]` | cc: `Screen-reader mode always uses the classic renderer, so the tui setting has no effect while it is active.` |
| `/unqueue` | shared |
| `/usage` (`/cost`, `/stats`) | dialog |
| `/workflow-launch-exec` | shared (hidden) |
| `/workflows` | dialog |

## Commands from the daemon (commands.list)

| Kind | Examples | Linear mode |
|---|---|---|
| Bundled skills | `/init`, `/code-review` (`/review`), `/security-review`, `/simplify`, `/doctor` (`/checkup`), `/loop`, `/batch`, `/verify`, `/run`, `/debug`, `/dataviz`, `/update-config`, `/fewer-permission-prompts`, `/run-skill-generator`, `/artifact-design`, `/design-sync`, `/eval-builder`, `/commit`, `/pr`, `/explain-usage`, `/setup-claude` (the gated ones when switched on) | shared: `commands.render`, then the command turn; a forked skill runs in the background (`Running in the background as @name`) |
| User, project, managed and plugin skills and commands | `/<name>`, `/<plugin>:<name>` | shared, as above; `!`cmd`` expansions ask their approvals at the numbered prompt meanwhile |
| MCP prompts | `/mcp__<server>__<prompt>` | shared, as above |
| Workflows | `/<workflow>` | shared, as above |
| Skills only the model may invoke | `/keybindings-help` | shared: `This skill can only be invoked by the model, not directly by users. …` |
| Hooks-module commands | a mod's `/name` | shared (the daemon runs it, `commands.render` `mod`) |
| Names of Claude Code services sxh does not have | `/login`, `/upgrade`, `/voice`, … | shared: `/name isn't available with <provider>. See …/feature-availability` |
