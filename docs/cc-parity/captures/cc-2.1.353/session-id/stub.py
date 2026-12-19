import json, sys, itertools
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
LOG = sys.argv[2]; n = itertools.count(1)
def sse(w, ev, d): w.write(f"event: {ev}\ndata: {json.dumps(d)}\n\n".encode())
class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def do_GET(self):
        b=b'{"data":[],"has_more":false}'; self.send_response(200); self.send_header("Content-Type","application/json"); self.send_header("Content-Length",str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_HEAD(self): self.send_response(200); self.send_header("Content-Length","0"); self.end_headers()
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        i = next(n)
        md = body.get("metadata", {}).get("user_id")
        rec = {"n": i, "path": self.path, "model": body.get("model"), "stream": body.get("stream"),
               "hdr": {k: v for k, v in self.headers.items() if k.lower().startswith(("x-claude", "x-app", "anthropic-beta", "x-session", "session"))},
               "metadata_user_id": md, "tools": len(body.get("tools") or []), "has_agent": "Agent" in [t.get("name") for t in body.get("tools") or []],
               "sys0": (json.dumps(body.get("system"))[:80] if body.get("system") else None)}
        with open(LOG, "a") as f: f.write(json.dumps(rec) + "\n")
        if self.path.startswith("/v1/messages/count_tokens"):
            b=b'{"input_tokens":10}'; self.send_response(200); self.send_header("Content-Type","application/json"); self.send_header("Content-Length",str(len(b))); self.end_headers(); self.wfile.write(b); return
        text = "ok"
        msgs = body.get("messages") or []
        def txt(m):
            c = m.get("content"); 
            return c if isinstance(c,str) else " ".join(x.get("text","") for x in c if isinstance(x,dict))
        has_result = any(isinstance(m.get("content"),list) and any(isinstance(x,dict) and x.get("type")=="tool_result" for x in m["content"]) for m in msgs)
        names = [t.get("name") for t in body.get("tools") or []]
        if body.get("stream") and msgs and "SPAWN" in txt(msgs[0]) + txt(msgs[-1]) and not has_result and "Agent" in names:
            self.send_response(200); self.send_header("Content-Type","text/event-stream"); self.send_header("Connection","close"); self.end_headers()
            sse(self.wfile,"message_start",{"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","model":body.get("model"),"content":[],"stop_reason":None,"usage":{"input_tokens":1,"output_tokens":0}}})
            sse(self.wfile,"content_block_start",{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"Agent","input":{}}})
            sse(self.wfile,"content_block_delta",{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":json.dumps({"description":"sub","prompt":"reply ok","subagent_type":"general-purpose"})}})
            sse(self.wfile,"content_block_stop",{"type":"content_block_stop","index":0})
            sse(self.wfile,"message_delta",{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}})
            sse(self.wfile,"message_stop",{"type":"message_stop"}); self.wfile.flush(); self.close_connection=True; return
        if not body.get("stream"):
            b=json.dumps({"id":"msg_1","type":"message","role":"assistant","model":body.get("model"),"content":[{"type":"text","text":text}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}).encode()
            self.send_response(200); self.send_header("Content-Type","application/json"); self.send_header("Content-Length",str(len(b))); self.end_headers(); self.wfile.write(b); return
        self.send_response(200); self.send_header("Content-Type","text/event-stream"); self.send_header("Connection","close"); self.end_headers()
        sse(self.wfile,"message_start",{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":body.get("model"),"content":[],"stop_reason":None,"usage":{"input_tokens":1,"output_tokens":0}}})
        sse(self.wfile,"content_block_start",{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}})
        sse(self.wfile,"content_block_delta",{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":text}})
        sse(self.wfile,"content_block_stop",{"type":"content_block_stop","index":0})
        sse(self.wfile,"message_delta",{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}})
        sse(self.wfile,"message_stop",{"type":"message_stop"}); self.wfile.flush(); self.close_connection=True
ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
