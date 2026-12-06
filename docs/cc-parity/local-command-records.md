# Local command records: what each slash command keeps in the conversation

Owner request (2026-12-06): for /rewind, /theme, /model, /plugin, /mcp,
/config, /statusline, /resume, /profile, /branch, /add-dir, /remember,
/init, /feedback, /output-style, /compact, /cd, /btw, /skills and /memory,
"follow whatever Claude Code does" with the outcome.

## How Claude Code 2.1.336 keeps a command's outcome

From the bundle (the slash command dispatcher) and checked live (session
JSONL under `~/.claude/projects/`):

- **User record** (`onDone(text)` of a `local-jsx` command, the default
  display): a meta `<local-command-caveat>` message, then
  `<command-name>/x</command-name>…<command-args>…</command-args>` and
  `<local-command-stdout>text</local-command-stdout>` as user messages. The
  transcript shows `❯ /x args` and `⎿  text`; the model sees all three. An
  empty output is sent as `(no content)` and drawn as the command line only.
- **System record** (`onDone(text, {display: "system"})`): the command and
  the output as `system` / `local_command` messages, drawn the same way; the
  API normaliser turns them into user text, without the caveat.
- **Nothing** (`display: "skip"`, or a dialog closed without `onDone`). In
  the fullscreen presentation (the default) an output ending in
  " dismissed" ("Config dialog dismissed") is dropped too.
- `local` commands (/compact, /output-style) keep the caveat and the
  command as user messages and the output as a system `local_command`
  message: for the model this is the same as a user record.
- Prompt commands (/init, /statusline) are not local records: the command
  and its prompt start a model turn.
- A command that throws keeps its error as `<local-command-stderr>`.

sxh: `session.record_local_command` (feature `local_commands`) keeps a
record as a `local_command` item; `display: "system"` (feature
`local_command_display`, docs/protocol/workspace.md) is the system form,
sent to the model without the caveat. A daemon without `local_commands`
gets the old toast or notice; one without `local_command_display` gets
system outcomes as user records. TUI: `record`, `recordOnClose`
(internal/tui/app/local_command.go).

## Per command × outcome

Evidence: **L** live check of Claude Code 2.1.336 (sessions under
`~/.claude/projects/-tmp-ccrec*` and `-tmp-cclr`, 2026-12-06), **B** the
bundle (`/root/.local/share/claude/versions/2.1.336`).

