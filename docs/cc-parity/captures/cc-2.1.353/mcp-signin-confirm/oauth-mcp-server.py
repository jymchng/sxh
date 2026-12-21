#!/usr/bin/env python3
# A local MCP server (streamable HTTP, JSON answers) behind a toy OAuth server, for offline probes.
import json, sys, urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
PORT = int(sys.argv[1]); LOG = sys.argv[2]
BASE = "http://127.0.0.1:%d" % PORT
def log(*a):
    with open(LOG, "a") as f: f.write(" ".join(str(x) for x in a) + "\n")
class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def send(self, code, body=None, headers=None, ctype="application/json"):
        data = b"" if body is None else (body if isinstance(body, bytes) else json.dumps(body).encode())
        self.send_response(code)
        for k, v in (headers or {}).items(): self.send_header(k, v)
        if data: self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if data: self.wfile.write(data)
    def do_GET(self):
        u = urllib.parse.urlparse(self.path); log("GET", self.path)
        if u.path.startswith("/.well-known/oauth-protected-resource"):
            return self.send(200, {"resource": BASE + "/mcp", "authorization_servers": [BASE]})
        if u.path.startswith("/.well-known/oauth-authorization-server") or u.path.startswith("/.well-known/openid-configuration"):
            return self.send(200, {"issuer": BASE, "authorization_endpoint": BASE + "/authorize", "token_endpoint": BASE + "/token",
                "registration_endpoint": BASE + "/register", "response_types_supported": ["code"], "grant_types_supported": ["authorization_code", "refresh_token"],
                "code_challenge_methods_supported": ["S256"], "token_endpoint_auth_methods_supported": ["none"]})
        if u.path == "/authorize":
            q = urllib.parse.parse_qs(u.query)
            loc = q["redirect_uri"][0] + "?" + urllib.parse.urlencode({"code": "code-123", "state": q.get("state", [""])[0]})
            return self.send(302, None, {"Location": loc})
        if u.path == "/mcp": return self.send(405, None)
        return self.send(404, {"error": "not found"})
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0); raw = self.rfile.read(n)
        u = urllib.parse.urlparse(self.path); log("POST", self.path, self.headers.get("Authorization"), raw[:300])
        if u.path == "/register":
            body = json.loads(raw or b"{}"); body.update({"client_id": "client-1"})
            return self.send(201, body)
        if u.path == "/token":
            return self.send(200, {"access_token": "tok-abc", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "ref-abc"})
        if u.path == "/mcp":
            if self.headers.get("Authorization") != "Bearer tok-abc":
                return self.send(401, {"error": "unauthorized"}, {"WWW-Authenticate": 'Bearer resource_metadata="%s/.well-known/oauth-protected-resource"' % BASE})
            msg = json.loads(raw)
            if "id" not in msg: return self.send(202, None)
            m = msg.get("method")
            if m == "initialize":
                res = {"protocolVersion": msg["params"].get("protocolVersion", "2025-03-26"), "capabilities": {"tools": {}}, "serverInfo": {"name": "oauthsrv", "version": "1"}}
            elif m == "tools/list":
                res = {"tools": [{"name": "hello", "description": "Says hello", "inputSchema": {"type": "object", "properties": {}}}]}
            elif m == "tools/call":
                res = {"content": [{"type": "text", "text": "hello from oauthsrv"}]}
            else:
                return self.send(200, {"jsonrpc": "2.0", "id": msg["id"], "error": {"code": -32601, "message": "no such method"}})
            return self.send(200, {"jsonrpc": "2.0", "id": msg["id"], "result": res})
        return self.send(404, {"error": "not found"})
    def do_DELETE(self): self.send(200, None)
ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
