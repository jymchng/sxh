# sxh (branch worktree-agent-hubshell): After the 2 s: the stopped job is under Completed, dim `∙`, activity `stopped`
```
sxh agents · sxh v0.1.22 · sxh-daemon v0.1.22
new: default model · default effort · /tmp/hp/ws · shared workspace
4 completed · live

  Completed
❯ ∙ ! sleep 300                               stopped                                                                33s
  ∙ ! for i in $(seq 1 40); do echo w1 $i; …  w1 40                                                                  42s
  ∙ ! echo bad; exit 3                        exit 3 — bad                                                            0s
  ∙ ! echo a1                                 a1                                                                      0s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```