| Command | Outcome | Claude Code 2.1.336 | sxh now | Evidence |
|---|---|---|---|---|
| /rewind | Esc in the picker | nothing kept | nothing kept (unchanged) | L |
| /rewind | conversation restored | nothing kept; conversation cut, prompt back in the composer | same: nothing shown or kept (TOOL-67) | L |
| /rewind | code restore skipped files | warning `Restored the code, but skipped N files …` | transient warning `Restored the code, but skipped N files:` with the files; side effects not undone | B |
| /theme | theme chosen | user: `Theme set to dark-ansi` | user: `Theme set to <name>` | L |
| /theme | Esc in the picker | user: `Theme set to <theme in use>` | same | L |
| /theme | save failed | (error in dialog) | system: the error | — |
| /model | model chosen / `/model x` | user: ``Set model to `X` for this session only`` (or `…and saved as your default…`) | user: ``Set model to `x` [with E effort] for this session only`` | L |
| /model | Esc / same model | system: ``Kept model as `X` `` | system: ``Kept model as `x` `` | L |
| /model | unknown model | system: `Model 'x' not found` | system: the daemon's refusal | L |
| /model | Alt+P picker (not the command) | — | toast (unchanged) | — |
| /plugin | dialog closed | user, empty: `❯ /plugin` (`(no content)`) | same | L |
| /plugin | `/plugin <unknown args>` | opens the dialog; on close user `(no content)` with the args | user: the usage line | L |
| /plugin | `disable <not installed>` | user: `Plugin "x" isn't installed in this project` | user: `No plugin named x (see /plugin)` | L |
| /plugin | disable done / enable review | user | user: `Disabled plugin …`; enable review dialog closes as an empty user record | B |
| /mcp | dialog closed | nothing | nothing | L |
| /mcp | `enable x` / `disable x` | user: `Turned on MCP server "x"` / `Turned off MCP server "x"` | same | L |
| /mcp | `reconnect x` | user: `Reconnected to x.` / `Couldn't reconnect to x` | same (with sxh's status detail) | B |
| /mcp | unknown server | user: `MCP server "x" not found` | user: the daemon's refusal | L |
| /mcp | auth start / finish | user | user | B |
| /config | dialog closed untouched | nothing (`Config dialog dismissed`, dropped in fullscreen) | nothing | L, B |
| /config | settings changed in the dialog | user: `Set Show tips to off` (one line per change) | user: `Set <Label> to <value>` lines; the toast still shows at once | L, B |
| /config | `key=value` | user (via the dialog path) | user: `Set key to value` | B |
| /config | unknown/invalid key | system: `x isn't a /config setting. Run /config to see what's available.` | system: sxh's error (`unknown setting "x"`, …) | L |
| /statusline | any | prompt command (an agent edits settings.json); no local record | sxh-specific local command: user record of `Status line command saved to …` / `removed from …`, stderr on failure | B |
| /resume | Esc in the picker | system: `Resume cancelled` | same | L |
| /resume | unknown argument | user: `Session x was not found.` | same | L |
| /resume | session resumed | nothing kept (the session changes) | nothing kept; transient toast | B |
| /resume | the current session | — | user: `Already in this session` | — |
| /profile | any | no Claude Code command | unchanged (toasts) | B (no `name:"profile"`) |
| /branch | branched | system, in the new session: `Branched session. You're now in the new one (id). Back to the original: /resume id …` | system, in the new session: same sentence with sxh's names | L |
| /branch | failed | (stderr) | stderr: `branch failed: …` | B |
| /add-dir | added | user: `Added x as a working directory for this session · /permissions to manage` | user: `Added x as a working directory for this session · /remove-dir to remove it` (sxh's /permissions does not manage directories) (TOOL-68) | L |
| /add-dir | already covered | user: `x is already the current working directory.` / `…already added as a working directory.` / `…already accessible within the … working directory y.` | same texts (TOOL-68) | B |
| /add-dir | not found / not a directory | user: `Path x was not found.` / `x is not a directory. Did you mean to add the parent directory y?` | same texts (sxh-daemon's refusal) (TOOL-68) | L, B |
| /add-dir | no argument | dialog "Add directory to workspace" (`Directory path` field, placeholder `../other-project`, Tab completion); Enter adds (refusal shown under the field); Esc: user `Did not add a working directory.` | same dialog and records, Tab completion (TOOL-66, TOOL-76) | L, B |
| /remember | any | no Claude Code command | unchanged (notices) | B (no `name:"remember"`) |
| /init | any | prompt command: a model turn, no local record | unchanged (the prompt is sent as a turn; progress toasts) | B |
| /feedback | closed | user, empty: `❯ /feedback` | same | L |
| /feedback | bundle written / failed | (submission flow) | user: `Wrote <path>` …; stderr on failure | — |
| /output-style | style set | `Output style set to Concise` (caveat + command user, output system) | user: `Output style set to x` | L |
| /output-style | unknown style | `Unknown output style "x". Available styles: …` | user: same text (TOOL-65) | L |
| /output-style | the current style | `Output style is already X` | user: same text; nothing sent (TOOL-65) | B |
| /output-style | no argument | `Output style: X`, `Available styles:` (`- name (current): description`), `Usage: /output-style <style>` as the output | user: same text, plus skipped style files and a missing configured style; no picker (TOOL-65) | L, B |
| /compact | done | user (after the boundary): `Compacted (ctrl+o to see full summary)` | user: same text, sent when the compaction turn ends | L |
| /compact | refused / failed | stderr (thrown error) | stderr: `Nothing to compact yet`, `Compaction failed: …` | B |
| /cd | moved | system: `Moved to x` | system: `Moved to x` (TOOL-69) | B |
| /cd | same directory | user: `Already in x.` | same (TOOL-69) | B |
| /cd | cancelled / not found / no argument | user: `Staying in x` / `Couldn't find a directory at x.` / `Usage: /cd <path>` | user: the daemon's refusal / `Usage: /cd <path>` (TOOL-69) | L |
| /btw | answered, closed | nothing kept | nothing kept (unchanged) | L |
| /skills | closed untouched | system: `No changes` | system: `No changes` (sxh's /skills only lists) | L |
| /skills | skills toggled | system: `Updated N skill(s) in this project` | — (no toggling in sxh) | L |
| /memory | closed | system: `Closed memory` | same | L |
| /memory | file opened | system: `Opened ./CLAUDE.md` + editor hint (the pane closes) | system: `Opened <path>` lines when the pane closes (it stays open while editing) | B |
| /memory | nothing to show | system: `Couldn't open …` | system: the reasons | B |

## Remaining differences

Closed on 2026-12-06 (TOOL-65..69): /output-style without an argument
prints Claude Code's list (no picker, so no Esc case), /add-dir without an
argument opens Claude Code's dialog, /rewind shows nothing after a clean
restore, and the /add-dir, /cd and /output-style texts are Claude Code's.

- Closed on 2026-12-07 (TOOL-75, TOOL-76): `/add-dir <path>` checks the
  path (`session.add_dir {check: true}`), then asks Claude Code's "Yes, for
  this session / Yes, and remember this directory / No"; remember appends the
  directory to the local settings' `permissions.additionalDirectories`
  (`.sxh/settings.local.json`; Claude Code writes `.claude/settings.local.json`).
  The dialog without a path completes directory names with Tab, Up/Down
  choosing among at most 10; it reads the client's file system, which is
  sxh-daemon's when both run on one machine.
- The /add-dir record ends with `· /remove-dir to remove it` where Claude
  Code says `· /permissions to manage`: sxh's /permissions manages rules,
  not directories.
- /rewind still reports files a code restore skipped or failed and side
  effects it can't undo (Claude Code warns about skipped files only).
- Closed on 2026-12-07 (TOOL-77): /cd moves the whole session
  (`session.move`: primary root and working directory, instructions and
  settings from the next turn) with Claude Code's refusals; a directory not
  yet trusted asks "Moving to a new directory:" (`No, stay put` focused,
  `Yes, move here` trusts it), Esc or No keeps `Staying in x`. Claude Code's
  project MCP approval and departed-directory notes after the move are not
  ported (sxh loads project MCP servers through its own trust).
- /init sends its prompt as a visible user turn (Claude Code shows `/init`
  and keeps the prompt as a meta message); this is how sxh runs all prompt
  commands and is outside this change.
- /model shows model ids instead of display names (sxh has no display
  names); /plugin, /mcp and /config refusals are sxh-daemon's texts.
- /profile and /remember have no Claude Code counterpart and keep their
  toasts and notices.
