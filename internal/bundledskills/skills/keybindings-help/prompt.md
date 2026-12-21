# Keybindings Skill

Create or modify `~/.sxh/keybindings.json` to customize keyboard shortcuts.

## CRITICAL: Read Before Write

**Always read `~/.sxh/keybindings.json` first** (it may not exist yet). Merge changes with existing bindings — never replace the entire file.

- Use **Edit** tool for modifications to existing files
- Use **Write** tool only if the file does not exist yet

## File Format

```json
{
  "$schema": "https://www.schemastore.org/claude-code-keybindings.json",
  "$docs": "https://code.claude.com/docs/en/keybindings",
  "bindings": [
    {
      "context": "composer",
      "bindings": {
        "ctrl+e": "composer:externalEditor"
      }
    }
  ]
}
```

Always include the `$schema` and `$docs` fields. (sxh's file has Claude Code's shape, so both links are Claude Code's; Claude Code's own keybindings.json loads in sxh too.)

## Keystroke Syntax

**Modifiers** (combine with `+`):
- `ctrl` (alias: `control`)
- `alt` (aliases: `opt`, `option`) — note: `alt` and `meta` are identical in terminals
- `shift`
- `meta` — same key as `alt` in terminals (Option key on macOS)
- `cmd` (aliases: `command`, `super`, `win`) — Command key on macOS, Windows key on Windows, Super key on Linux; not the same as `meta`. Most terminals never send it (only ones that report the Super modifier, such as through the Kitty keyboard protocol or xterm `modifyOtherKeys`), so prefer `ctrl` for bindings that should work everywhere
- `hyper` — like `cmd`, only sent by terminals that report it

**Special keys**: `escape`/`esc`, `enter`/`return`, `tab`, `space`, `backspace`, `delete`, `insert`, `up`, `down`, `left`, `right`, `home`, `end`, `pageup`/`pgup`, `pagedown`/`pgdown`, `f1`–`f63`

**Chords**: Space-separated keystrokes, e.g. `ctrl+k ctrl+s` (3-second timeout between keystrokes). A chord must start with a non-printing key (one with `ctrl` or `alt`, or a special key), and a key cannot be bound both alone and as a chord's first key in the same context.

**Examples**: `ctrl+shift+p`, `alt+enter`, `ctrl+k ctrl+n`

## Unbinding Default Shortcuts

Set a key to `null` to remove its default binding:

```json
{
  "context": "composer",
  "bindings": {
    "ctrl+s": null
  }
}
```

Unbind a key in the context that binds it (see Available Actions): `null` for a key the context does not bind is reported.

## How User Bindings Interact with Defaults

- User bindings are **additive** — they are added on top of the default bindings; binding a key the context already binds replaces that key's default in that context
- To **move** a binding to a different key: unbind the old key (`null`) AND add the new binding
- A context only needs to appear in the user's file if they want to change something in that context
- A key not bound in a context falls back to its parent context (see Available Contexts)

## Common Patterns

### Rebind a key
To change the external editor shortcut from `ctrl+g` to `ctrl+e`:
```json
{
  "context": "composer",
  "bindings": {
    "ctrl+g": null,
    "ctrl+e": "composer:externalEditor"
  }
}
```

### Add a chord binding
```json
{
  "context": "global",
  "bindings": {
    "ctrl+k ctrl+t": "app:toggleTodos"
  }
}
```

### Run a slash command
```json
{
  "context": "global",
  "bindings": {
    "ctrl+x ctrl+d": "command:diff"
  }
}
```

## Behavioral Rules

1. Only include contexts the user wants to change (minimal overrides)
2. Validate that actions and contexts are from the known lists below
3. Warn the user proactively if they choose a key that conflicts with reserved shortcuts or common tools like tmux (`ctrl+b`) and screen (`ctrl+a`)
4. When adding a new binding for an existing action, the new binding is additive (existing default still works unless explicitly unbound)
5. To fully replace a default binding, unbind the old key AND add the new one

