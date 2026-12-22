#!/usr/bin/python3 -I
# the stub behind a proxy that puts the last agent id of the request for AGENTID in its answer
import sys,os,re,time,subprocess,signal,http.client
from http.server import *
a=sys.argv[1:]; i=a.index('-url-file'); f=a[i+1]; a[i+1]=f+'.real'
try: os.remove(f+'.real')
except OSError: pass
p=subprocess.Popen([os.path.expanduser('~/.cache/sxh-354-evidence/bin/stub')]+a)
def end(*_): p.terminate(); os._exit(0)
signal.signal(signal.SIGTERM,end)
while not(os.path.exists(f+'.real') and os.path.getsize(f+'.real')): time.sleep(.05)
port=int(open(f+'.real').read().strip().rsplit(':',1)[1].strip('/'))
class H(BaseHTTPRequestHandler):
    def do(s):
        b=s.rfile.read(int(s.headers.get('Content-Length') or 0))
        c=http.client.HTTPConnection('127.0.0.1',port,timeout=300)
        c.request(s.command,s.path,b,{k:v for k,v in s.headers.items() if k.lower() not in('host','connection','accept-encoding')})
        r=c.getresponse(); d=r.read()
        ids=re.findall(rb'(?:agentId: |\\"agentId\\":\\"|<task-id>)([a-z0-9_]+)',b)
        if ids: d=d.replace(b'AGENTID',ids[-1])
        s.send_response(r.status)
        for k,v in r.getheaders():
            if k.lower() not in('transfer-encoding','content-length','connection'): s.send_header(k,v)
        s.send_header('Content-Length',str(len(d))); s.end_headers()
        try: s.wfile.write(d)
        except OSError: pass
    do_GET=do_POST=do_HEAD=do
    def log_message(*_): pass
h=ThreadingHTTPServer(('127.0.0.1',0),H); open(f+'.t','w').write(f'http://127.0.0.1:{h.server_port}'); os.rename(f+'.t',f); h.serve_forever()
