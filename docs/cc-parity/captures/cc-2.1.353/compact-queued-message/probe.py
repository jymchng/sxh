import sys,os,json,subprocess,time,shutil
# cq.py VER : -p stream-json session; a second user message is written while the auto-compaction request is in flight
ver=sys.argv[1]; T='/var/tmp/cc353/f1/p'; name='cqp'+ver
H='%s/h-%s'%(T,name);P=H+'/proj'
shutil.rmtree(H,ignore_errors=True);os.makedirs(H+'/.claude');os.makedirs(P)
open(P+'/big.txt','w').write('the quick brown fox jumps over the lazy dog and keeps running. '*400)
open(H+'/.claude/.claude.json','w').write('{"hasCompletedOnboarding":true}')
sc={'rules':[
 {'name':'sum','match':{'last':'CRITICAL: Respond with TEXT ONLY'},'reply':{'delay_ms':8000,'content':[{'type':'text','text':'<summary>The user asked to probe; two commands ran.</summary>'}]}},
 {'name':'s0','match':{'prompt':'probe','step':0,'tools':True},'reply':{'content':[{'type':'tool_use','name':'Bash','input':{'command':'true','description':'noop'}}]}},
 {'name':'s1','match':{'prompt':'probe','step':1,'tools':True},'reply':{'input_tokens':64000,'content':[{'type':'tool_use','name':'Bash','input':{'command':'cat big.txt','description':'show'}}]}},
 {'name':'post','match':{'last':'cat big.txt'},'reply':{'content':[{'type':'text','text':'done'}]}}],
 'default':{'content':[{'type':'text','text':'reply to later request'}]}}
open('%s/%s.json'%(T,name),'w').write(json.dumps(sc))
log='%s/%s.jsonl'%(T,name);uf='%s/%s.url'%(T,name)
for f in (log,uf):
    try: os.remove(f)
    except OSError: pass
sp=subprocess.Popen(['/var/tmp/cc353/f1/bin/parity-stub','-log',log,'-url-file',uf,'-script','%s/%s.json'%(T,name)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
for i in range(50):
    if os.path.exists(uf) and os.path.getsize(uf): break
    time.sleep(0.2)
url=open(uf).read().strip()
env={'HOME':H,'CLAUDE_CONFIG_DIR':H+'/.claude','PATH':'/usr/bin:/bin','ANTHROPIC_API_KEY':'dummy-key-0000000000','ANTHROPIC_BASE_URL':url,'CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC':'1','HTTPS_PROXY':'http://127.0.0.1:9','NO_PROXY':'127.0.0.1,localhost','DISABLE_AUTOUPDATER':'1','CLAUDE_CODE_AUTO_COMPACT_WINDOW':'100000'}
out=open('%s/%s.out'%(T,name),'wb')
p=subprocess.Popen(['/home/XXXXXXXXX/.local/share/claude/versions/2.1.'+ver,'-p','--input-format','stream-json','--output-format','stream-json','--verbose','--permission-mode','bypassPermissions'],cwd=P,env=env,stdin=subprocess.PIPE,stdout=out,stderr=subprocess.STDOUT)
def send(text):
    p.stdin.write((json.dumps({'type':'user','message':{'role':'user','content':[{'type':'text','text':text}]}})+'\n').encode()); p.stdin.flush()
send('probe')
t0=time.time(); sent=False
while time.time()-t0<60:
    time.sleep(0.3)
    try: s=open(log).read()
    except OSError: continue
    if 'CRITICAL: Respond with TEXT ONLY' in s and not sent:
        time.sleep(1.5); send('extra message sent during the compaction'); sent=True; ts=time.time()
    if sent and time.time()-ts>25: break
p.stdin.close()
try: p.wait(timeout=30)
except subprocess.TimeoutExpired: p.kill()
sp.terminate()
print(ver,'sent during compaction:',sent)
