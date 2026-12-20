#!/usr/bin/env python3
"""Recording Messages API stand-in for the probes (stdlib only).

usage: apistub.py MODE RECDIR PORTFILE [FILLER_BYTES]
MODE text : every /v1/messages answers the text "stub done".
MODE agent: first user text holds MAINPROMPT and no assistant turn yet -> Agent tool call
            whose prompt is "SUBMARK " + FILLER_BYTES of numbered filler; MAINPROMPT with an
            assistant turn -> "main done"; a summarising request -> "<summary>STUBSUMMARY</summary>";
            anything else -> "sub report".
MODE agent2: as agent, but the subagent (first user text holds SUBMARK) first calls
            Read on $STUB_READ in its first $STUB_STEPS replies (default 1), then answers "sub report".
Every request body is written to RECDIR/NNN.json (full) and a digest line to RECDIR/digest.jsonl.
$STUB_TOOLONG_AT=N (agent2): the subagent request that holds N assistant turns and still the SUBMARK prompt is refused with 400 "prompt is too long".
$STUB_DELTA: tool input is streamed in input_json_delta pieces of that many characters (default: one piece).
usage.input_tokens of an answer = request bytes / 4; count_tokens answers the same.
"""
import json, sys, threading, time, os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
MODE, REC, PORTFILE = sys.argv[1], sys.argv[2], sys.argv[3]
FILL = int(sys.argv[4]) if len(sys.argv) > 4 else 0
STEPS = int(os.environ.get("STUB_STEPS", "1"))
os.makedirs(REC, exist_ok=True)
T0 = time.time(); lock = threading.Lock(); seq = [0]

def filler(n):
    out = []; size = 0; i = 0
    while size < n:
        s = "line %06d: the quick brown fox %d jumps over lazy dog %d.\n" % (i, i * 7919 % 1000, i * 104729 % 997)
        out.append(s); size += len(s); i += 1
    return "".join(out)

def text_of(content):
    if isinstance(content, str): return content
    return "\n".join(b.get("text", "") if b.get("type") == "text" else
                     (text_of(b.get("content", "")) if b.get("type") == "tool_result" else "") for b in content)

def digest(body):
    msgs = body.get("messages", [])
    def blk(b):
        if isinstance(b, str): return {"text_len": len(b), "head": b[:160]}
        t = b.get("type")
        if t == "text": return {"type": t, "len": len(b["text"]), "head": b["text"][:160], "tail": b["text"][-80:]}
        if t == "tool_use":
            s = json.dumps(b.get("input")); return {"type": t, "name": b.get("name"), "input_len": len(s), "head": s[:160]}
        if t == "tool_result":
            s = text_of(b.get("content", "")); return {"type": t, "len": len(s), "head": s[:160]}
        return {"type": t}
    sysv = body.get("system")
    syst = sysv if isinstance(sysv, str) else "\n".join(b.get("text", "") for b in (sysv or []))
    return {"model": body.get("model"), "stream": body.get("stream"), "max_tokens": body.get("max_tokens"),
            "system_len": len(syst), "system_head": syst[:200],
            "tools": [t.get("name") for t in body.get("tools", [])],
            "messages": [{"role": m["role"], "content": [blk(b) for b in (m["content"] if isinstance(m["content"], list) else [m["content"]])]} for m in msgs]}

def decide(body):
    msgs = body.get("messages", [])
    sysv = body.get("system")
    syst = sysv if isinstance(sysv, str) else "\n".join(b.get("text", "") for b in (sysv or []))
    first = text_of(msgs[0]["content"]) if msgs else ""
    users = [m for m in msgs if m["role"] == "user"]  # 2.1.351 also puts role "system" entries in messages
    last = text_of(users[-1]["content"]) if users else ""
    nass = sum(1 for m in msgs if m["role"] == "assistant")
    if MODE == "text": return "text", "stub done"
    if MODE == "agent2": pass
    if "Respond with TEXT ONLY" in last[-9000:] or "summariz" in syst[:400].lower() or "create a detailed summary" in last or "summary of the conversation" in last[-6000:]:
        return "text", "<summary>STUBSUMMARY</summary>"
    if "MAINPROMPT" in first and body.get("tools"):
        if nass == 0: return "agent", None
        return "text", "main done"
    if MODE == "agent2" and "SUBMARK" in first:
        # the subagent: reads a file for its first STEPS replies, then reports
        if os.environ.get("STUB_TOOLONG_AT") and nass == int(os.environ["STUB_TOOLONG_AT"]): return "toolong", None
        if nass < STEPS: return "read", None
    return "text", "sub report"

