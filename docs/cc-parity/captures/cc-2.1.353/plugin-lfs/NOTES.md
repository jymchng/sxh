# Plugins from repositories that use Git LFS (D353-47)

How made: Claude Code 2.1.353, offline and never signed in (as in
../plugin-validate/NOTES.md). A marketplace in a folder
(`claude plugin marketplace add ./mk`) lists three plugins by
`{"source":"url","url":"file:///var/tmp/cc353/c2/lfs/<repo>"}`; the
repositories were made with `git init` and one commit. The pointer file is
`version https://git-lfs.github.com/spec/v1`, an `oid sha256:` line and a
`size` line. git-lfs is not installed on the machine. Date: 2026-12-21.

The note is added when a fetched file is an LFS pointer, with or without
`.gitattributes`; a `.gitattributes` alone adds nothing. Bundle strings
(2.1.353): `filter.lfs.smudge=`, `filter.lfs.process=`,
`filter.lfs.required=false` in the list of git settings of plugin and
marketplace git commands, and
`" came with Git LFS pointers in place of some files. If it doesn't work, ask its author to move them out of Git LFS`.
