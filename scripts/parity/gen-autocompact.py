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
# Several prompts (OWN-122, round 5). Failed compactions are counted for each turn: a turn
# gives up at its third, and the next prompt tries again. Before a turn's first and second
# model call the first summary request reads the whole conversation, the kept round included,
# and the request without that round follows when it brings nothing. A compaction within three
# calls of the last one summarizes everything and keeps nothing.
#   turns:      an input stream of three prompts whose summaries all fail: one request in the
#               first turn, two and two and one in the second, which gives up, two in the third.
#   turns-tui:  the same in the terminal: the "Could not compact" row is in the second turn.
#   refill:     an input stream of two prompts whose summaries succeed: the request before the
#               second turn's second call keeps that turn's round; the next one, one call
#               later, keeps nothing and the answer follows the summary with the refill notice.
#   refused:    an input stream whose second prompt is refused as too long: everything before
#               it is summarized, the starting prompt replaced by "[earlier conversation
#               truncated for compaction retry]", and the prompt alone kept.
EMPTY = {"name": "summary", "match": {"last": "TEXT ONLY"}, "reply": {"content": [{"type": "text", "text": ""}]}}
H = 168000
def by_step(name, replies):
    rules = [EMPTY]
    for i, (cmd, text, usage) in enumerate(replies):
        c = [{"type": "tool_use", "name": "Bash", "input": {"command": cmd}}] if cmd else [{"type": "text", "text": text}]
        rules.append({"name": "s%02d" % i, "match": {"prompt": "parity autocompact " + name, "step": i, "tools": True}, "reply": {"content": c, "input_tokens": usage}})
    return {"rules": rules}
def by_last(pairs):
    rules = [SUMMARY]
    for i, (last, cmd, text, usage) in enumerate(pairs):
        c = [{"type": "tool_use", "name": "Bash", "input": {"command": cmd}}] if cmd else [{"type": "text", "text": text}]
        rules.append({"name": "l%02d" % i, "match": {"last": last, "tools": True}, "reply": {"content": c, "input_tokens": usage}})
    return {"rules": rules}
def stream(prompts):
    st = [{"send": {"type": "control_request", "request_id": "init", "request": {"subtype": "initialize"}}}, {"wait": "\"request_id\":\"init\""}]
    for i, (p, w) in enumerate(prompts):
        st += [{"send": {"type": "user", "message": {"role": "user", "content": p}, "parent_tool_use_id": None, "session_id": "", "uuid": "11111111-2222-4333-8444-55555555555%d" % i}},
               {"wait": "\"result\":\"%s" % w, "timeout": 60}, {"wait": "\"state\":\"completed\"", "timeout": 10}]
    return st + [{"close": True}]
TURNS = [("echo a", "", 100), ("echo b", "", H), ("", "Done one.", H), ("echo c", "", H), ("echo d", "", H), ("echo e", "", H), ("echo f", "", H),
         ("", "Done two.", H), ("", "Done three.", H)]
THREE = lambda n: [("parity autocompact %s: go" % n, "Done one"), ("say two", "Done two"), ("say three", "Done three")]
scenario["variants"].append({"name": "turns", "prompt": "parity autocompact turns: go", "args": SONNET, "modes": ["sdk"], "settings": NOATTR,
                             "sdk": stream(THREE("turns")), "script": by_step("turns", TURNS)})
steps = [{"preset": "start"}, {"preset": "ask"}, {"wait": "Done one\\.", "timeout": 120}, {"settle": 1200}]
for word in ("two", "three"):
    steps += [{"type": "say " + word}, {"key": "Enter"}, {"wait": "Done %s\\." % word, "timeout": 120}, {"settle": 1200}]
steps += [{"settle": 2500}, {"since": 12}, {"capture": "done"}]
scenario["variants"].append({"name": "turns-tui", "prompt": "parity autocompact turns-tui: go", "args": SONNET, "modes": ["tui"], "settings": NOATTR,
                             "tui": steps, "script": by_step("turns-tui", TURNS)})
REFILL = [("QQC1\n", "", "Done two.", 100), ("QQB1\n", "echo QQC1", "", H), ("QQA1\n", "echo QQB1", "", H), ("say two", "echo QQA1", "", H),
          ("parity autocompact refill: go", "", "Done one.", 100)]
scenario["variants"].append({"name": "refill", "prompt": "parity autocompact refill: go", "args": SONNET, "modes": ["sdk"], "settings": NOATTR,
                             "sdk": stream([("parity autocompact refill: go", "Done one"), ("say two", "")]), "script": by_last(REFILL)})
TOOLONG = {"name": "refuse", "times": 1, "match": {"last": "say two", "tools": True},
           "reply": {"status": 400, "error_type": "invalid_request_error", "message": "prompt is too long: 210000 tokens > 200000 maximum"}}
scenario["variants"].append({"name": "refused", "prompt": "parity autocompact refused: go", "args": SONNET, "modes": ["sdk"], "settings": NOATTR,
                             "sdk": stream([("parity autocompact refused: go", "Done one"), ("say two", "Done two")]),
                             "script": {"rules": [SUMMARY, TOOLONG] + by_last([("say two", "", "Done two.", 100), ("parity autocompact refused: go", "", "Done one.", 100)])["rules"][1:]}})
json.dump(scenario, open(sys.argv[1] + "/autocompact.json", "w"), indent=1)
open(sys.argv[1] + "/autocompact.json", "a").write("\n")
