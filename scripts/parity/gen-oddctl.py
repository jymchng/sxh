#!/usr/bin/env python3
"""Control and hidden characters in tool input (OWN-139): which of them
are refused before the call runs, and with which text.

    gen-oddctl.py <folder>     # writes oddctl.json there
"""
import json, os, sys

W = "{{ws}}"
steps = []
def add(tool, **i): steps.append({"content": [{"type": "tool_use", "name": tool, "input": i}]})
for c in list(range(0, 0x20)) + [0x7f, 0x80, 0x85, 0x9b, 0x9f, 0xa0, 0xad, 0x200b, 0x200e, 0x202e, 0x2028, 0x2066, 0xfeff, 0xe0041]:
    add("Bash", command="echo 'a" + chr(c) + "b' | od -c | head -1", description=f"c{c:x}")
for t in ("echo a\r\necho b\r\n", "echo a\recho b", "echo 'x\ty'"):
    add("Bash", command=t)
add("Bash", command="echo d", description="a\x1b[31mb")
add("Write", file_path=W + "/a\x1bb.txt", content="x")
add("Write", file_path=W + "/c.txt", content="x\x1b[31my\x07")
add("Read", file_path=W + "/n\x07.txt")
add("Edit", file_path=W + "/notes.txt", old_string="alpha", new_string="al\x1bpha")
add("Glob", pattern="*\x07*")
add("Grep", pattern="al\x07")
add("WebFetch", url="http://127.0.0.1:9/\x1bx", prompt="p")
add("WebFetch", url="http://127.0.0.1:9/x", prompt="p\x1b")
add("Skill", skill="no\x07ne")
add("Agent", description="d\x07", prompt="p", subagent_type="nope\x07")
rules = [{"name": f"s{n:02d}", "match": {"prompt": "parity oddctl", "step": n, "tools": True}, "reply": r} for n, r in enumerate(steps)]
rules.append({"name": "end", "match": {"prompt": "parity oddctl", "step": len(steps), "tools": True}, "reply": {"content": [{"type": "text", "text": "ok."}]}})
json.dump({"name": "oddctl", "description": __doc__.split("\n")[0], "prompt": "parity oddctl: go", "modes": ["stream-json"], "ci": False,
           "args": ["--allowedTools", "Bash,Read,Edit,Write,Grep,Glob,WebFetch,Agent,Skill"], "timeout": 240,
           "script": {"rules": rules}, "files": {"notes.txt": "alpha\n"}},
          open(os.path.join(sys.argv[1], "oddctl.json"), "w"), indent=1)
