#!/usr/bin/env python3
# Generates tests/parity/scenarios/autocompact.json (OWN-122): automatic compaction in the
# middle of a print run, with the stub reporting a chosen usage for each response.
#   kept:    the estimate crosses the threshold after a Read: the rounds before it are
#            summarized, the last one kept (status, compact_boundary and summary lines).
#   failed:  every summary request is answered by a tool call (no text): the failure is told
#            (too_few_groups, then "summarization produced empty response" twice), the requests
#            are sent all the same, and after three failures no attempt is made.
#   blocked: the same failure with the context at the blocking limit: the turn ends
#            "Prompt is too long · automatic compaction failed: ...".
#   whole:   one round at the blocking limit: everything is summarized.
#   raised:  claude-opus-5-6 with no configured window: 300000 then 400000 tokens are
#            followed by no compaction (the window is raised for load).
#   failed-tui, raised-tui: the rows of the terminal for a compaction given up and for a
#            raised window.
#   python3 scripts/parity/gen-autocompact.py tests/parity/scenarios
import json, sys

W = "{{ws}}"
SUMMARY = {"name": "summary", "match": {"last": "TEXT ONLY"},
           "reply": {"content": [{"type": "text", "text": "<analysis>Short.</analysis>\n<summary>Parity summary of the conversation.</summary>"}]}}

def script(name, calls, summary):
    rules = [SUMMARY] if summary else []
    for i, (tool, inp, usage) in enumerate(calls):
        rules.append({"name": "s%02d-%s" % (i, tool), "match": {"prompt": "parity autocompact " + name, "step": i, "tools": True},
                      "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}], "input_tokens": usage}})
    rules.append({"name": "final", "match": {"prompt": "parity autocompact " + name, "tools": True},
                  "reply": {"content": [{"type": "text", "text": "Done."}]}})
    return {"rules": rules}

def bash(cmd, usage): return ("Bash", {"command": cmd}, usage)
def read(path, usage): return ("Read", {"file_path": W + "/" + path}, usage)

SONNET = ["--allowedTools", "Bash,Read", "--model", "claude-sonnet-4-6"]
OPUS = ["--allowedTools", "Bash,Read", "--model", "claude-opus-5-6"]
V = [
    ("kept", SONNET, [bash("seq 1 8000 > f.txt", 100), read("f.txt", 140000), bash("echo b", 100)], True),
    ("failed", SONNET, [bash("echo %s" % c, 168000) for c in "abcdef"], False),
    ("blocked", SONNET, [bash("seq 1 8000 > f.txt", 100), read("f.txt", 158000), bash("echo b", 100)], False),
    ("whole", SONNET, [bash("echo a", 190000), bash("echo b", 100)], True),
    # 299991: the raised window is then in the middle of what is written as 632.3k.
    ("raised", OPUS, [bash("echo a", 299991), bash("echo b", 400000), bash("echo c", 400000)], True),
]
scenario = {
    "name": "autocompact",
    "description": "Automatic compaction in the middle of a print run, by the usage the stub reports: a compaction that keeps the last round, one that fails, one that fails at the blocking limit, one of the whole conversation, and a window raised for load.",
    "prompt": "parity autocompact: go", "modes": ["stream-json"], "timeout": 240, "ci": True,
    "script": {"rules": []},
    "variants": [{"name": n, "prompt": "parity autocompact %s: go" % n, "args": a, "script": script(n, c, s)} for n, a, c, s in V],
}
# The raised window is twice the load plus 33000, and Claude Code's attribution reminder,
# which sxh does not send (owner decision), is 193 tokens of conversation: without it both say 632.3k.
NOATTR = {"attribution": {"commit": "", "pr": ""}}
[v for v in scenario["variants"] if v["name"] == "raised"][0]["settings"] = NOATTR
# The terminal (OWN-122, round 4): one row when compaction is given up at the third failure
# ("Could not compact · summarization produced empty response"), and one for the raised
# window, both after the group of calls ("Ran 5 shell commands"). 300005: the raised window is
# then in the middle of what the terminal writes as 631.7k.
TUI = [{"preset": "start"}, {"preset": "ask"}, {"wait": "Done\\.", "timeout": 120}, {"settle": 2500}, {"since": 12}, {"capture": "done"}]
for n, a, c, s, extra in [
    ("failed-tui", SONNET, [bash("echo %s" % x, 168000) for x in "abcd"] + [bash("echo e", 100)], False, {"settings": NOATTR}),
    ("raised-tui", OPUS, [bash("echo a", 300005), bash("echo b", 400000), bash("echo c", 100)], True, {"settings": NOATTR}),
]:
    scenario["variants"].append(dict({"name": n, "prompt": "parity autocompact %s: go" % n, "args": a, "modes": ["tui"], "tui": TUI,
                                     "script": script(n, c, s)}, **extra))
json.dump(scenario, open(sys.argv[1] + "/autocompact.json", "w"), indent=1)
open(sys.argv[1] + "/autocompact.json", "a").write("\n")
