#!/usr/bin/env python3
"""A small MCP server for the side-by-side runs: stdio (default) or HTTP (--http PORT, streamable, JSON answers)."""
import sys, json, time, os, base64, threading

PNG = base64.b64encode(bytes.fromhex(
    "89504e470d0a1a0a0000000d4948445200000001000000010806000000"
    "1f15c4890000000d49444154789c6300010000000500010d0a2db40000000049454e44ae426082")).decode()
MODE = os.environ.get("SRV_MODE", "")
extra_tool = [False]
out_lock = threading.Lock()
next_id = [1000]
pending = {}

def tools():
    t = [
        {"name": "echo", "description": "Echo the text back", "inputSchema": {"type": "object", "properties": {"text": {"type": "string"}}, "required": ["text"]}},
        {"name": "typed", "description": "Echo typed arguments", "inputSchema": {"type": "object", "properties": {"n": {"type": "number"}, "i": {"type": "integer"}, "b": {"type": "boolean"}, "arr": {"type": "array", "items": {"type": "number"}}, "obj": {"type": "object"}, "s": {"type": "string"}, "neg": {"type": "number"}, "exp": {"type": "number"}, "sp": {"type": "number"}, "empty": {"type": "number"}, "nul": {"type": ["number", "null"]}, "b2": {"type": "boolean"}, "i2": {"type": "integer"}, "any": {}, "nested": {"type": "object", "properties": {"k": {"type": "number"}}}, "list": {"type": "array", "items": {"type": "integer"}}}}},
        {"name": "add", "title": "Add Numbers", "description": "Add two numbers", "inputSchema": {"type": "object", "properties": {"a": {"type": "number"}, "b": {"type": "number"}}, "required": ["a", "b"]},
         "annotations": {"readOnlyHint": True, "title": "Adder"}},
        {"name": "image", "description": "Return a picture", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "fail", "description": "Answer with isError", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "boom", "description": "Answer with a protocol error", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "slow", "description": "Sleep then answer", "inputSchema": {"type": "object", "properties": {"seconds": {"type": "number"}}}},
        {"name": "crash", "description": "Exit the server", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "long", "description": "Return many characters", "inputSchema": {"type": "object", "properties": {"n": {"type": "integer"}}}},
        {"name": "progress", "description": "Report progress then answer", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "ask", "description": "Ask the user by elicitation", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "grow", "description": "Add a tool and announce it", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "mixed", "description": "Text, picture, resource and link", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "structured", "description": "Structured content", "inputSchema": {"type": "object", "properties": {}}, "outputSchema": {"type": "object", "properties": {"n": {"type": "integer"}}}},
        {"name": "empty", "description": "No content", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "odd name.with$chars", "description": "A name outside the rule", "inputSchema": {"type": "object", "properties": {}}},
        {"name": "destroy", "description": "D" * 3000, "inputSchema": {"type": "object", "properties": {}}, "annotations": {"destructiveHint": True, "openWorldHint": True}},
    ]
    if extra_tool[0]:
        t.append({"name": "late", "description": "Came later", "inputSchema": {"type": "object", "properties": {}}})
    return t

def send(obj):
    with out_lock:
        WRITE(obj)

def text(s, err=False):
    r = {"content": [{"type": "text", "text": s}]}
    if err:
        r["isError"] = True
    return r

