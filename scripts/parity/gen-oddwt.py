#!/usr/bin/env python3
"""Generates tests/parity/scenarios/oddwt.json: what an agent isolated in
a worktree, and a session that entered one, may write
(docs/cc-parity/knowledge/03-tools.md, "The write limit of a worktree").

Usage: python3 scripts/parity/gen-oddwt.py tests/parity/scenarios
"""
import json, sys

out = sys.argv[1]
N = "parity oddwt"
W = "{{ws}}"


def seq(tag, calls, final):
    rules = []
    for i, (tool, inp) in enumerate(calls):
        rules.append({"name": "%s%02d" % (tag, i), "match": {"prompt": tag + ":", "step": i, "tools": True},
                      "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}]}})
    rules.append({"name": tag + "-final", "match": {"prompt": tag + ":", "step": len(calls), "tools": True},
                  "reply": {"content": [{"type": "text", "text": final}]}})
    return rules


# A link to it, made inside; the shared checkout (a file that is there, one that is not, by a link
# and by ..), another worktree, a link that cannot be resolved; then what
# stays allowed: its own files, a file outside the repository's folders,
# the shell.
def writes(name):
    return [
        ("Bash", {"command": "ln -s \"$(dirname \"$(git rev-parse --git-common-dir)\")\" link && pwd | grep -c worktrees/"}),
        ("Write", {"file_path": W + "/shared.txt", "content": "x\n"}),
        ("Edit", {"file_path": W + "/none.txt", "old_string": "a", "new_string": "b"}),
        ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "print(2)", "cell_id": "c1"}),
        ("Write", {"file_path": "link/new.txt", "content": "x\n"}),
        ("Write", {"file_path": W + "/sub/../dots.txt", "content": "x\n"}),
        ("Write", {"file_path": W + "/wt2/new.txt", "content": "x\n"}),
        ("Write", {"file_path": W + "/dots/new.txt", "content": "x\n"}),
        ("Write", {"file_path": "own.txt", "content": "x\n"}),
        # The path comes late: task_progress cuts the command, and the
        # folder's length differs from run to run.
        ("Bash", {"command": "ls own.txt && echo the shell may write in the shared checkout && echo shell > " + W + "/by-shell-" + name + "; ls " + W}),
        # The git limit: refused outside the worktree and, to the agent,
        # update-ref on a branch.
        ("Bash", {"command": "echo leaving the worktree by a path of the shared checkout; git -C " + W + " status --short"}),
        ("Bash", {"command": "echo a folder kept in a variable, which is another worktree; D=" + W + "/wt2; cd $D && git log --oneline"}),
        ("Bash", {"command": "echo the repository named in the environment of the command; GIT_DIR=" + W + "/.git git status --short", "run_in_background": True}),
        ("Bash", {"command": "git update-ref refs/heads/moved-" + name + " HEAD && git branch --list 'moved*'"}),
        # The agent reaches its session's folder, a session in its
        # worktree does not.
        ("Read", {"file_path": W + "/shared.txt"}),
        ("Bash", {"command": "echo by link > link/by-link-" + name}),
    ]


rules = seq("oddwtsetup", [("Bash", {"command":
    "export GIT_AUTHOR_DATE=2026-01-01T00:00:00Z GIT_COMMITTER_DATE=2026-01-01T00:00:00Z && git init -q -b main . && ln -s sub/../sub dots && git add -A && "
    "git -c user.name=t -c user.email=t@example.com commit -qm one && git worktree add -q -b wt2 wt2"})], "Set up.")
rules += seq("oddwtkid", writes("kid") + [("EnterWorktree", {"path": W + "/wt2"})], "Kid report.")
rules += seq(N + " agent", [("Agent", {"description": "Isolated", "prompt": "oddwtkid: go", "subagent_type": "general-purpose",
                                       "isolation": "worktree", "run_in_background": False})], "Agent done.")
rules += seq(N + " session", [("EnterWorktree", {"path": W + "/nowhere"}), ("EnterWorktree", {"name": "mine"})] + writes("session") +
             [("ExitWorktree", {"action": "keep"}), ("Write", {"file_path": W + "/after.txt", "content": "x\n"})], "Session done.")

NB = json.dumps({"cells": [{"cell_type": "code", "id": "c1", "metadata": {}, "source": ["print(1)"], "outputs": [], "execution_count": None}],
                 "metadata": {}, "nbformat": 4, "nbformat_minor": 5})
s = {
    "name": "oddwt",
    "description": "The write limit of an agent isolated in a worktree and of a session that entered one: the shared checkout and another worktree are refused, by a link and by .. too; its own files and the shell are not.",
    "prompt": N + " agent: go", "modes": ["stream-json"], "args": ["--allowedTools", "Bash,Write,Edit,NotebookEdit,Agent"],
    "timeout": 170, "files": {"shared.txt": "shared\n", "nb.ipynb": NB, "sub/inner.txt": "inner\n"},
    "before": [{"prompt": "oddwtsetup: go", "args": ["--allowedTools", "Bash"]}],
    "script": {"rules": rules},
    "variants": [{"name": t, "prompt": "%s %s: go" % (N, t), "modes": ["stream-json"], "ci": True} for t in ("agent", "session")],
}
with open("%s/oddwt.json" % out, "w") as f:
    json.dump(s, f, indent=2)
    f.write("\n")
