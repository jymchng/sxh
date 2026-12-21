#!/usr/bin/env python3
# usage: probe.py VER NAME TEXTFILE INPUT_TOKENS [mode]
# Runs Claude Code 2.1.VER offline against the parity stub. The stub's second
# reply reports usage input_tokens=INPUT_TOKENS and asks for `cat big.txt`;
# prints whether the next request was the compaction request and the
# pre-compaction token count Claude Code recorded.
import json,sys,subprocess,os,time,shutil
ver,name,textfile,itok=sys.argv[1],sys.argv[2],sys.argv[3],int(sys.argv[4])
T='/var/tmp/cc353/f1/est/runs'
H='%s/h-%s'%(T,name)
shutil.rmtree(H,ignore_errors=True); os.makedirs(H+'/.claude'); os.makedirs(H+'/proj')
txt=open(textfile,'rb').read()
open(H+'/proj/big.txt','wb').write(txt)
open(H+'/.claude/.claude.json','w').write('{"hasCompletedOnboarding":true}')
sc={'rules':[
 {'name':'compact','match':{'last':'CRITICAL: Respond with TEXT ONLY'},'reply':{'content':[{'type':'text','text':'<summary>\nThe user asked for a probe. Nothing else happened.\n</summary>'}]}},
 {'name':'s0','times':1,'match':{'prompt':'probe','step':0,'tools':True},'reply':{'content':[{'type':'tool_use','name':'Bash','input':{'command':'true','description':'noop'}}]}},
 {'name':'s1','times':1,'match':{'prompt':'probe','step':1,'tools':True},'reply':{'input_tokens':itok,'content':[{'type':'tool_use','name':'Bash','input':{'command':'cat big.txt','description':'show'}}]}},
],'default':{'content':[{'type':'text','text':'done'}]}}
open(H+'/script.json','w').write(json.dumps(sc))
p=subprocess.Popen(['/var/tmp/cc353/f1/est/parity-stub','-log',H+'/log.jsonl','-url-file',H+'/url','-script',H+'/script.json'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
try:
    for i in range(50):
        if os.path.exists(H+'/url') and os.path.getsize(H+'/url'): break
        time.sleep(0.1)
    url=open(H+'/url').read().strip()
    env={'HOME':H,'CLAUDE_CONFIG_DIR':H+'/.claude','PATH':'/usr/bin:/bin','ANTHROPIC_API_KEY':'dummy-key-0000000000','ANTHROPIC_BASE_URL':url,'CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC':'1','HTTPS_PROXY':'http://127.0.0.1:9','NO_PROXY':'127.0.0.1,localhost','DISABLE_AUTOUPDATER':'1','CLAUDE_CODE_AUTO_COMPACT_WINDOW':'100000'}
    out=b''
    try:
        r=subprocess.run(['/home/XXXXXXXXX/.local/share/claude/versions/2.1.'+ver,'-p','probe','--permission-mode','bypassPermissions','--output-format','stream-json','--verbose']+(['--model',os.environ['PROBE_MODEL']] if os.environ.get('PROBE_MODEL') else []),cwd=H+'/proj',env=env,stdin=subprocess.DEVNULL,capture_output=True,timeout=120)
        out=r.stdout
    except subprocess.TimeoutExpired as e:
        out=e.stdout or b''
finally:
    p.terminate(); p.wait()
open(H+'/out.jsonl','wb').write(out)
pre=None
for l in out.decode('utf-8','replace').splitlines():
    try: o=json.loads(l)
    except Exception: continue
    if o.get('type')=='system' and o.get('subtype')=='compact_boundary':
        pre=o.get('compact_metadata')
compact=False; n=0; rl=None
for l in open(H+'/log.jsonl'):
    r=json.loads(l); b=r['body']; b=json.loads(b) if isinstance(b,str) else b
    if r['path']!='/v1/messages': continue
    n+=1
    last=b['messages'][-1]['content']
    lt=last if isinstance(last,str) else ' '.join((x.get('text') or (x.get('content') if isinstance(x.get('content'),str) else json.dumps(x.get('content'))) or '') for x in last)
    if 'CRITICAL: Respond with TEXT ONLY' in lt: compact=True
    for m in b['messages']:
        if isinstance(m['content'],list):
            for x in m['content']:
                if x.get('type')=='tool_result':
                    c=x.get('content'); c=c if isinstance(c,str) else json.dumps(c)
                    if c!='(Bash completed with no output)' and rl is None: rl=len(c); open(H+'/result.txt','w').write(c)
print(json.dumps({'ver':ver,'name':name,'itok':itok,'requests':n,'compact':compact,'meta':pre,'result_chars':rl}))
