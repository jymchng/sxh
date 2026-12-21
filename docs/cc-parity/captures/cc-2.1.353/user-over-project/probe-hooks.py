import sys,os,json,subprocess,time,shutil,itertools
from concurrent.futures import ThreadPoolExecutor
T='/var/tmp/cc353/f1/p/dh'
ver=sys.argv[1]; key=sys.argv[2]  # disableAllHooks
sc=T+'/script.json'
json.dump({"rules":[],"default":{"content":[{"type":"text","text":"ok"}]}},open(sc,'w'))
vals=[None,True,False]
def run(combo):
    u,p,l,f=combo
    name='%s-%s'%(ver,''.join({None:'n',True:'t',False:'f'}[x] for x in combo))
    H='%s/h-%s'%(T,name);P=H+'/proj'
    shutil.rmtree(H,ignore_errors=True);os.makedirs(H+'/.claude');os.makedirs(P+'/.claude')
    open(H+'/.claude/.claude.json','w').write(json.dumps({"hasCompletedOnboarding":True,"numStartups":5,"projects":{P:{"hasTrustDialogAccepted":True,"hasCompletedProjectOnboarding":True}}}))
    hook={"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"touch "+H+"/marker"}]}]}}
    def st(v,extra=None):
        d=dict(extra or {})
        if v is not None: d[key]=v
        return json.dumps(d)
    open(H+'/.claude/settings.json','w').write(st(u,hook))
    if p is not None: open(P+'/.claude/settings.json','w').write(st(p))
    if l is not None: open(P+'/.claude/settings.local.json','w').write(st(l))
    log='%s/%s.jsonl'%(T,name);uf='%s/%s.url'%(T,name)
    for x in (log,uf):
        try: os.remove(x)
        except OSError: pass
    sp=subprocess.Popen(['/var/tmp/cc353/f1/bin/parity-stub','-log',log,'-url-file',uf,'-script',sc],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    for i in range(50):
        if os.path.exists(uf) and os.path.getsize(uf): break
        time.sleep(0.2)
    url=open(uf).read().strip()
    env={'PATH':'/usr/bin:/bin','HOME':H,'CLAUDE_CONFIG_DIR':H+'/.claude','ANTHROPIC_BASE_URL':url,'ANTHROPIC_API_KEY':'sk-ant-dummy','CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC':'1','DISABLE_AUTOUPDATER':'1','HTTPS_PROXY':'http://127.0.0.1:9','NO_PROXY':'127.0.0.1,localhost'}
    args=['/home/XXXXXXXXX/.local/share/claude/versions/2.1.'+ver,'-p','hi']
    if f is not None: args+=['--settings',st(f)]
    try: r=subprocess.run(args,cwd=P,env=env,stdin=subprocess.DEVNULL,capture_output=True,timeout=90); out=r.stdout.decode()[:40].strip()
    except subprocess.TimeoutExpired: out='TIMEOUT'
    sp.terminate()
    ran=os.path.exists(H+'/marker')
    shutil.rmtree(H,ignore_errors=True)
    return name,ran,out
combos=list(itertools.product(vals,repeat=4))
with ThreadPoolExecutor(8) as ex:
    for name,ran,out in ex.map(run,combos): print(name,'hook-ran' if ran else 'hook-off',repr(out),flush=True)
