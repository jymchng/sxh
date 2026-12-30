#!/usr/bin/env python3
"""Generates tests/parity/scenarios/oddprog.json: what task_progress says
an agent's call does, tool by tool (docs/cc-parity/knowledge/
06-agents-and-background.md, "task_progress.description, tool by tool").

Usage: python3 scripts/parity/gen-oddprog.py tests/parity/scenarios
"""
import json, sys

out = sys.argv[1]
W = "{{ws}}"
N = "parity oddprog"
MCP = '''import sys, json
for line in sys.stdin:
    m = json.loads(line)
    if "id" not in m:
        continue
    if m["method"] == "initialize":
        r = {"protocolVersion": m["params"]["protocolVersion"], "capabilities": {"tools": {}}, "serverInfo": {"name": "p", "version": "1"}}
    elif m["method"] == "tools/list":
        r = {"tools": [{"name": "ping", "description": "Ping", "inputSchema": {"type": "object", "properties": {}}},
                       {"name": "get_file_info", "title": "File info", "description": "Info", "inputSchema": {"type": "object", "properties": {}}}]}
    elif m["method"] == "tools/call":
        r = {"content": [{"type": "text", "text": "pong"}]}
    else:
        r = {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": m["id"], "result": r}) + "\\n")
    sys.stdout.flush()
'''
NB = json.dumps({"cells": [{"cell_type": "code", "id": "c1", "metadata": {}, "source": ["print(1)"], "outputs": [], "execution_count": None}],
                 "metadata": {}, "nbformat": 4, "nbformat_minor": 5})

# One call per tool whose activity is not in oddagent, and the files of
# oddagent's tools by other paths: outside the working folder (a file
# that is not there: nothing is read or written), in a folder two deep.
CHILD = [
    ("Read", {"file_path": W + "/sub/../sub/inner.txt"}),
    ("Read", {"file_path": "/tmp/parity-oddprog-none/x.txt"}),
    ("Edit", {"file_path": W + "/sub/../none.txt", "old_string": "a", "new_string": "b"}),
    ("Write", {"file_path": W + "/sub/deep/new.txt", "content": "x\n"}),
    ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "print(2)", "cell_id": "c1"}),
    ("NotebookEdit", {"notebook_path": W + "/sub/nb2.ipynb", "new_source": "print(2)", "cell_id": "c1"}),
    ("Glob", {"pattern": "*.txt", "path": W + "/sub"}),
    ("Grep", {"pattern": "x", "path": W + "/sub", "glob": "*.txt"}),
    ("Grep", {"pattern": "x", "path": "/tmp/parity-oddprog-none"}),
    ("WebSearch", {"query": "parity words"}),
    ("Skill", {"skill": "hello"}),
    ("Skill", {"skill": "nope", "args": "a b"}),
    ("mcp__p__ping", {}),
    ("mcp__p__get_file_info", {}),
    ("ToolSearch", {"query": "select:WebFetch"}),
    ("ToolSearch", {"query": "fetch pages"}),
    ("Agent", {"description": "Nested", "prompt": "oddprognest: go", "subagent_type": "nope"}),
    ("TaskCreate", {"subject": "S", "description": "D"}),
    ("TaskOutput", {"task_id": "nope"}),
    ("TaskStop", {"task_id": "nope"}),
    ("SendMessage", {"to": "nobody", "message": "hi"}),
    ("Frobnicate", {"x": 1}),
    ("Bash", {"command": "echo one\necho two"}),
    ("Bash", {"command": "echo " + "long " * 30}),
    ("Bash", {"command": "echo d", "description": "D " + "word " * 30}),
    ("Read", {"file_path": W + "/" + "long" * 30 + ".txt"}),
    ("Grep", {"pattern": "p" * 120}),
    ("WebFetch", {"url": "https://example.com/" + "a" * 120, "prompt": "t"}),
    ("LSP", {"operation": "hover", "filePath": W + "/notes.txt", "line": 1, "character": 1}),
    ("TodoWrite", {"todos": [{"content": "One", "status": "in_progress", "activeForm": "Doing one"}]}),
    # Far from any run: one due within the run sends its prompt (ci, once).
    ("CronCreate", {"cron": "17 3 14 6 *", "prompt": "p", "recurring": False}),
    # Where a value is cut, and what is kept of its white space.
    ("Bash", {"command": "  echo  two   spaces  "}),
    ("Bash", {"command": "x" * 50}),
    ("Bash", {"command": "y" * 51}),
    ("Bash", {"command": "echo " + "\u00e9" * 60}),
    ("Bash", {"command": "echo hi", "description": ""}),
    ("Bash", {}),
    ("Read", {}),
    ("Grep", {}),
    ("Glob", {"pattern": "g" * 80}),
    ("WebSearch", {"query": "q" * 80}),
    ("Monitor", {"command": "echo m", "timeout_ms": 1000, "persistent": False}),
    ("Agent", {"description": "N" * 80, "prompt": "oddprognest: go", "subagent_type": "nope"}),
    ("NotebookEdit", {"notebook_path": W + "/sub/../out.ipynb", "new_source": "x", "cell_id": "c1"}),
    ("AskUserQuestion", {"questions": [{"question": "Q?", "header": "H", "options": [{"label": "a", "description": "A"}, {"label": "b", "description": "B"}], "multiSelect": False}]}),
    # Its lines come when the command ends: the last call, and a command
    # that outlasts the agent's answer.
    ("Monitor", {"command": "sleep 3; echo m", "description": "M" + " m" * 40, "timeout_ms": 20000, "persistent": False}),
]


def seq(tag, calls, final):
    rules = []
    for i, (tool, inp) in enumerate(calls):
        rules.append({"name": "%s%02d" % (tag, i), "match": {"prompt": tag, "step": i, "tools": True},
                      "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}]}})
    rules.append({"name": tag + "-final", "match": {"prompt": tag, "step": len(calls), "tools": True},
                  "reply": {"content": [{"type": "text", "text": final}]}})
    return rules


rules = [{"name": "notice", "match": {"last": "<task-notification>", "tools": True},
          "reply": {"content": [{"type": "text", "text": "Lead saw it."}]}}]
rules += seq("oddprognest", [], "Nested report.")
rules += seq("oddprogchild", CHILD, "Child report.")
rules += seq(N + " fg", [("Agent", {"description": "Do it", "prompt": "oddprogchild: do the list", "subagent_type": "general-purpose",
                                    "run_in_background": False})], "Agent done.")
s = {
    "name": "oddprog",
    "description": "task_progress.description of an agent's call, tool by tool: files outside the working folder and deep in it, the tools without a text of their own, long values.",
    "prompt": N + " fg: go",
    "modes": ["stream-json"],
    "ci": True,
    "args": ["--permission-mode", "acceptEdits", "--mcp-config", "p.json",
             "--allowedTools", "Bash,mcp__p,Skill,NotebookEdit"],
    "timeout": 180,
    "files": {"notes.txt": "alpha\n", "sub/inner.txt": "x\n", "nb.ipynb": NB, "sub/nb2.ipynb": NB, "p.py": MCP,
              "p.json": json.dumps({"mcpServers": {"p": {"command": "python3", "args": ["p.py"]}}}),
              ".claude/skills/hello/SKILL.md": "---\nname: hello\ndescription: Says hello\n---\nSay hello.\n"},
    "script": {"rules": rules},
}
with open("%s/oddprog.json" % out, "w") as f:
    json.dump(s, f, indent=2)
    f.write("\n")
