#!/usr/bin/env python3
"""Background agents on odd screens (OWN-139): agents that fail, run tools,
ask for permission, start agents of their own, or are stopped, with the rows
in the conversation, the list below the prompt, /tasks and the agent's view.

    gen-oddagentscreen.py <folder>
"""
import json, os, sys
out = sys.argv[1]
os.makedirs(out, exist_ok=True)
W = "{{ws}}"
T = lambda s, **k: {"content": [{"type": "text", "text": s}], **k}
C = lambda *cs: {"content": [{"type": "tool_use", "name": n, "input": i} for n, i in cs]}
def A(tag, desc, **k): return ("Agent", {"description": desc, "prompt": f"sub-{tag}: work", "subagent_type": "general-purpose", **k})
def rule(name, reply, **m): return {"name": name, "match": m, "reply": reply}
def sub(tag, *replies): return [rule(f"{tag}{i}", r, prompt=f"sub-{tag}: work", step=i) for i, r in enumerate(replies)]
def keys(*ks):
    st = []
    for k in ks:
        name, key = k if isinstance(k, tuple) else (None, k)
        st += [{"type": key[5:]} if key.startswith("text:") else {"key": key}, {"settle": 900, "timeout": 6}]
        if name: st.append({"capture": name})
    return st
START = [{"preset": "start"}, {"since": 12}, {"preset": "ask"}]
END = [{"settle": 3000, "timeout": 20}, {"capture": "end"}, {"key": "C-o"}, {"settle": 900}, {"capture": "end-ctrlo"}, {"key": "C-o"}]
wait = lambda rx, t=40: {"wait": rx, "timeout": t}
slow = 25000

V = {}
def v(name, launch, subs, steps, args=()):
    rules = [rule("notice", T("Noted."), last="<task-notification>", tools=True)] + subs + [
        rule("call", launch, prompt="lead go", step=0, tools=True), rule("rest", T("Launched."), prompt="lead go", tools=True)]
    V[name] = {"name": name, "script": {"rules": rules}, "tui": START + steps, "args": list(args)}

bash = lambda c: C(("Bash", {"command": c, "description": "Run it"}))
panel = keys(("down1", "Down"), ("down2", "Down"), ("enter", "Enter"), ("back", "Escape"), ("back2", "Escape"))
tasks = keys("text:/tasks", ("tasks", "Enter"), ("tasks-detail", "Enter"), ("tasks-back", "Escape"), "Escape")
v("one", C(A("a", "Look **around** the `repo`")), sub("a", bash("echo one"), T("Report **a**.", ), ), [wait("Noted")] + END + tasks)
v("slowone", C(A("a", "Look around")), sub("a", bash("sleep 25; echo one"), T("Report a.")),
  [wait("Launched"), {"settle": 1500, "timeout": 5}, {"capture": "running"}] + panel + tasks + [wait("Noted", 60)] + END)
v("two", C(A("a", "First job"), A("b", "Second job with a very long description " * 4)),
  sub("a", T("Report a.")) + sub("b", bash("sleep 12"), T("Report b.")),
  [wait("Launched"), {"settle": 1500, "timeout": 5}, {"capture": "running"}] + panel + [wait("Second job.*(finished|completed)", 60)] + END)
v("fails", C(A("a", "Broken job")), [rule("a0", {"status": 400, "error_type": "invalid_request_error", "message": "bad thing"}, prompt="sub-a: work")],
  [wait("Noted")] + END + tasks)
v("empty", C(A("a", "Empty job")), sub("a", T("")), [wait("Noted")] + END)
v("maxtok", C(A("a", "Cut job")), sub("a", T("half a rep", stop_reason="max_tokens"), T("ort."), T("x")), [wait("Noted")] + END)
v("longrep", C(A("a", "Long job")), sub("a", T("# Report\n\n" + "\n".join(f"- item {i} `x{i}`" for i in range(60)))), [wait("Noted")] + END)
v("perm", C(A("a", "Asking job")), sub("a", bash("touch asked.txt"), T("Report a.")),
  [wait("Do you want|asked.txt"), {"settle": 1500}, {"capture": "asks"}] + keys(("asks-no", "Escape")) + [wait("Noted")] + END, ["--permission-mode", "default"])
