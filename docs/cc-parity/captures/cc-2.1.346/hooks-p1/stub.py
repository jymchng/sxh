#!/usr/bin/env python3
# Recording stub for the Anthropic Messages API (SSE). Directives in the last
# user prompt: [[tool Name {json}]] (several = one per step), [[say text]].
import json, re, sys, time, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
PORT=int(sys.argv[1]); LOG=sys.argv[2]
lock=threading.Lock(); n=[0]
DIR=re.compile(r'\[\[tool (\w+) (\{.*?\})\]\]', re.S)
def texts(m):
    c=m.get('content')
    if isinstance(c,str): return [c]
    return [b.get('text','') for b in c if b.get('type')=='text']
def has_result(m):
    c=m.get('content')
    return isinstance(c,list) and any(b.get('type')=='tool_result' for b in c)
def plan(body):
    msgs=body.get('messages',[])
    # find last user message with a directive
    steps=0
    for m in reversed(msgs):
        if m['role']!='user': continue
        if has_result(m): steps+=1
        t='\n'.join(texts(m))
        d=DIR.findall(t)
        if d and not t.lstrip().startswith('<system-reminder>\nCalled'):
            if steps<len(d): return ('tool',d[steps][0],json.loads(d[steps][1]))
            return ('text','Done.')
        if not has_result(m): break
    return ('text','Okay.')
class H(BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def log_message(self,*a): pass
    def do_GET(self):
        b=b'{}'; self.send_response(200); self.send_header('content-type','application/json'); self.send_header('content-length',str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_POST(self):
        ln=int(self.headers.get('content-length',0)); raw=self.rfile.read(ln)
        try: body=json.loads(raw)
        except Exception: body={}
        with lock:
            n[0]+=1; i=n[0]
            open(LOG,'a').write(json.dumps({'n':i,'t':time.time(),'path':self.path,'body':body})+'\n')
        if 'count_tokens' in self.path:
            b=json.dumps({'input_tokens':1234}).encode(); self.send_response(200); self.send_header('content-type','application/json'); self.send_header('content-length',str(len(b))); self.end_headers(); self.wfile.write(b); return
        if '/v1/messages' not in self.path:
            b=b'{}'; self.send_response(200); self.send_header('content-type','application/json'); self.send_header('content-length',str(len(b))); self.end_headers(); self.wfile.write(b); return
        model=body.get('model','m')
        has_tools=bool(body.get('tools'))
        p=plan(body) if has_tools else ('text','Probe title')
        ev=[]
        ev.append(('message_start',{'type':'message_start','message':{'id':'msg_%06d'%i,'type':'message','role':'assistant','model':model,'content':[],'stop_reason':None,'stop_sequence':None,'usage':{'input_tokens':2000,'cache_creation_input_tokens':0,'cache_read_input_tokens':0,'output_tokens':1}}}))
        if p[0]=='text':
            ev.append(('content_block_start',{'type':'content_block_start','index':0,'content_block':{'type':'text','text':''}}))
            ev.append(('content_block_delta',{'type':'content_block_delta','index':0,'delta':{'type':'text_delta','text':p[1]}}))
            ev.append(('content_block_stop',{'type':'content_block_stop','index':0}))
            sr='end_turn'
        else:
            ev.append(('content_block_start',{'type':'content_block_start','index':0,'content_block':{'type':'tool_use','id':'toolu_%06d'%i,'name':p[1],'input':{}}}))
            ev.append(('content_block_delta',{'type':'content_block_delta','index':0,'delta':{'type':'input_json_delta','partial_json':json.dumps(p[2])}}))
            ev.append(('content_block_stop',{'type':'content_block_stop','index':0}))
            sr='tool_use'
        ev.append(('message_delta',{'type':'message_delta','delta':{'stop_reason':sr,'stop_sequence':None},'usage':{'output_tokens':20}}))
        ev.append(('message_stop',{'type':'message_stop'}))
        if body.get('stream'):
            self.send_response(200); self.send_header('content-type','text/event-stream'); self.send_header('connection','close'); self.end_headers()
            for name,d in ev:
                self.wfile.write(('event: %s\ndata: %s\n\n'%(name,json.dumps(d))).encode()); self.wfile.flush()
            self.close_connection=True
        else:
            content=[{'type':'text','text':p[1]}] if p[0]=='text' else [{'type':'tool_use','id':'toolu_%06d'%i,'name':p[1],'input':p[2]}]
            b=json.dumps({'id':'msg_%06d'%i,'type':'message','role':'assistant','model':model,'content':content,'stop_reason':sr,'stop_sequence':None,'usage':{'input_tokens':2000,'output_tokens':20}}).encode()
            self.send_response(200); self.send_header('content-type','application/json'); self.send_header('content-length',str(len(b))); self.end_headers(); self.wfile.write(b)
ThreadingHTTPServer(('127.0.0.1',PORT),H).serve_forever()
