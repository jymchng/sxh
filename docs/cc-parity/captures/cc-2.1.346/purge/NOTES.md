# `claude purge` (D345-23, D346-29)

Claude Code 2.1.346, Linux, measured 2026-12-13 on a copy of the
onboarded template home (`CLAUDE_CONFIG_DIR=<copy>/.claude`); stdin is
not a terminal, so the project path is given.

## Plan and result

`claude purge <project> --dry-run` prints one entry per item, the kind
padded to 8 columns and the description on the next line under the path:

    Would delete for <project>:

      dir:    ~/.claude/projects/<encoded project>
               project transcripts (.jsonl) and memory/
      dir:    ~/.claude/file-history/<session id>
               session file edit history
      config: projects["<project>"]
               project entry in ~/.claude/.claude.json (trust, history, MCP servers)
      filter: ~/.claude/history.jsonl
               1 prompt typed in this project


    Purging deletes data only on this computer, not anything stored by Anthropic.
    Dry run: 4 items would be deleted.

A real run (`--yes`) prints "Deleted:", the group labels ("project
transcripts (.jsonl) and memory/", "session file edit history", "session
task lists", "session debug logs", …) and "Purged N items for
<project>.". With nothing to delete: stderr "No Claude Code project data
found for <project> under <config>.", exit 1.

## A linked project folder (D345-23)

`projects/<encoded project>` is a symbolic link: stderr, exit 1:

    Couldn't delete 1 item:
      project transcripts (.jsonl) and memory/
        <dir> is a link, so it was left. Another project may use the folder behind it. Delete only what this project saved there, then remove the link if this message stays.

The other items (session file history, the config entry) are still
deleted. stdout adds "Saved the session ids and folder names of what's
left, with this project's path, in <config>/state/deleted-transcripts so
that the next purge can find them." `--all` with a linked entry:
"<entry> is a link, so it was left. Delete what Claude Code saved behind
it, then remove the link if this message stays." A linked `projects`
root is followed on Linux and purged normally (exit 0).

## An unreadable transcript folder (D346-29)

`chmod 000` on the project folder: stderr

    Couldn't read the transcripts in <dir>: permission denied, or another program has the file open (EACCES). They stay, with their sessions' edit history, task lists and debug logs. Fix the cause and run the command again.

`--dry-run` exits 0; a real run exits 1 with the "Couldn't delete 1
item:" block.

sxh: `internal/cli/purge.go`; tests `TestPurgeProject`,
`TestPurgeLinkedAndUnreadableFolders`. sxh keeps no
`state/deleted-transcripts` record: what a failed purge left is found
again by the next run from the folders themselves.
