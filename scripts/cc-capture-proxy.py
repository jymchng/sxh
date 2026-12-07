# Recording proxy for Claude Code prompt captures (docs/cc-parity/captures/prompts).
# Usage: python3 -I scripts/cc-capture-proxy.py <port> <outdir>; write a subdirectory name to <outdir>/current
# to switch capture folders. It logs every /messages request body (authorization headers dropped)
# and forwards to the gateway at http://127.0.0.1:4000.
import http.server, json, os, sys, threading, urllib.request, itertools
OUT = sys.argv[2]; PORT=int(sys.argv[1]); UP="http://127.0.0.1:4000"
cnt = itertools.count(1); lock=threading.Lock()
class H(http.server.BaseHTTPRequestHandler):
    protocol_version="HTTP/1.1"
    def log_message(self,*a): pass
    def do_GET(self): self.fwd(None)
    def do_HEAD(self): self.fwd(None)
    def do_POST(self):
        n=int(self.headers.get('content-length',0)); body=self.rfile.read(n); self.fwd(body)
    def fwd(self, body):
        if body is not None and '/messages' in self.path:
            with lock: i=next(cnt)
            try: d=os.path.join(OUT, open(os.path.join(OUT,'current')).read().strip())
            except Exception: d=OUT
            os.makedirs(d, exist_ok=True)
            with open(os.path.join(d, '%03d.json'%i),'wb') as f:
                hdr={k:v for k,v in self.headers.items() if k.lower() not in ('authorization','x-api-key')}
                f.write(json.dumps({'path':self.path,'headers':hdr,'body':json.loads(body)},indent=1).encode())
        req=urllib.request.Request(UP+self.path, data=body, method=self.command)
        for k,v in self.headers.items():
            if k.lower() in ('host','content-length','connection','accept-encoding'): continue
            req.add_header(k,v)
        try:
            r=urllib.request.urlopen(req, timeout=600); code=r.status; hs=r.headers.items()
        except urllib.error.HTTPError as e:
            r=e; code=e.code; hs=e.headers.items()
        self.send_response(code)
        for k,v in hs:
            if k.lower() in ('transfer-encoding','connection','content-length','content-encoding'): continue
            self.send_header(k,v)
        self.send_header('Transfer-Encoding','chunked'); self.end_headers()
        while True:
            c=r.read1(65536) if hasattr(r,'read1') else r.read(65536)
            if not c: break
            self.wfile.write(b'%x\r\n%s\r\n'%(len(c),c)); self.wfile.flush()
        self.wfile.write(b'0\r\n\r\n'); self.wfile.flush()
class S(http.server.ThreadingHTTPServer): daemon_threads=True
S(('127.0.0.1',PORT),H).serve_forever()
