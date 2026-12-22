#!/usr/bin/env python3
# Sits between Claude Code and the scripted Messages API. When a request carries an authorize URL it
# opens it as a browser on another machine would (the redirect is read, not followed) and puts the
# redirect's URL where the script wrote @@CALLBACK@@.
import sys, re, json, urllib.request, urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
UP = sys.argv[1]; state = {"cb": "", "url": ""}
class NoFollow(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k): return None
op = urllib.request.build_opener(NoFollow)
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def go(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        us = re.findall(r'http://127\.0\.0\.1:\d+/authorize\?[^\s"\\<]+', raw.decode(errors="replace").replace("\\u0026", "&"))
        if us and us[-1] != state["url"]:
            state["url"] = us[-1]
            try: op.open(us[-1])
            except urllib.error.HTTPError as e: state["cb"] = e.headers["Location"]
        h = {k: v for k, v in self.headers.items() if k.lower() not in ("host", "content-length", "accept-encoding", "connection")}
        try: r = urllib.request.urlopen(urllib.request.Request(UP + self.path, data=raw if self.command == "POST" else None, headers=h, method=self.command))
        except urllib.error.HTTPError as e: r = e
        body = r.read().replace(b"@@CALLBACK@@", state["cb"].encode())
        self.send_response(r.status if hasattr(r, "status") else r.code)
        for k, v in r.headers.items():
            if k.lower() not in ("content-length", "transfer-encoding", "connection", "date", "server"): self.send_header(k, v)
        self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    do_GET = do_POST = do_HEAD = go
s = ThreadingHTTPServer(("127.0.0.1", 0), H); print(s.server_port, flush=True); s.serve_forever()
