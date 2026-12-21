# Removing a worktree with something mounted inside (D352-17)

Changelog 2.1.352: "Fixed removing a worktree deleting the files of a disk
or folder mounted inside it (Linux and WSL)".

## How it was made

Offline, with the parity runner (`tests/parity`, scripted Messages API
stand-in, fresh home, no log-in) and `scenario.json`, once per version
(2.1.351, 2.1.352, 2.1.353), `-p --output-format stream-json
--dangerously-skip-permissions`:

1. an earlier `-p` run in the same folder makes the repository
   (`git init`, one empty commit): a session only sees a repository that
   exists when it starts;
2. `EnterWorktree {name: "wt"}`;
3. `Bash`: `mkdir m && ntfs-3g <8 MB NTFS image file> "$PWD/m"`, then
   writes `m/inside.txt` (on the mounted image) and `plain.txt`. The
   mount is a FUSE mount an ordinary user can make (`ntfs-3g` is setuid
   here; the image was made with `mkntfs -F`); it is undone by stopping
   the `ntfs-3g` process;
4. `ExitWorktree {action: "remove", discard_changes: true}`;
5. `Bash`: lists the worktree folder, `git worktree list`, `git branch -a`.

`tool-results-<version>.txt` are the tool results as the next request
carried them (the user name in `ls -la` output is replaced by
`user00001`). After each run the mounted folder was listed from outside.

## What they show

| | 2.1.351 | 2.1.352, 2.1.353 |
|---|---|---|
| ExitWorktree's result | `Exited worktree but could not remove it. It is kept at “<worktree>”. Session is now back in “<folder>”.` | the same text |
| `git worktree list` | the worktree is gone (unregistered) | still listed |
| branch `worktree-wt` | kept | kept |
| `m/inside.txt` on the mounted image | deleted | kept |
| `plain.txt` in the worktree | deleted | kept |

The reason is not in the tool result. The 2.1.352 bundle adds the string
`something is mounted in the worktree` beside 2.1.351's
`files kept appearing in the worktree while it was being deleted` (both
are reasons of the worktree deletion; bytecode, the caller was not read).
