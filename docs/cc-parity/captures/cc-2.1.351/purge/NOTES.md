# `claude purge`: worktrees and memory (D347-37, D348-45)

Claude Code 2.1.351, Linux, measured 2026-12-17 offline (scratch HOME and
CLAUDE_CONFIG_DIR, stdin not a terminal, so the path is given). `<B>` is
the scratch folder (`/home/sxh-user1/g41/pp`), `<P>` is
`<B>/h/.claude/projects`. Each project folder held `a.jsonl` (one record
with the project's `cwd`) and `memory/MEMORY.md`.

Layout: `<B>/proj` a git repository with worktrees `<B>/wt` (outside),
`<B>/proj/inner` (inside) and `<B>/gone/wt2` (added, then its folder
removed: `git worktree list` still names it); `<B>/proj/sub2` a plain
subfolder; `<B>/plain` not a repository; `<B>/solo` a repository with no
worktree.

## The main checkout

    $ claude purge --dry-run <B>/proj

    Purge plan for <B>/proj:

      dir:    <P>/-home-sxh-user1-g41-pp-proj
               project transcripts (.jsonl) and memory/
      dir:    <P>/-home-sxh-user1-g41-pp-proj-sub2
               project transcripts (.jsonl) and memory/
      dir:    <P>/-home-sxh-user1-g41-pp-proj-inner
               project transcripts (.jsonl) and memory/

    backups/ may still contain this project entry in old .claude.json snapshots (<B>/h/.claude/backups); at most 5 are kept and they rotate out automatically

    Purging deletes data only on this computer, not anything stored by Anthropic.
    Transcripts stay for sessions in <B>/gone/wt2
    Transcripts stay for sessions in <B>/wt
    Git's worktree list can be wrong or miss some worktrees, such as removed ones.
    Check that each path belongs to this project, then run `claude purge <path>`.
    Dry run: 3 item(s) would be deleted.

- Subfolders and worktrees inside the project are purged with it.
- A worktree outside the folder is named only when it has a project
  folder: with `<P>/…-wt` moved away only `<B>/gone/wt2` was named.
- A real run (`-y`) prints the same lines before `Deleted:`, exit 0, and
  leaves the outside worktrees' folders.

## Not a repository, a repository with no outside worktree, a removed folder, a worktree

`<B>/plain`, `<B>/solo`, a project folder that no longer exists, and
`<B>/gone/wt2` all print, after "Purging deletes data only on this
computer, not anything stored by Anthropic.":

    Transcripts may stay for any git worktrees outside the project folder, even removed ones. Run `claude purge <path>` for each.

`claude purge --dry-run <B>/wt` (a linked worktree; its auto memory is the
main checkout's):

      dir:    <P>/-home-sxh-user1-g41-pp-wt
               project transcripts (.jsonl) and memory/; any memory kept elsewhere stays

    backups/ may still contain this project entry in old .claude.json snapshots (…); at most 5 are kept and they rotate out automatically
    Memory stays in <P>/-home-sxh-user1-g41-pp-proj/memory
      It belongs to <B>/proj, whose subfolders and worktrees share it.

    Purging deletes data only on this computer, not anything stored by Anthropic.
    Transcripts may stay for any git worktrees outside the project folder, even removed ones. Run `claude purge <path>` for each.
    Dry run: 1 item(s) would be deleted.

## autoMemoryDirectory in the project's settings

`<B>/am/.claude/settings.json` = `{"autoMemoryDirectory":"<B>/mem"}`:

      dir:    <P>/-home-sxh-user1-g41-pp-am
               project transcripts (.jsonl) and memory/; any memory kept elsewhere stays

    backups/ …
    Memory may stay in the autoMemoryDirectory set in <B>/am/.claude/settings.json
      A project can name any folder there. Check what's there before you delete it.

## Not observed

The bundle also holds "Memory may stay in folders that purge couldn't
check", "Memory may stay for sessions in", "Purge couldn't check that
folder's settings for autoMemoryDirectory.", "That folder is gone. If it
was a worktree, check its main checkout's memory." and
"CLAUDE_CODE_REMOTE_MEMORY_DIR sets this folder." None was reached by the
layouts above; sxh prints none of them.

sxh: internal/cli/purge.go, internal/cli/purge_notes.go (its own `.sxh/`
settings files, "`sxh purge <path>`", no backups line, "Purging deletes
data only on this computer."); test TestPurgeWorktreeAndMemoryNotes.
