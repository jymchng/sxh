#!/usr/bin/env python3
"""Generates tests/parity/scenarios/oddagent.json: what print mode and an SDK
run write of a background agent while it works (docs/cc-parity/knowledge/
06-agents-and-background.md, "An agent's lines in stream-json as it
works"; 15-headless-and-sdk.md, "a background agent after the turn's
result").

Usage: python3 scripts/parity/gen-oddagent.py tests/parity/scenarios
"""
import json, sys

out = sys.argv[1]
W = "{{ws}}"
N = "parity oddagent"


def seq(tag, calls, final, **reply):
    rules = []
    for i, (tool, inp, extra) in enumerate(calls):
        r = {"content": [{"type": "tool_use", "name": tool, "input": inp}]}
        r.update(reply)
        r.update(extra)
        rules.append({"name": "%s%02d" % (tag, i), "match": {"prompt": tag, "step": i, "tools": True}, "reply": r})
    r = {"content": [{"type": "text", "text": final}]}
    r.update(reply)
    rules.append({"name": tag + "-final", "match": {"prompt": tag, "step": len(calls), "tools": True}, "reply": r})
    return rules


# The child's calls: one of each tool whose activity task_progress names,
# a command with and without a description, and two responses with a
# usage of their own.
CHILD = [
    ("Read", {"file_path": W + "/notes.txt"}, {}),
    ("Glob", {"pattern": "*.txt"}, {}),
    ("Grep", {"pattern": "alpha"}, {"input_tokens": 200, "output_tokens": 50}),
    ("Bash", {"command": "ls sub", "description": "List the sub folder"}, {}),
    ("Bash", {"command": "echo hi"}, {}),
    ("Write", {"file_path": W + "/w.txt", "content": "x\n"}, {}),
    ("Edit", {"file_path": W + "/notes.txt", "old_string": "alpha", "new_string": "beta"}, {"input_tokens": 300}),
    ("TodoWrite", {"todos": [{"content": "One", "status": "pending", "activeForm": "Doing one"}]}, {}),
    # A file in a folder: the activity names it by its base name or its path.
    ("Read", {"file_path": W + "/sub/inner.txt"}, {}),
]


def agent(prompt, **k):
    inp = {"description": "Do it", "prompt": prompt, "subagent_type": "general-purpose"}
    inp.update(k)
    return ("Agent", inp, {})


rules = [{"name": "notice", "match": {"last": "<task-notification>", "tools": True},
          "reply": {"content": [{"type": "text", "text": "Lead saw the agent finish."}]}}]
# Both programs write an agent's lines as they happen, so with answers
# that come at once their place among the lead's lines would be a race.
# The child's first answer is held 2.5 s: the lead's turn ends first, on
# a slow machine too. The slow child's is held 4 s, time for the host's
# second message and its whole turn, and its other answers 400 ms.
kid = seq("oddagentchild", CHILD, "Child report.")
kid[0]["reply"]["delay_ms"] = 2500
slow = seq("oddagentslow", CHILD[:3], "Slow report.", delay_ms=400)
slow[0]["reply"]["delay_ms"] = 4000
rules += kid + slow
rules += seq(N + " bg", [agent("oddagentchild: do the list")], "Started.")
rules += seq(N + " fg", [agent("oddagentchild: do the list", run_in_background=False)], "Agent done.")
rules += seq(N + " slow", [agent("oddagentslow: do the list")], "Started the slow one.")
# A command in the background that outlasts the turn.
rules += seq(N + " shell", [("Bash", {"command": "sleep 4; echo late", "run_in_background": True}, {})], "Shell started.")
rules.insert(1, {"name": "second", "match": {"last": N + " second", "tools": True},
                 "reply": {"content": [{"type": "text", "text": "Second answer."}]}})

INIT = [{"send": {"type": "control_request", "request_id": "init", "request": {"subtype": "initialize"}}},
        {"wait": '"request_id":"init"'}]


def user(text, n):
    return {"send": {"type": "user", "message": {"role": "user", "content": text}, "parent_tool_use_id": None,
                     "session_id": "", "uuid": "11111111-1111-4111-8111-11111111111%d" % n}}


RESULT = {"wait": '"type":"result"', "timeout": 120}
ARGS = ["--permission-mode", "acceptEdits", "--allowedTools", "Bash"]
variants = [
    {"name": "bg", "prompt": N + " bg: go", "modes": ["stream-json"]},
    {"name": "fg", "prompt": N + " fg: go", "modes": ["stream-json"]},
    # The host leaves its input open: the agent's lines, its notification
    # and the turn that answers it follow the first result.
    {"name": "sdk", "prompt": N + " bg: go", "modes": ["sdk"],
     "sdk": INIT + [user(N + " bg: go", 1), RESULT, {"wait": "Lead saw the agent finish", "timeout": 60},
                    {"wait": '"type":"result".*"type":"result"', "timeout": 60}, {"sleep": 300}, {"close": True}]},
    # A second message while the agent works.
    {"name": "sdk-second", "prompt": N + " slow: go", "modes": ["sdk"],
     "sdk": INIT + [user(N + " slow: go", 1), RESULT, {"wait": '"state":"completed"', "timeout": 30},
                    user(N + " second: go", 2),
                    {"wait": "Lead saw the agent finish", "timeout": 90},
                    {"wait": '"type":"result".*"type":"result".*"type":"result"', "timeout": 60}, {"sleep": 300}, {"close": True}]},
    # The host closes its input while the agent works.
    {"name": "sdk-close", "prompt": N + " slow: go", "modes": ["sdk"],
     "sdk": INIT + [user(N + " slow: go", 1), RESULT, {"close": True}]},
    # The same with a background command in place of the agent.
    {"name": "sdk-shell", "prompt": N + " shell: go", "modes": ["sdk"],
     "sdk": INIT + [user(N + " shell: go", 1), RESULT, {"wait": "Lead saw the agent finish", "timeout": 30},
                    {"wait": '"type":"result".*"type":"result"', "timeout": 30}, {"sleep": 300}, {"close": True}]},
    {"name": "sdk-shell-close", "prompt": N + " shell: go", "modes": ["sdk"],
     "sdk": INIT + [user(N + " shell: go", 1), RESULT, {"close": True}]},
]
s = {
    "name": "oddagent",
    "description": "A background agent's lines while it works: in print mode, beside a foreground agent, and in an SDK run after the turn's result (the notification turn, a second message, the input closed meanwhile), and the same SDK runs with a background command.",
    "prompt": N + " bg: go",
    "modes": ["stream-json"],
    "args": ARGS,
    "timeout": 120,
    "files": {"notes.txt": "alpha\n", "sub/inner.txt": "x\n"},
    "script": {"rules": rules},
    "variants": variants,
}
with open("%s/oddagent.json" % out, "w") as f:
    json.dump(s, f, indent=2)
    f.write("\n")
