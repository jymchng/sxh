# sxh (branch worktree-agent-hubalign): After the arm ended: the stopped row is under Completed, still selected
```
sxh agents · sxh v0.1.18 · sxh-daemon v0.1.18
new: default model · default effort · /tmp/hp/ws · shared workspace
1 awaiting input · 8 completed · live

  Needs input
  ✻ run the shell command "sleep 101" once,…  waiting for approval: execute_shell            approval ×1  4.3k tok   28s

  Completed
❯ ∙ run the shell command "sleep 100" once,…  idle                                                        8.9k tok   28s
  ∙ ! for i in $(seq 1 600); do echo w2 $i;…  idle                                                                    2m
  ∙ ! for i in $(seq 1 600); do echo w1 $i;…  idle                                                                    2m
  ∙ ! echo d4                                 idle                                                                    0s
  ∙ ! for i in $(seq 1 600); do echo w1 $i;…  idle                                                                    0s
  ∙ ! echo d1                                 idle                                                                    8s
  ∙ ! echo d2                                 idle                                                                    6s
  ∙ ws-1207-0426                              idle                                                                    0s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```