## Validation

sxh validates `~/.sxh/keybindings.json` when it starts and reloads it without a restart (when the terminal regains focus, after `/keybindings` closes the editor, and on the next key press after the file changed). Each problem skips only its own entry; everything else, and the defaults, stays in force. Problems show in the warning row (`keybindings.json: N problems · /keybindings to fix`), as a toast on reload, and one by one under System diagnostics in `/status`. After editing the file, re-check it against the rules below and fix anything that matches.

### Common Issues and Fixes

| Issue | Cause | Fix |
| --- | --- | --- |
| `invalid JSON: …` | The file does not parse (nothing in it is applied) | Fix the JSON; `//` comments and trailing commas are allowed |
| `unknown context "X"` | Typo or invalid context name | Use exact context names from the Available Contexts table |
| `unknown action "X"` | Typo or invalid action name | Use an action from the Available Actions table, or `"command:<name>"` |
| `value must be an action name, "command:<name>" or null` | Action value is not a string or null | Actions must be strings like `"app:redraw"` or `null` to unbind |
| `X is reserved and cannot be rebound` | The key is one of the Reserved Shortcuts below | Choose a different key |
| `… is not remappable` | The key or action is `app:interrupt` (ctrl+c) or `app:exit` (ctrl+d) | Remove the binding |
| `bound more than once in this context; the first one wins` | Same key bound to two actions in one context | Remove the duplicate |
| `a chord must start with a non-printing key such as ctrl+x` | A chord such as `g g` starts with a key that types text | Start the chord with a modifier or special key |
| `X starts the chord "Y" …` / `the chord prefix X is bound alone …` | A key is bound both alone and as a chord's first key in one context | Unbind one of them |
| `not bound in this context …` | `null` for a key the context does not bind | Remove the entry, or unbind the key in the context the message names |
| `malformed keystroke: …` | A misspelled modifier or key name (such as `ctl` for `ctrl`), or two keys joined with `+` instead of a space | Correct it using the Keystroke Syntax list, or put a space between the keystrokes of a chord |

### Example (`/status`, System diagnostics)

```
Keybindings: global "ctrl+c": ctrl+c is reserved and cannot be rebound · choose another key
Keybindings: chat "ctrl+q": unknown action "chat:quit" · use an action /keybindings lists, or "command:<name>"
```

Every problem means that binding is ignored, and must be fixed.

## Reserved Shortcuts

### Non-rebindable (errors)
- `ctrl+c` — Cannot be rebound - used for interrupt/exit (hardcoded)
- `ctrl+d` — Cannot be rebound - used for exit (hardcoded)
- `ctrl+m` — Cannot be rebound - identical to Enter in terminals (both send CR)
- `ctrl+[` — Cannot be rebound - identical to Escape in terminals
- `ctrl+i` — Cannot be rebound - identical to Tab in terminals
- `ctrl+h` — Cannot be rebound - identical to Backspace in terminals

These may still follow a chord prefix (`ctrl+x ctrl+d` is fine).

