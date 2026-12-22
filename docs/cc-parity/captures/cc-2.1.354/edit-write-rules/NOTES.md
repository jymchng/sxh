# Edit, Write and NotebookEdit rules (OWN-112, 2026-12-22)

Made as in [../sandbox-allow-deny](../sandbox-allow-deny/NOTES.md), with
`--permission-prompt-tool stdio` and every question answered with a denial.
One file for each rule: `a` allow, `d` deny, `k` ask; `E` Edit, `W` Write,
`N` NotebookEdit, `M` MultiEdit; `p` with the path `sub/**`, `s` `(*)`,
`ss` `(**)`, `o` a folder outside.

- An allow rule without a path is for that tool alone. `Edit(path)` allows
  Edit, Write and NotebookEdit, and the redirection of a read-only command.
  `Write(path)`, `NotebookEdit(path)` and MultiEdit allow nothing.
- A deny or ask rule without a path is for that tool alone too; `Edit(path)`
  denies every tool and the shell's writes.
