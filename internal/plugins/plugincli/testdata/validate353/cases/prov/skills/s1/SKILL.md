---
name: s1
description: does s1
hooks:
  PreToolUse:
    - matcher: Bash
      hooks:
        - type: command
          command: echo sk
---
Run !`git status` and see https://docs.example.com/a
