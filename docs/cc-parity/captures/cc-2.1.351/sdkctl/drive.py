#!/usr/bin/env python3
"""Drive `claude -p --input-format stream-json --output-format stream-json`
(or sxh) with a list of steps and print every stdout line.

usage: drive.py STEPS.json -- PROGRAM ARGS...

STEPS: list of
  {"send": {...}}                      write one JSON line
  {"wait": "<python regex>", "timeout": s}  wait for a stdout line matching
  {"sleep": s}
  {"answer": "can_use_tool", "response": {...}}  answer every control_request
        of that subtype from the CLI with success + response ({{tool_use_id}}
        and {{input}} expanded) - registered once, applies to the rest.
  {"close": true}                      close stdin
"""
import json, os, re, subprocess, sys, threading, time, queue

steps = json.load(open(sys.argv[1]))
cmd = sys.argv[sys.argv.index("--") + 1:]
p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, bufsize=1)
lines = queue.Queue()
answers = {}
lock = threading.Lock()
t0 = time.time()


def send(obj):
    s = json.dumps(obj)
    print(f"[{time.time()-t0:6.2f}] >> {s}", flush=True)
    try:
        p.stdin.write(s + "\n")
        p.stdin.flush()
    except BrokenPipeError:
        print("!! broken pipe", flush=True)


def reader():
    for line in p.stdout:
        line = line.rstrip("\n")
        print(f"[{time.time()-t0:6.2f}] << {line}", flush=True)
        try:
            m = json.loads(line)
        except Exception:
            m = None
        if isinstance(m, dict) and m.get("type") == "control_request":
            req = m.get("request", {})
            with lock:
                a = answers.get(req.get("subtype"))
            if req.get("subtype") == "mcp_message" and answers.get("mcp_message") == "calc":
                msg = req.get("message", {})
                meth, mid = msg.get("method"), msg.get("id")
                if meth == "initialize":
                    res = {"protocolVersion": msg["params"]["protocolVersion"], "capabilities": {"tools": {}}, "serverInfo": {"name": "calc", "version": "1.0.0"}}
                elif meth == "tools/list":
                    res = {"tools": [{"name": "add", "description": "Add two numbers", "inputSchema": {"type": "object", "properties": {"a": {"type": "number"}, "b": {"type": "number"}}, "required": ["a", "b"]}}]}
                elif meth == "tools/call":
                    args = msg["params"].get("arguments", {})
                    res = {"content": [{"type": "text", "text": str(args.get("a", 0) + args.get("b", 0))}]}
                else:
                    res = {}
                body = {"mcp_response": {"jsonrpc": "2.0", "id": mid, "result": res}} if mid is not None else {"mcp_response": {"jsonrpc": "2.0", "result": {}, "id": 0}}
                send({"type": "control_response", "response": {"subtype": "success", "request_id": m["request_id"], "response": body}})
                lines.put(line)
                continue
            if a is not None:
                body = json.loads(json.dumps(a).replace('"{{input}}"', json.dumps(req.get("input"))).replace("{{tool_use_id}}", str(req.get("tool_use_id"))))
                if body.get("__error__"):
                    send({"type": "control_response", "response": {"subtype": "error", "request_id": m["request_id"], "error": body["__error__"]}})
                else:
                    send({"type": "control_response", "response": {"subtype": "success", "request_id": m["request_id"], "response": body}})
        lines.put(line)
    lines.put(None)


def errreader():
    for line in p.stderr:
        print(f"[{time.time()-t0:6.2f}] !! {line.rstrip()}", flush=True)


threading.Thread(target=reader, daemon=True).start()
threading.Thread(target=errreader, daemon=True).start()

for st in steps:
    if "send" in st:
        send(st["send"])
    elif "answer" in st:
        with lock:
            answers[st["answer"]] = st["response"] if "response" in st else {"__error__": st["error"]}
    elif "sleep" in st:
        time.sleep(st["sleep"])
    elif "wait" in st:
        rx = re.compile(st["wait"])
        end = time.time() + st.get("timeout", 30)
        ok = False
        while time.time() < end:
            try:
                l = lines.get(timeout=max(0.05, end - time.time()))
            except queue.Empty:
                break
            if l is None:
                break
            if rx.search(l):
                ok = True
                break
        if not ok:
            print(f"[{time.time()-t0:6.2f}] ?? wait timed out: {st['wait']}", flush=True)
    elif st.get("close"):
        p.stdin.close()
try:
    p.wait(timeout=st.get("exit_timeout", 20) if steps else 20)
except subprocess.TimeoutExpired:
    print("?? still running; killing", flush=True)
    p.kill()
time.sleep(0.2)
print(f"[{time.time()-t0:6.2f}] exit {p.returncode}", flush=True)
