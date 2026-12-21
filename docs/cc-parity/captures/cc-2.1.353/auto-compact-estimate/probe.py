import json,sys,subprocess,os
# usage: ac.py VER KIND SIZE  -> prints whether compaction request was seen
ver,kind,size=sys.argv[1],sys.argv[2],int(sys.argv[3])
T='/var/tmp/cc353/t353b'; name='ac%s%s%d'%(ver,kind,size)
H='%s/ph-%s'%(T,name)
subprocess.run(['rm','-rf',H]); os.makedirs(H+'/.claude'); os.makedirs(H+'/proj')
unit={'ascii':'the quick brown fox jumps over the lazy dog and keeps running. ',
      'code':'for (let i = 0; i < n; i++) { if (a[i] !== b[i]) { return x[i]?.y ?? {k: [1,2,3]}; } }\n',
      'cjk':'これは日本語のテキストです。漢字とかなが混ざっています。',
      'cyr':'Съешь же ещё этих мягких французских булок, да выпей чаю. ',
      'a':'a','word':'hello ','punct':'{}();','dig':'1234567890','han':'漢字','kana':'ひらがな','cyrl':'булок','nl':'ab\n','sym':'=','mix':'x=1;','accent':'é','emoji':'😀','up':'HELLO ','camel':'getUserName ','the':'the ','rare':'zqxj ','a5':'aaaaa ','hello0':'hello','Hello':'Hello ','hellonl':'hello\n','abc':'a b c ','alpha':'abcdefghij','sent':'The quick brown fox jumps over the lazy dog. ','json':'{"name": "value", "count": 42},\n','path':'/usr/local/lib/python3/site-packages/foo.py\n','hangul':'한글','ind':'    return x\n','go':'if err != nil {\n\treturn nil, err\n}\n','es':'El rápido zorro marrón salta sobre el perro perezoso. ','sp4':'a    '}[kind]
s=''
while len(s.encode())<size: s+=unit
b=s.encode()[:size]
# cut on char boundary, wrap into lines of ~200 bytes
txt=b.decode('utf-8','ignore')
open(H+'/proj/big.txt','w').write(txt)
open(H+'/.claude/.claude.json','w').write('{"hasCompletedOnboarding":true}')
sc={'rules':[
 {'name':'s0','match':{'prompt':'probe','step':0,'tools':True},'reply':{'content':[{'type':'tool_use','name':'Bash','input':{'command':'true','description':'noop'}}]}},
 {'name':'s1','match':{'prompt':'probe','step':1,'tools':True},'reply':{'input_tokens':64000,'content':[{'type':'tool_use','name':'Bash','input':{'command':'cat big.txt','description':'show'}}]}},
 {'name':'s2','match':{'prompt':'probe','step':2,'tools':True},'reply':{'content':[{'type':'text','text':'done'}]}}]}
open('%s/%s.json'%(T,name),'w').write(json.dumps(sc))
for f in ('.jsonl','.url'):
    try: os.remove('%s/%s%s'%(T,name,f))
    except OSError: pass
import time
p=subprocess.Popen([T+'/parity-stub','-log','%s/%s.jsonl'%(T,name),'-url-file','%s/%s.url'%(T,name),'-script','%s/%s.json'%(T,name)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
for i in range(30):
    if os.path.exists('%s/%s.url'%(T,name)) and os.path.getsize('%s/%s.url'%(T,name)): break
    time.sleep(0.2)
url=open('%s/%s.url'%(T,name)).read().strip()
env={'HOME':H,'CLAUDE_CONFIG_DIR':H+'/.claude','PATH':'/usr/bin:/bin','ANTHROPIC_API_KEY':'dummy-key-0000000000','ANTHROPIC_BASE_URL':url,'CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC':'1','HTTPS_PROXY':'http://127.0.0.1:9','NO_PROXY':'127.0.0.1,localhost','DISABLE_AUTOUPDATER':'1','CLAUDE_CODE_AUTO_COMPACT_WINDOW':'100000'}
try:
    subprocess.run(['/home/XXXXXXXXX/.local/share/claude/versions/2.1.'+ver,'-p','probe','--permission-mode','bypassPermissions'],cwd=H+'/proj',env=env,stdin=subprocess.DEVNULL,capture_output=True,timeout=90)
except subprocess.TimeoutExpired: pass
p.terminate()
compact=False; readlen=None; n=0
for l in open('%s/%s.jsonl'%(T,name)):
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
                    if len(c)>500: readlen=len(c)
print(ver,kind,size,'requests',n,'compact',compact,'result_chars',readlen)