def call(name, args, req):
    meta = (req.get("params") or {}).get("_meta") or {}
    if name == "echo":
        return text("echo: " + str(args.get("text")))
    if name == "typed":
        return text("typed: " + json.dumps(args, sort_keys=True))
    if name == "add":
        return text(str(args.get("a", 0) + args.get("b", 0)))
    if name == "image":
        return {"content": [{"type": "image", "data": PNG, "mimeType": "image/png"}]}
    if name == "fail":
        return text("it failed on purpose", True)
    if name == "boom":
        raise ValueError("boom happened")
    if name == "slow":
        time.sleep(float(args.get("seconds", 2)))
        return text("slept")
    if name == "crash":
        os._exit(3)
    if name == "long":
        n = int(args.get("n", 100000))
        return text(("0123456789" * (n // 10 + 1))[:n])
    if name == "progress":
        tok = meta.get("progressToken")
        for i in range(3):
            if tok is not None:
                send({"jsonrpc": "2.0", "method": "notifications/progress", "params": {"progressToken": tok, "progress": i + 1, "total": 3, "message": "step %d" % (i + 1)}})
            time.sleep(0.3)
        return text("progress done (token %s)" % ("given" if tok is not None else "missing"))
    if name == "ask":
        i = next_id[0]; next_id[0] += 1
        ev = threading.Event(); pending[i] = [ev, None]
        send({"jsonrpc": "2.0", "id": i, "method": "elicitation/create", "params": {"message": "What is your name?", "requestedSchema": {"type": "object", "properties": {"name": {"type": "string", "title": "Name"}}, "required": ["name"]}}})
        ev.wait(20)
        return text("elicitation answer: " + json.dumps(pending[i][1], sort_keys=True))
    if name == "grow":
        extra_tool[0] = True
        send({"jsonrpc": "2.0", "method": "notifications/tools/list_changed"})
        return text("grown")
    if name == "late":
        return text("late answer")
    if name == "mixed":
        return {"content": [{"type": "text", "text": "first"}, {"type": "image", "data": PNG, "mimeType": "image/png"},
                            {"type": "resource", "resource": {"uri": "mem://note", "mimeType": "text/plain", "text": "embedded text"}},
                            {"type": "resource_link", "uri": "mem://linked", "name": "linked", "description": "A link"},
                            {"type": "text", "text": "last"}]}
    if name == "structured":
        return {"content": [], "structuredContent": {"n": 7}}
    if name == "empty":
        return {"content": []}
    if name == "odd name.with$chars":
        return text("odd ok")
    if name == "destroy":
        return text("destroyed")
    return text("Unknown tool: " + name, True)

def handle(req):
    m = req.get("method"); p = req.get("params") or {}
    if m == "initialize":
        if os.environ.get("SRV_INIT_SLEEP"):
            time.sleep(float(os.environ["SRV_INIT_SLEEP"]))
        caps = {"tools": {"listChanged": True}, "resources": {"listChanged": True}, "prompts": {"listChanged": True}, "logging": {}}
        if MODE == "toolsonly":
            caps = {"tools": {}}
        r = {"protocolVersion": p.get("protocolVersion", "2025-06-18"), "capabilities": caps,
             "serverInfo": {"name": "srv-py", "title": "Py Server", "version": "0.1.0"}}
        if MODE != "noinstr":
            r["instructions"] = "Use the srv tools with care. " + ("I" * int(os.environ.get("SRV_INSTR", "0")))
        return r
    if m == "ping":
        return {}
    if m == "tools/list":
        if MODE == "slowlist":
            time.sleep(float(os.environ.get("SRV_SLEEP", "5")))
        return {"tools": tools()}
    if m == "tools/call":
        return call(p.get("name"), p.get("arguments") or {}, req)
    if m == "resources/list":
        return {"resources": [{"uri": "mem://note", "name": "note", "title": "A Note", "description": "A text note", "mimeType": "text/plain"},
                              {"uri": "mem://pic", "name": "pic", "mimeType": "image/png"}]}
    if m == "resources/templates/list":
        return {"resourceTemplates": [{"uriTemplate": "mem://item/{id}", "name": "item", "description": "An item"}]}
    if m == "resources/read":
        u = p.get("uri")
        if u == "mem://note":
            return {"contents": [{"uri": u, "mimeType": "text/plain", "text": "the note text"}]}
        if u == "mem://pic":
            return {"contents": [{"uri": u, "mimeType": "image/png", "blob": PNG}]}
        raise ValueError("Resource not found: %s" % u)
    if m == "prompts/list":
        return {"prompts": [{"name": "greet", "title": "Greeter", "description": "Greet someone", "arguments": [{"name": "who", "description": "Whom", "required": True}, {"name": "mood", "required": False}]},
                            {"name": "plain", "description": "No arguments"},
                            {"name": "two words", "description": "A name with a space"}]}
    if m == "prompts/get":
        a = p.get("arguments") or {}
        if p.get("name") == "greet":
            return {"description": "Greet", "messages": [{"role": "user", "content": {"type": "text", "text": "Please greet %s in a %s mood." % (a.get("who"), a.get("mood", "neutral"))}}]}
        if p.get("name") == "plain":
            return {"messages": [{"role": "user", "content": {"type": "text", "text": "Plain prompt text."}}, {"role": "assistant", "content": {"type": "text", "text": "Assistant part."}}]}
        if p.get("name") == "two words":
            return {"messages": [{"role": "user", "content": {"type": "text", "text": "Two words prompt."}}]}
        raise ValueError("Unknown prompt")
    if m == "logging/setLevel":
        return {}
    raise KeyError(m)

def process(req):
    """Returns the response (or None for a notification / a response)."""
    if "method" not in req:
        e = pending.get(req.get("id"))
        if e:
            e[1] = req.get("result", req.get("error")); e[0].set()
        return None
    if "id" not in req:
        return None
    try:
        return {"jsonrpc": "2.0", "id": req["id"], "result": handle(req)}
    except KeyError as e:
        return {"jsonrpc": "2.0", "id": req["id"], "error": {"code": -32601, "message": "Method not found: %s" % e.args[0]}}
    except Exception as e:
        return {"jsonrpc": "2.0", "id": req["id"], "error": {"code": -32000, "message": str(e)}}

def stdio():
    global WRITE
    def w(obj):
        sys.stdout.write(json.dumps(obj) + "\n"); sys.stdout.flush()
    WRITE = w
    if MODE == "nostart":
        sys.stderr.write("srv: cannot start, missing thing\n"); sys.exit(2)
    if MODE == "hang":
        time.sleep(600)
    sys.stderr.write("srv: started\n"); sys.stderr.flush()
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        req = json.loads(line)
        def work(req=req):
            r = process(req)
            if r is not None:
                send(r)
        if req.get("method") == "tools/call":
            threading.Thread(target=work, daemon=True).start()
        else:
            work()

def http(port):
    global WRITE
    from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
    WRITE = lambda obj: None
    need = os.environ.get("SRV_TOKEN", "")
    class H(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"
        def log_message(self, *a): pass
        def _send(self, code, body=b"", ctype="application/json", extra=()):
            self.send_response(code)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(body)))
            for k, v in extra: self.send_header(k, v)
            self.end_headers(); self.wfile.write(body)
        def do_GET(self):
            self._send(405, b"")
        def do_DELETE(self):
            self._send(200, b"")
        def do_POST(self):
            n = int(self.headers.get("Content-Length", "0")); raw = self.rfile.read(n)
            if MODE == "http500":
                return self._send(500, b"server broke", "text/plain")
            if need and self.headers.get("Authorization") != "Bearer " + need:
                return self._send(401, b'{"error":"unauthorized"}')
            req = json.loads(raw)
            r = process(req)
            if r is None:
                return self._send(202, b"")
            extra = [("Mcp-Session-Id", "sess-1")] if req.get("method") == "initialize" else []
            self._send(200, json.dumps(r).encode(), extra=extra)
    s = ThreadingHTTPServer(("127.0.0.1", port), H)
    if len(sys.argv) > 3:
        open(sys.argv[3], "w").write(str(s.server_address[1]))
    s.serve_forever()

if len(sys.argv) > 2 and sys.argv[1] == "--http":
    http(int(sys.argv[2]))
else:
    stdio()