v("permyes", C(A("a", "Asking job"), A("b", "Other asking job")), sub("a", bash("touch asked.txt"), T("Report a.")) + sub("b", bash("touch asked2.txt"), T("Report b.")),
  [wait("Do you want"), {"settle": 2500}, {"capture": "asks"}] + keys(("yes1", "Enter"), ("yes2", "Enter")) + [wait("Noted")] + END, ["--permission-mode", "default"])
v("nested", C(A("a", "Outer job")), sub("a", C(A("b", "Inner job")), T("Report a.")) + sub("b", bash("sleep 8"), T("Report b.")),
  [wait("Launched"), {"settle": 1500, "timeout": 4}, {"capture": "running"}] + panel + [wait("Noted", 60)] + END)
v("front", C(A("a", "Front job", run_in_background=False), A("b", "Front two", run_in_background=False)), sub("a", bash("sleep 6"), T("Report a.")) + sub("b", T("Report b.")),
  [wait("Front job"), {"settle": 1200, "timeout": 3}, {"capture": "running"}, wait("Launched", 60)] + END)
v("frontbg", C(A("a", "Front job", run_in_background=False)), sub("a", bash("sleep 15"), T("Report a.")),
  [wait("Front job"), {"settle": 1200, "timeout": 3}] + keys(("moved", "C-b"), ("moved2", "C-b")) + [wait("Noted", 60)] + END)
v("frontesc", C(A("a", "Front job", run_in_background=False)), sub("a", bash("sleep 15"), T("Report a.")),
  [wait("Front job"), {"settle": 1200, "timeout": 3}] + keys(("esc", "Escape")) + END)
v("stopx", C(A("a", "Stopped job")), sub("a", bash("sleep 60"), T("Report a.")),
  [wait("Launched"), {"settle": 1500, "timeout": 5}] + keys("text:/tasks", "Enter", ("x", "x"), ("x2", "Escape")) + END)
v("badtype", C(A("a", "Odd type", subagent_type="nope")), sub("a", T("r")), [wait("Launched")] + END)
v("noname", C(("Agent", {"prompt": "sub-a: work"})), sub("a", T("r")), [wait("Launched")] + END)
v("explore", C(A("a", "Search it", subagent_type="Explore", model="haiku")), sub("a", bash("sleep 5"), T("Report a.")),
  [wait("Launched"), {"settle": 1500, "timeout": 4}, {"capture": "running"}, wait("Noted", 60)] + END)
v("typing", C(A("a", "Typed at")), sub("a", bash("sleep 14"), T("Report a.")),
  [wait("Launched"), {"settle": 1500, "timeout": 4}] + keys("Down", "Down", "Enter", ("typed", "text:hello there"), ("sent", "Enter"), ("left", "Left"), "Escape") + [wait("Noted", 60)] + END)
v("shellrow", C(("Bash", {"command": "sleep 10; exit 4", "description": "Failing job", "run_in_background": True}), A("a", "Beside")), sub("a", T("Report a.")),
  [wait("Launched"), {"settle": 1500, "timeout": 4}, {"capture": "running"}] + tasks + [wait("exit code 4|failed", 40)] + END)

json.dump({"name": "scragent", "description": "Background agents on odd screens.", "prompt": "lead go", "modes": ["tui"], "ci": False,
           "script": {"rules": []}, "settings": {"permissions": {"allow": ["Agent", "Bash(sleep:*)", "Bash(echo:*)"]}},
           "variants": list(V.values()), "timeout": 300},
          open(os.path.join(out, "scragent.json"), "w"), indent=1)
