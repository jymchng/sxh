# oas.py PORT: MCP servers that need a sign-in; the mode is the first path part
import sys,json
from http.server import *
P=int(sys.argv[1]); B=f'http://127.0.0.1:{P}'
HTML=b'<!DOCTYPE html>\n<html><head><title>Access denied</title><style>p{color:red}</style></head><body><h1>Blocked</h1><p>by the proxy</p></body></html>'
class H(BaseHTTPRequestHandler):
    def r(s,c,b,t='application/json',**h):
        if not isinstance(b,bytes): b=json.dumps(b).encode()
        s.send_response(c); s.send_header('Content-Type',t); s.send_header('Content-Length',str(len(b)))
        for k,v in h.items(): s.send_header(k.replace('_','-'),v)
        s.end_headers(); s.wfile.write(b)
    def do(s):
        n=int(s.headers.get('Content-Length') or 0); body=s.rfile.read(n)
        print(s.command,s.path,body[:200],flush=True)
        p=s.path.split('?')[0]
        if p.startswith('/.well-known/oauth-protected-resource/'):
            m=p.split('/')[3]; return s.r(200,{'resource':f'{B}/{m}/mcp','authorization_servers':[f'{B}/{m}']})
        for w in ('/.well-known/oauth-authorization-server/',):
            if p.startswith(w):
                m=p.split('/')[3]
                if m.startswith('meta'): 
                    return s.r(int(m[4:7]),HTML,'text/html')
                return s.r(200,{'issuer':f'{B}/{m}','authorization_endpoint':f'{B}/{m}/authorize','token_endpoint':f'{B}/{m}/token','registration_endpoint':f'{B}/{m}/register','response_types_supported':['code'],'grant_types_supported':['authorization_code','refresh_token'],'code_challenge_methods_supported':['S256'],'token_endpoint_auth_methods_supported':['none']})
        a=p.split('/'); m=a[1]
        if p.endswith('/mcp'): return s.r(401,{'error':'x'},WWW_Authenticate=f'Bearer resource_metadata="{B}/.well-known/oauth-protected-resource/{m}/mcp"')
        if p.endswith('/register'):
            if m.startswith('html'): return s.r(int(m[4:7]),HTML,'text/html')
            if m.startswith('text'): return s.r(int(m[4:7]),b'plain refusal text')
            if m.startswith('hct'): return s.r(int(m[3:6]),HTML,'text/plain')
            if m.startswith('empty'): return s.r(int(m[5:8]),b'')
            if m.startswith('json'): return s.r(int(m[4:7]),{'error':'invalid_client_metadata','error_description':'<b>no</b> thanks'})
            if m.startswith('ojson'): return s.r(int(m[5:8]),{'message':'other'})
            return s.r(201,{**json.loads(body),'client_id':'cid'})
        if p.endswith('/token') and m.startswith('tok'): return s.r(int(m[3:6]),HTML,'text/html')
        s.r(404,{'error':'nf'})
    do_GET=do_POST=do_DELETE=do_HEAD=do
    def log_message(*a): pass
ThreadingHTTPServer(('127.0.0.1',P),H).serve_forever()
