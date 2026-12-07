# sxh (branch worktree-agent-hubjobs): A dispatched task is labelled with the first three words of its prompt and `…`; while its turn reports nothing the activity is the prompt
```
sxh agents · sxh v0.1.23 · sxh-daemon v0.1.23
new: default model · default effort · /tmp/hp/ws · shared workspace
1 working · 6 completed · live

  Working
❯ ✶ reply with the…   reply with the single word pong and nothing else                                                1s

  Completed
  ∙ nosuchcommand_zz  exit 127 — /bin/bash: line 1: nosuchcommand_zz: command not found                               0s
  ∙ read -p 'name?…   stopped                                                                                         4s
  ∙ read y; echo…     stopped                                                                                         6s
  ∙ echo v1; echo…    v2                                                                                              0s
  ∙ read x; echo…     stopped                                                                                         5s
  ∙ for i in…         tick 8                                                                                         16s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```

Once the turn has answered, sxh-daemon names the session with the model and the title is typed over the label:
```
sxh agents · sxh v0.1.23 · sxh-daemon v0.1.23
new: default model · default effort · /tmp/hp/ws · shared workspace
7 completed · live

  Completed
❯ ✻ pong response     pong                                                                                8.9k tok    6s
  ∙ nosuchcommand_zz  exit 127 — /bin/bash: line 1: nosuchcommand_zz: command not found                               0s
  ∙ read -p 'name?…   stopped                                                                                         4s
  ∙ read y; echo…     stopped                                                                                         6s
  ∙ echo v1; echo…    v2                                                                                              0s
  ∙ read x; echo…     stopped                                                                                         5s
  ∙ for i in…         tick 8                                                                                         16s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```