### Terminal reserved (not reported; warn the user)
- `ctrl+z` — Unix process suspend (SIGTSTP); sxh binds it to `app:suspend`
- `ctrl+\` — Terminal quit signal (SIGQUIT) (will not work)
- `ctrl+s` / `ctrl+q` — XON/XOFF flow control in some terminals

### macOS reserved (not reported; warn the user)
- `cmd+v` — macOS system paste
- `cmd+x` — macOS system cut
- `cmd+q` — macOS quit application
- `cmd+w` — macOS close window/tab
- `cmd+tab` — macOS app switcher
- `cmd+space` — macOS Spotlight

## Available Contexts

Context names are matched case-insensitively. Claude Code's names are accepted too: `Chat` is `composer`, `Confirmation` is `confirm`, `Config` is `settings`, `Scroll` and `Task` are `global`, `Pane` is `agents`, `DiffDialog` is `diff`, `AbovePromptSelect` is `question`. A block for one of Claude Code's contexts sxh has no surface for (`HeldMessage`, `FeedbackSurvey`, `AbovePrompt`, `AbovePromptInput`, `PaneField`, `SessionTabs`, `ProactivityMenu`, `Plugin`) is read and ignored.

A key not bound in a context falls back to its parent context.

| Context | Parent | Description |
| --- | --- | --- |
| `global` | — | Active everywhere, regardless of focus |
| `composer` | `global` | When the prompt input is focused (Claude Code's `Chat`) |
| `autocomplete` | `composer` | When the autocomplete menu is visible |
| `historySearch` | `composer` | When searching prompt history (ctrl+r) |
| `vimInsert` | `composer` | In vim INSERT mode in the prompt input |
| `vimNormal` | `composer` | In vim NORMAL mode in the prompt input |
| `vimVisual` | `composer` | In vim VISUAL mode in the prompt input |
| `transcript` | `global` | When viewing the transcript (ctrl+o) |
| `select` | `global` | When a select/list component is focused |
| `confirm` | `select` | When a permission dialog is shown (Claude Code's `Confirmation`) |
| `plan` | `confirm` | When the plan approval dialog is shown |
| `tabs` | `select` | When tab navigation is active |
| `tasks` | `select` | When the background tasks or workflows dialog is open |
| `agents` | `select` | Accepted (Claude Code's `Pane` maps here); no sxh surface reads it yet |
| `diff` | `select` | Accepted (Claude Code's `DiffDialog` maps here); no sxh surface reads it yet |
| `question` | `select` | When the model asks a question (Claude Code's `AbovePromptSelect` maps here) |
| `hub` | `select` | Accepted; no sxh surface reads it yet |
| `settings` | `global` | When the settings menu (/config) is open |
| `footer` | `global` | When footer indicators are focused |
| `modelPicker` | `select` | When the model picker is open |
| `effortSlider` | `select` | When the effort slider is open |
| `themePicker` | `select` | When the theme picker is open |
| `help` | `tabs` | When the help overlay is open |
| `messageSelector` | `select` | When the message selector (rewind) is open |
| `diffPanel` | `global` | When the diff sidebar panel is open |
| `attachments` | `global` | When navigating image attachments in a select dialog |
| `selection` | `global` | While the keyboard cursor is shown (Shift+Left at an empty prompt) |
| `permissionPrompt` | `global` | When you can report a permission prompt as unwanted, or allow or deny a blocked command or site |
| `permissions` | `tabs` | When the permission rules dialog (/permissions) is open |
| `btw` | `global` | When the side question panel (/btw) is open |
| `tui4Input` | `global` | When a one-line input dialog is open |
| `resume` | `global` | When the session picker (/resume) is open |
| `rewind-confirm` | `global` | When the rewind confirmation is shown |
| `agentsHub` | `global` | When the agents hub is open |
| `feedback` | `global` | When the feedback dialog (/feedback) is open |

## Available Actions

Besides these, `"command:<name>"` runs the slash command `/<name>` (for example `"command:status"`). Claude Code's action names are accepted for the actions sxh has (`chat:submit` is `composer:submit`, `chat:cancel` is `app:escape`, `chat:killAgents` is `agents:stopAll`, `scroll:lineUp` is `transcript:scrollUp`, …). `app:interrupt` (ctrl+c) and `app:exit` (ctrl+d) cannot be rebound.

| Action | Default Key(s) | Context | Description |
| --- | --- | --- | --- |
| `app:interrupt` | `ctrl+c` | `global` | Copy selection, interrupt the turn, clear the draft, or exit (press twice) |
| `app:exit` | `ctrl+d` | `global` | Exit on an empty composer (press twice) |
| `app:escape` | `esc` | `global` | Close, cancel or interrupt (the Esc stack) |
| `app:toggleTranscript` | `ctrl+o` | `global` | Toggle transcript mode |
| `app:toggleTodos` | `ctrl+t` | `global` | Show or hide the todo list |
| `app:cycleMode` | `shift+tab` | `global` | Cycle permission modes |
| `app:modelPicker` | `alt+p` | `global` | Open the model picker |
| `app:toggleThinking` | `alt+t` | `global` | Turn thinking on or off for this session |
| `app:fastMode` | `alt+o` | `global` | Show or hide the fast mode panel |
| `app:redraw` | `ctrl+l` | `global` | Clear and redraw the screen |
| `app:suspend` | `ctrl+z` | `global` | Suspend to the shell |
| `command:help` | `f1` | `global` | Open help |
| `app:shortcuts` | `?` | `global` | Toggle the shortcuts panel (empty composer) |
| `app:openArtifact` | `ctrl+]` | `global` | Open the most recent artifact from this session |
| `agents:stopAll` | `ctrl+x ctrl+k` | `global` | Stop background agents (press twice) |
| `composer:sendNow` | `ctrl+x ctrl+s`, `ctrl+enter`, `alt+s` | `global` | Send the queued messages (or the draft) to the running turn now |
| `scroll:top` | `ctrl+home` | `global` | Scroll to the top |
| `scroll:bottom` | `ctrl+end` | `global` | Scroll to the bottom and follow |
| `scroll:halfPageUp` | `pgup` | `global` | Scroll up half a page |
| `scroll:halfPageDown` | `pgdown` | `global` | Scroll down half a page |
| `selection:copy` | `ctrl+shift+c` | `global` | Copy the selection |
| `app:diffFileListUp` | `ctrl+up`, `alt+up` | `global` | Scroll the diff panel's file list up |
| `app:diffFileListDown` | `ctrl+down`, `alt+down` | `global` | Scroll the diff panel's file list down |
| `task:background` | `ctrl+b`, `ctrl+x ctrl+b` | `global` | Move the running shell command to the background |
| `abovePrompt:focus` | `ctrl+x tab` | `global` | Move the focus to the band above the prompt, then each open pane, then back to the prompt |
| `pane:close` | `ctrl+x x` | `global` | Close the focused pane |
| `abovePrompt:toggle` | `ctrl+x ctrl+a` | `global` | Fold or unfold the band above the prompt |
| `scroll:prevPrompt` | `alt+{` | `global` | Scroll to the previous prompt |
| `scroll:nextPrompt` | `alt+}` | `global` | Scroll to the next prompt |
| `composer:submit` | `enter` | `composer` | Submit, or queue while a turn runs |
| `composer:newline` | `ctrl+j`, `alt+enter`, `shift+enter` | `composer` | Insert a newline |
| `composer:queueSubmit` | `ctrl+x enter` | `composer` | Queue the draft even when idle |
| `composer:undo` | `ctrl+_`, `ctrl+/` | `composer` | Undo |
| `composer:redo` | `alt+/` | `composer` | Redo (vim) |
| `composer:externalEditor` | `ctrl+g`, `ctrl+x ctrl+e` | `composer` | Edit the draft in $VISUAL/$EDITOR |
| `composer:expandPaste` | `alt+v` | `composer` | Expand a collapsed paste in place |
| `composer:increaseEffort` | `shift+up`, `ctrl+x =`, `ctrl+x ctrl+=` | `composer` | Raise the session's effort one level |
| `composer:decreaseEffort` | `shift+down`, `ctrl+x -`, `ctrl+x ctrl+-`, `ctrl+x ctrl+_` | `composer` | Lower the session's effort one level |
| `composer:workflowKeywordToggle` | `alt+w` | `composer` | Ignore or use the draft's ultracode keyword |
| `composer:stash` | `ctrl+s` | `composer` | Stash or restore the draft |
| `composer:pasteImage` | `ctrl+v` | `composer` | Paste an image |
| `history:prev` | `ctrl+p` | `composer` | Previous prompt in history |
| `history:next` | `ctrl+n` | `composer` | Next prompt in history |
| `history:search` | `ctrl+r` | `composer` | Search prompt history |
| `autocomplete:accept` | `tab` | `autocomplete` | Accept the suggestion |
| `autocomplete:prev` | `up`, `ctrl+p` | `autocomplete` | Previous suggestion |
| `autocomplete:next` | `down`, `ctrl+n` | `autocomplete` | Next suggestion |
| `autocomplete:dismiss` | `esc` | `autocomplete` | Close the suggestions and keep the text |
| `historySearch:next` | `ctrl+r` | `historySearch` | Older prompt |
| `historySearch:scope` | `ctrl+s` | `historySearch` | Change scope: session, project, everywhere |
| `historySearch:accept` | `enter`, `tab` | `historySearch` | Use the prompt (put it in the composer) |
| `historySearch:cancel` | `esc` | `historySearch` | Close the picker, keep the draft |
| `vim:normal` | `esc` | `vimInsert` | Leave VISUAL mode (vim) |
| `composer:redo` | `ctrl+r` | `vimNormal` | Redo (vim) |
| `vim:normal` | `esc` | `vimVisual` | Leave VISUAL mode (vim) |
| `transcript:exit` | `q`, `ctrl+o`, `esc` | `transcript` | Leave transcript mode |
| `transcript:scrollUp` | `up`, `k`, `ctrl+p` | `transcript` | Scroll up one row |
| `transcript:scrollDown` | `down`, `j`, `ctrl+n` | `transcript` | Scroll down one row |
| `transcript:halfPageUp` | `ctrl+u` | `transcript` | Scroll up half a page |
| `transcript:halfPageDown` | `ctrl+d` | `transcript` | Scroll down half a page |
| `transcript:pageUp` | `b`, `ctrl+b` | `transcript` | Scroll up a page |
| `transcript:pageDown` | `space`, `ctrl+f` | `transcript` | Scroll down a page |
| `transcript:top` | `g`, `home` | `transcript` | Go to the top |
| `transcript:bottom` | `G`, `end` | `transcript` | Go to the bottom |
| `transcript:prevPrompt` | `{` | `transcript` | Previous prompt |
| `transcript:nextPrompt` | `}` | `transcript` | Next prompt |
| `transcript:search` | `/` | `transcript` | Search the transcript |
| `transcript:nextMatch` | `n` | `transcript` | Next match |
| `transcript:prevMatch` | `N` | `transcript` | Previous match |
| `transcript:printToScrollback` | `[` | `transcript` | Print the transcript to the scrollback |
| `transcript:openInEditor` | `v` | `transcript` | Open the transcript in $EDITOR |
| `transcript:toggleShowAll` | `ctrl+e` | `transcript` | Expand or collapse every item |
| `transcript:help` | `?` | `transcript` | Show transcript keys |
| `transcript:copyItem` | `y` | `transcript` | Copy the item under the cursor |
| `transcript:selectUp` | `shift+up` | `transcript` | Extend the selection up a row |
| `transcript:selectDown` | `shift+down` | `transcript` | Extend the selection down a row |
| `transcript:selectLeft` | `shift+left` | `transcript` | Extend the selection left a cell |
| `transcript:selectRight` | `shift+right` | `transcript` | Extend the selection right a cell |
| `transcript:selectHome` | `shift+home` | `transcript` | Extend the selection to the start of the row |
| `transcript:selectEnd` | `shift+end` | `transcript` | Extend the selection to the end of the row |
| `select:prev` | `up`, `ctrl+p`, `k` | `select` | Previous option |
| `select:next` | `down`, `ctrl+n`, `j` | `select` | Next option |
| `select:accept` | `enter` | `select` | Choose the highlighted option |
| `select:cancel` | `esc` | `select` | Cancel |
| `select:choose` | `1`, `2`, `3`, `4`, `5`, `6`, `7`, `8`, `9` | `select` | Choose option N |
| `select:pageUp` | `pgup` | `select` | Up one page of options |
| `select:pageDown` | `pgdown` | `select` | Down one page of options |
| `select:first` | `home` | `select` | First option |
| `select:last` | `end` | `select` | Last option |
| `confirm:amend` | `tab` | `confirm` | Amend the answer with feedback |
| `confirm:editInput` | `ctrl+e` | `confirm` | Edit the command before approving it |
| `plan:edit` | `ctrl+g` | `plan` | Edit the plan in $EDITOR |
| `tabs:prev` | `left`, `shift+tab` | `tabs` | Previous tab |
| `tabs:next` | `right`, `tab` | `tabs` | Next tab |
| `tasks:stop` | `x` | `tasks` | Stop the selected task |
| `tasks:back` | `left` | `tasks` | Back to the task list |
| `tasks:foreground` | `f` | `tasks` | Open the agent's transcript |
| `tasks:pageUp` | `pgup` | `tasks` | Scroll the output up |
| `tasks:pageDown` | `pgdown` | `tasks` | Scroll the output down |
| `tasks:close` | `space` | `tasks` | Close the task detail |
| `question:next` | `tab` | `question` | Next question |
| `question:prev` | `shift+tab` | `question` | Previous question |
| `question:externalEditor` | `ctrl+g` | `question` | Edit the typed answer in $EDITOR |
| `composer:pasteImage` | `ctrl+v` | `question` | Paste an image |
| `select:prev` | `up`, `ctrl+p` | `settings` | Previous option |
| `select:next` | `down`, `ctrl+n` | `settings` | Next option |
| `select:accept` | `enter` | `settings` | Choose the highlighted option |
| `select:cancel` | `esc` | `settings` | Cancel |
| `config:search` | `/` | `settings` | Search the settings |
| `tabs:prev` | `left` | `settings` | Previous tab |
| `tabs:next` | `right` | `settings` | Next tab |
| `config:toggle` | `space` | `settings` | Change the highlighted setting |
| `config:nextTab` | `tab` | `settings` | Next settings tab |
| `config:prevTab` | `shift+tab` | `settings` | Previous settings tab |
| `footer:up` | `up`, `ctrl+p` | `footer` | Previous row, or back to the prompt from the first |
| `footer:down` | `down`, `ctrl+n` | `footer` | Next row |
| `footer:next` | `right` | `footer` | Next pill |
| `footer:previous` | `left` | `footer` | Previous pill |
| `footer:openSelected` | `enter` | `footer` | Open the selected pill or row |
| `footer:clearSelection` | `esc` | `footer` | Back to the prompt |
| `footer:close` | `x` | `footer` | Stop or remove the selected row |
| `modelPicker:decreaseEffort` | `left` | `modelPicker` | Lower the highlighted model's effort |
| `modelPicker:increaseEffort` | `right` | `modelPicker` | Raise the highlighted model's effort |
| `modelPicker:thisSessionOnly` | `s` | `modelPicker` | Use the model for this session only |
| `effortSlider:decreaseEffort` | `left` | `effortSlider` | Lower the effort |
| `effortSlider:increaseEffort` | `right` | `effortSlider` | Raise the effort |
| `effortSlider:toggleUltracode` | `tab` | `effortSlider` | Turn Ultracode on or off |
| `effortSlider:thisSessionOnly` | `s` | `effortSlider` | Use the effort for this session only |
| `theme:toggleSyntaxHighlighting` | `ctrl+t` | `themePicker` | Turn syntax highlighting on or off |
| `theme:editCustom` | `ctrl+e` | `themePicker` | Edit the highlighted custom theme |
| `app:cycleDiffBase` | `ctrl+x b` | `diffPanel` | Diff panel: this session, uncommitted, branch |
| `attachments:next` | `right` | `attachments` | Next image |
| `attachments:previous` | `left` | `attachments` | Previous image |
| `attachments:remove` | `backspace`, `delete` | `attachments` | Remove the image |
| `attachments:exit` | `down`, `esc` | `attachments` | Back to the text |
| `selection:openLink` | `ctrl+]` | `selection` | Open the link at the cursor |
| `selection:clear` | `backspace`, `esc` | `selection` | Leave the keyboard cursor |
| `selection:extendLeft` | `shift+left` | `selection` | Select a cell to the left |
| `selection:extendRight` | `shift+right` | `selection` | Select a cell to the right |
| `selection:extendUp` | `shift+up` | `selection` | Select a row up |
| `selection:extendDown` | `shift+down` | `selection` | Select a row down |
| `selection:extendLineStart` | `shift+home` | `selection` | Select to the start of the row |
| `selection:extendLineEnd` | `shift+end` | `selection` | Select to the end of the row |
| `permissionPrompt:allowBlocked` | `ctrl+x y` | `permissionPrompt` | Always allow the blocked command or site in this project |
| `permissionPrompt:allowBlockedOnce` | `ctrl+x o` | `permissionPrompt` | Allow the blocked command once (a site: for this session) |
| `permissionPrompt:denyBlocked` | `ctrl+x d` | `permissionPrompt` | Deny the blocked command or site and go on to the next prompt |
| `permissions:search` | `/` | `permissions` | Search permission rules |
| `btw:copy` | `c` | `btw` | Copy the side answer |
| `btw:fork` | `f` | `btw` | Fork the session with the side question |
| `btw:close` | `esc`, `enter`, `space` | `btw` | — |
| `btw:scrollUp` | `up`, `ctrl+p` | `btw` | Scroll the side answer up |
| `btw:scrollDown` | `down`, `ctrl+n` | `btw` | Scroll the side answer down |
| `btw:pageUp` | `pgup` | `btw` | Scroll the side answer up a page |
| `btw:pageDown` | `pgdown` | `btw` | Scroll the side answer down a page |
| `btw:top` | `home` | `btw` | Go to the top of the side answer |
| `btw:bottom` | `end` | `btw` | Go to the bottom of the side answer |
| `btw:older` | `[`, `shift+left` | `btw` | Show the older side question |
| `btw:newer` | `]`, `shift+right` | `btw` | Show the newer side question |
| `btw:cycleOlder` | `tab` | `btw` | Cycle to the older side question |
| `btw:cycleNewer` | `shift+tab` | `btw` | Cycle to the newer side question |
| `btw:clearHistory` | `x` | `btw` | Clear the earlier side questions |
| `select:accept` | `enter` | `tui4Input` | Choose the highlighted option |
| `select:cancel` | `esc` | `tui4Input` | Cancel |
| `select:prev` | `up`, `ctrl+p` | `resume` | Previous option |
| `select:next` | `down`, `ctrl+n` | `resume` | Next option |
| `select:accept` | `enter` | `resume` | Choose the highlighted option |
| `select:cancel` | `esc` | `resume` | Cancel |
| `resume:rename` | `ctrl+r` | `resume` | Rename the highlighted session |
| `resume:all` | `ctrl+a` | `resume` | Show sessions of every workspace |
| `resume:worktrees` | `ctrl+w` | `resume` | Show worktree sessions of this repository |
| `resume:branch` | `ctrl+b` | `resume` | Show only sessions on the current branch |
| `resume:preview` | `space` | `resume` | Preview the highlighted session |
| `resume:archive` | `ctrl+e` | `resume` | Archive the highlighted session |
| `resume:show_archived` | `ctrl+s` | `resume` | Show or hide archived sessions |
| `resume:expand` | `right` | `resume` | Expand a session's forks |
| `resume:collapse` | `left` | `resume` | Collapse a session's forks |
| `select:prev` | `up`, `ctrl+p` | `rewind-confirm` | Previous option |
| `select:next` | `down`, `ctrl+n` | `rewind-confirm` | Next option |
| `select:accept` | `enter` | `rewind-confirm` | Choose the highlighted option |
| `select:cancel` | `esc` | `rewind-confirm` | Cancel |
| `hub:up` | `up` | `agentsHub` | Select the previous row |
| `hub:down` | `down` | `agentsHub` | Select the next row |
| `hub:top` | `home`, `pgup` | `agentsHub` | Select the first row |
| `hub:bottom` | `end`, `pgdown` | `agentsHub` | Select the last row |
| `hub:groupPrev` | `alt+up`, `ctrl+up` | `agentsHub` | Jump to the previous group |
| `hub:groupNext` | `alt+down`, `ctrl+down` | `agentsHub` | Jump to the next group |
| `hub:open` | `enter` | `agentsHub` | Attach to the session, collapse a group, or dispatch the typed task |
| `hub:attach` | `right` | `agentsHub` | Attach to the selected session |
| `hub:openNth` | `alt+1`, `alt+2`, `alt+3`, `alt+4`, `alt+5`, `alt+6`, `alt+7`, `alt+8`, `alt+9` | `agentsHub` | Attach to the n-th visible session |
| `hub:peek` | `space` | `agentsHub` | Peek at the selected session |
| `hub:children` | `tab` | `agentsHub` | Show or hide the session's subagents |
| `hub:stop` | `ctrl+x`, `alt+x` | `agentsHub` | Stop the session; again within 2 s deletes it (on a group header: every session in it) |
| `hub:terminate` | `alt+shift+x` | `agentsHub` | Terminate the session for good (turns, subagents, processes), after a confirmation |
| `hub:fork` | `alt+f` | `agentsHub` | Fork the selected session |
| `hub:pin` | `ctrl+t`, `alt+p` | `agentsHub` | Pin the session to the top, or unpin it |
| `hub:rename` | `ctrl+r`, `alt+r` | `agentsHub` | Rename the session in place |
| `hub:moveUp` | `shift+up` | `agentsHub` | Move the session up in its group |
| `hub:moveDown` | `shift+down` | `agentsHub` | Move the session down in its group |
| `hub:groupMode` | `ctrl+s`, `alt+g` | `agentsHub` | Switch views: group by state or by workspace |
| `hub:find` | `ctrl+f` | `agentsHub` | Filter the list (state: name: ws: agent: tag:) |
| `hub:approvals` | `alt+a` | `agentsHub` | Show pending approvals and questions |
| `hub:refresh` | `ctrl+l`, `alt+l` | `agentsHub` | Refresh the list now |
| `hub:dispatchOpen` | `ctrl+enter` | `agentsHub` | Dispatch the typed task and attach |
| `hub:help` | `?`, `f1` | `agentsHub` | Show the shortcuts (?) or every hub key (f1) |
| `hub:back` | `esc` | `agentsHub` | Close the peek, clear the input, or leave the hub |
| `hub:quit` | `ctrl+q` | `agentsHub` | Quit sxh (sessions keep running in sxh-daemon) |
| `select:prev` | `up` | `feedback` | Previous option |
| `select:next` | `down` | `feedback` | Next option |
| `select:accept` | `enter` | `feedback` | Choose the highlighted option |
| `select:cancel` | `esc` | `feedback` | Cancel |
| `footer:focus` | (none) | — | Focus the footer tasks/agents pill |
| `historySearch:prev` | (none) | — | Newer prompt |
| `hub:sessions` | (none) | — | Open the sessions browser (also /resume) |
| `pane:next` | (none) | — | Show the next open pane |
| `pane:previous` | (none) | — | Show the previous open pane |
