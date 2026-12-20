#!/usr/bin/env python3
"""Streamable-HTTP MCP test server for the D347-16 probe (stdlib only).

usage: mcpsrv.py MODE LOGFILE PORTFILE
MODE:
  normal  tools/list always answers set A (alpha)
  a1      1st tools/list answered as SSE: first a notifications/tools/list_changed
          event, 300 ms later the result with set A; later lists answer set B (alpha, beta)
  a2      when the 1st tools/list arrives, list_changed is pushed on the GET stream
          (waits up to 1 s for it), the JSON answer (set A) is held 800 ms; later lists: set B
  a0      list_changed is pushed on the GET stream as soon as it opens; 1st list (A) held
          800 ms; later lists: set B
  a3      list_changed is sent in the SSE answer of the initialize POST, before the
          initialize result; 1st tools/list = A, later = B
  b1      1st tools/list: application/json, Content-Length of the full body, half the
          body sent, socket closed; later lists complete (set A)
  b2      1st tools/list: text/event-stream, half of the data line sent, socket closed
  b3      1st tools/list: text/event-stream headers, then socket closed with no event
  b1x     like b1 but EVERY tools/list is cut off (how many tries?)
  b2x     like b2 but EVERY tools/list is cut off
Every request is logged as a JSON line with ms since start.
"""
import json, sys, threading, time, socket
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

MODE, LOG, PORTFILE = sys.argv[1], sys.argv[2], sys.argv[3]
T0 = time.time()
lock = threading.Lock()
state = {"lists": 0, "get_streams": [], "sid": 0}

def log(**kw):
    kw["ms"] = int((time.time() - T0) * 1000)
    with lock:
        with open(LOG, "a") as f:
            f.write(json.dumps(kw) + "\n")

def tool(name):
    return {"name": name, "description": "probe tool " + name,
            "inputSchema": {"type": "object", "properties": {"x": {"type": "string"}}}}
SET_A = [tool("alpha")]
SET_B = [tool("alpha"), tool("beta")]
LC = {"jsonrpc": "2.0", "method": "notifications/tools/list_changed"}

def push_get(msg, wait=1.0):
    end = time.time() + wait
    while time.time() < end:
        with lock:
            streams = list(state["get_streams"])
        if streams:
            for w in streams:
                try:
                    w.write(("event: message\ndata: " + json.dumps(msg) + "\n\n").encode()); w.flush()
                except Exception as e:
                    log(ev="push_failed", err=str(e))
            log(ev="pushed_on_get", msg=msg.get("method"), streams=len(streams))
            return True
        time.sleep(0.01)
    log(ev="no_get_stream_to_push_on")
    return False

class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def _json(self, obj, code=200, extra=None):
        b = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        for k, v in (extra or {}).items(): self.send_header(k, v)
        self.end_headers(); self.wfile.write(b); self.wfile.flush()
    def _sse_start(self, extra=None):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        for k, v in (extra or {}).items(): self.send_header(k, v)
        self.end_headers(); self.close_connection = True
    def _ev(self, obj):
        self.wfile.write(("event: message\ndata: " + json.dumps(obj) + "\n\n").encode()); self.wfile.flush()
    def _cut(self):
        self.wfile.flush()
        try: self.connection.shutdown(socket.SHUT_RDWR)
        except Exception: pass
        self.close_connection = True
    def do_DELETE(self):
        log(ev="DELETE"); self.send_response(200); self.send_header("Content-Length", "0"); self.end_headers()
    def do_GET(self):
        log(ev="GET", accept=self.headers.get("Accept"), last_event_id=self.headers.get("Last-Event-ID"))
        self._sse_start()
        with lock: state["get_streams"].append(self.wfile)
        if MODE == "a0":
            push_get(LC)
        try:
            while True:
                time.sleep(5); self.wfile.write(b": ping\n\n"); self.wfile.flush()
        except Exception:
            pass
        finally:
            with lock:
                if self.wfile in state["get_streams"]: state["get_streams"].remove(self.wfile)
            log(ev="GET_closed")
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(n) or b"{}")
        m, rid = body.get("method"), body.get("id")
        log(ev="POST", method=m, id=rid, proto=self.headers.get("MCP-Protocol-Version"),
            params=body.get("params"))
        if m == "initialize":
            with lock: state["sid"] += 1; sid = "sess-%d" % state["sid"]
            res = {"jsonrpc": "2.0", "id": rid, "result": {
                "protocolVersion": body["params"].get("protocolVersion", "2025-06-18"),
                "capabilities": {"tools": {"listChanged": True}},
                "serverInfo": {"name": "probe", "version": "1"}}}
            if MODE == "a3":
                self._sse_start({"Mcp-Session-Id": sid}); self._ev(LC); log(ev="sent_list_changed_in_initialize_sse")
                self._ev(res); return
            return self._json(res, extra={"Mcp-Session-Id": sid})
        if rid is None:  # notification
            self.send_response(202); self.send_header("Content-Length", "0"); self.end_headers(); return
        if m == "tools/list":
            with lock: state["lists"] += 1; k = state["lists"]
            if MODE.startswith("a"):
                tools = SET_A if k == 1 else SET_B
            else:
                tools = SET_A
            res = {"jsonrpc": "2.0", "id": rid, "result": {"tools": tools}}
            first = k == 1
            if MODE == "a1" and first:
                self._sse_start(); self._ev(LC); log(ev="sent_list_changed_in_list_sse")
                time.sleep(0.3); self._ev(res); log(ev="answered_list", n=k, tools=[t["name"] for t in tools]); return
            if MODE == "a2" and first:
                push_get(LC); time.sleep(0.8)
            if MODE == "a0" and first:
                time.sleep(0.8)
            if (MODE in ("b1", "b2", "b3") and first) or MODE in ("b1x", "b2x"):
                b = json.dumps(res).encode()
                if MODE in ("b1", "b1x"):
                    self.send_response(200); self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(b))); self.end_headers()
                    self.wfile.write(b[:len(b)//2])
                elif MODE in ("b2", "b2x"):
                    self._sse_start(); d = b"event: message\ndata: " + b
                    self.wfile.write(d[:len(d)//2])
                else:
                    self._sse_start()
                log(ev="cut_off_list", n=k); self._cut(); return
            self._json(res); log(ev="answered_list", n=k, tools=[t["name"] for t in tools]); return
        if m == "tools/call":
            return self._json({"jsonrpc": "2.0", "id": rid, "result": {"content": [{"type": "text", "text": "ok"}]}})
        if m == "ping":
            return self._json({"jsonrpc": "2.0", "id": rid, "result": {}})
        self._json({"jsonrpc": "2.0", "id": rid, "error": {"code": -32601, "message": "Method not found"}})

srv = ThreadingHTTPServer(("127.0.0.1", 0), H)
srv.daemon_threads = True
open(PORTFILE, "w").write(str(srv.server_address[1]))
srv.serve_forever()
