# Files changed on disk, and `@file#L` mentions (D346-11)

Taken 2026-12-13 with Claude Code 2.1.346 (and 2.1.341 for comparison),
`env -i`, a throw-away copy of the onboarded template home, a scripted
recording stub on a local port (dummy key; a prompt line `CALL <Tool>
<json>` makes it answer with that `tool_use`, the n-th line after n tool
results), `claude -p --input-format stream-json --output-format
stream-json --verbose --permission-mode acceptEdits`. Files were changed
"by the user" from the driver between prompts (`SHELL` steps).

- `*.steps.txt`: the scripted sessions; `d34611-driver.py.txt`: the
  driver of the write/edit/nomention runs.
- `<run>-<version>.requests.txt`: every request the stub received after
  the first user message, one line per block (`$WS` is the working
  directory; text cut at 400 characters).
- `<run>-<version>.final-file.txt`: the file at the end.

## The edited_text_file attachment ("changed on disk")

Before every model call (also after a tool step: `midturn`), Claude Code
checks the files of its read state and, for one whose modification time
is past its entry and whose text differs, re-reads it and sends, in the
role "system" message after the last message:

    Note: <absolute path> changed on disk since you last read it. That's usually deliberate, so take it as the current state rather than reverting it; if the change looks wrong, say so rather than undoing it yourself — otherwise no need to call it out. Here are the relevant changes (shown with line numbers):
    <snippet>

- The snippet is the new side of a line diff with 8 lines of context,
  numbered as Read numbers lines (`N<TAB>text`), hunks joined by
  `\n...\n` (`more`: m.txt, three changes); 2.1.337 code `qgd` cuts it
  at 8192 characters (`\n\n... [N lines truncated] ...`).
- When the entry kept no text (the file was over 4096 bytes when it was
  read or written: `more`, big.txt of 7700 bytes) the note ends "The
  changes are not shown here; use Read if you need the current
  content." instead.
- Only entries without offset and limit count: a file Write or Edit
  wrote (`write`, `twice` after the Edit) or a `cat <file>` through Bash
  showed (`more`, c.txt). A file read with the Read tool, a mention, or
  the note's own re-read gets no note when it changes again (`twice`
  "second" and "fourth", `wholemention` "and now?", `aftermention` "and
  now?"). The next Write of such a file is refused: `File has been
  modified since read, …` (`aftermention`).

## D346-11

Claude writes f.txt, the user changes line 4, then sends `@f.txt#L2-3
make these lines upper case` and Claude writes the file back from its
own copy (the stub plays `Write`).

- 2.1.341: the user message carries the mention (Read call and lines
  2-3) and no note: the range read replaced the Write's entry before
  the check, so the model never learns of the user's line 4 and its
  Write undoes it (`write-341`; `edit-341` and `nomention-341` for the
  Edit and the no-mention cases).
- 2.1.346: the same message carries the mention and, after it, the
  "changed on disk" note with the whole file (the check runs before the
  mention's read). The stub's scripted Write still goes through (the
  note's re-read and then the range read are current), but a model now
  sees the user's line 4 before it writes.
- A whole-file mention (`@f.txt`) of a changed file sends the file with
  its change and no note, in both versions (`wholemention`).
