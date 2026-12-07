# sxh (branch worktree-agent-hubjobs): A running job that stopped at a prompt (`read -p`: an unfinished line, 2 s of quiet) is under `Needs input`: steady `✻` in warning, the prompt as activity
```
sxh agents · sxh v0.1.23 · sxh-daemon v0.1.23
new: default model · default effort · /tmp/hp/ws · shared workspace
1 awaiting input · 4 completed · live

  Needs input
❯ ✻ read -p 'name?…  name?                                                                                            3s

  Completed
  ∙ read y; echo…    stopped                                                                                          6s
  ∙ echo v1; echo…   v2                                                                                               0s
  ∙ read x; echo…    stopped                                                                                          5s
  ∙ for i in…        tick 8                                                                                          16s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```