class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def _send(self, code, obj):
        b = json.dumps(obj).encode()
        self.send_response(code); self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b))); self.send_header("request-id", "req_stub"); self.end_headers(); self.wfile.write(b)
    def do_GET(self): self._send(404, {"type": "error", "error": {"type": "not_found_error", "message": "stub"}})
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0); raw = self.rfile.read(n)
        path = self.path.split("?")[0]
        try: body = json.loads(raw)
        except Exception: body = {}
        if path.endswith("/count_tokens"):
            with lock:
                open(os.path.join(REC, "digest.jsonl"), "a").write(json.dumps({"ms": int((time.time()-T0)*1000), "path": path, "bytes": n}) + "\n")
            return self._send(200, {"input_tokens": n // 4})
        if not path.endswith("/v1/messages"):
            with lock:
                open(os.path.join(REC, "digest.jsonl"), "a").write(json.dumps({"ms": int((time.time()-T0)*1000), "path": path, "bytes": n}) + "\n")
            return self._send(404, {"type": "error", "error": {"type": "not_found_error", "message": "stub"}})
        with lock:
            seq[0] += 1; k = seq[0]
            open(os.path.join(REC, "%03d.json" % k), "wb").write(raw)
            d = digest(body); d.update(n=k, ms=int((time.time()-T0)*1000), bytes=n, ua=self.headers.get("User-Agent"))
            kind, txt = decide(body); d["reply"] = kind if kind != "text" else txt
            open(os.path.join(REC, "digest.jsonl"), "a").write(json.dumps(d) + "\n")
        if kind == "toolong":
            return self._send(400, {"type": "error", "error": {"type": "invalid_request_error", "message": "prompt is too long: %d tokens > 400000 maximum" % (n // 4)}})
        if kind == "agent":
            block = {"type": "tool_use", "id": "toolu_stub_%d" % k, "name": "Agent",
                     "input": {"description": "Big job", "prompt": "SUBMARK " + filler(FILL) + "\nENDMARK", "subagent_type": "general-purpose"}}
            stop = "tool_use"
        elif kind == "read":
            block = {"type": "tool_use", "id": "toolu_stub_%d" % k, "name": "Read", "input": {"file_path": os.environ["STUB_READ"]}}
            stop = "tool_use"
        else:
            block = {"type": "text", "text": txt}; stop = "end_turn"
        usage = {"input_tokens": n // 4, "output_tokens": 10, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}
        msg = {"id": "msg_stub_%d" % k, "type": "message", "role": "assistant", "model": body.get("model", "m"),
               "content": [block], "stop_reason": stop, "stop_sequence": None, "usage": usage}
        if not body.get("stream"):
            return self._send(200, msg)
        self.send_response(200); self.send_header("Content-Type", "text/event-stream"); self.send_header("Connection", "close"); self.end_headers()
        self.close_connection = True
        def ev(name, obj): self.wfile.write(("event: %s\ndata: %s\n\n" % (name, json.dumps(obj))).encode())
        start = dict(msg); start["content"] = []; start["stop_reason"] = None
        ev("message_start", {"type": "message_start", "message": start})
        if block["type"] == "text":
            ev("content_block_start", {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}})
            ev("content_block_delta", {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": block["text"]}})
        else:
            ev("content_block_start", {"type": "content_block_start", "index": 0, "content_block": {"type": "tool_use", "id": block["id"], "name": block["name"], "input": {}}})
            pj = json.dumps(block["input"]); step = int(os.environ.get("STUB_DELTA", "0")) or len(pj)
            for i in range(0, len(pj), step):
                ev("content_block_delta", {"type": "content_block_delta", "index": 0, "delta": {"type": "input_json_delta", "partial_json": pj[i:i+step]}})
        ev("content_block_stop", {"type": "content_block_stop", "index": 0})
        ev("message_delta", {"type": "message_delta", "delta": {"stop_reason": stop, "stop_sequence": None}, "usage": {"output_tokens": 10}})
        ev("message_stop", {"type": "message_stop"}); self.wfile.flush()

srv = ThreadingHTTPServer(("127.0.0.1", 0), H); srv.daemon_threads = True
open(PORTFILE, "w").write(str(srv.server_address[1])); srv.serve_forever()
