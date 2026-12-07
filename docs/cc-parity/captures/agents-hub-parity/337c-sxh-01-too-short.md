# sxh (branch worktree-agent-hubjobs): A task of fewer than four characters is refused: the footer row reads `Too short. Describe the task` and the text stays
```
sxh agents · sxh v0.1.23 · sxh-daemon v0.1.23
new: default model · default effort · /tmp/hp/ws · shared workspace
6 completed · live

  Completed
  ∙ nosuchcommand_zz  exit 127 — /bin/bash: line 1: nosuchcommand_zz: command not found                               0s
  ∙ read -p 'name?…   stopped                                                                                         4s
  ∙ read y; echo…     stopped                                                                                         6s
  ∙ echo v1; echo…    v2                                                                                              0s
  ∙ read x; echo…     stopped                                                                                         5s
  ∙ for i in…         tick 8                                                                                         16s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ abc
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  Too short. Describe the task
```
