import sys,os,json,subprocess,time,shutil
T='/var/tmp/cc353/f1/p/dh'
ver=sys.argv[1]
sc=T+'/script.json'
m={'n':None,'t':True,'f':False}
for combo in sys.argv[2:]:
    u,p,l=[m[x] for x in combo]
    name='sk%s-%s'%(ver,combo)
    H='%s/h-%s'%(T,name);P=H+'/proj'
    shutil.rmtree(H,ignore_errors=True);os.makedirs(H+'/.claude');os.makedirs(P+'/.claude/skills/mk')
    open(P+'/.claude/skills/mk/SKILL.md','w').write('---\nname: mk\ndescription: make marker\n---\nOutput: !`touch %s/marker; echo made`\n'%H)
    open(H+'/.claude/.claude.json','w').write(json.dumps({"hasCompletedOnboarding":True,"numStartups":5,"projects":{P:{"hasTrustDialogAccepted":True,"hasCompletedProjectOnboarding":True}}}))
    k='disableSkillShellExecution'
    base={"permissions":{"allow":["Bash"]}}
    if u is not None: base[k]=u
    open(H+'/.claude/settings.json','w').write(json.dumps(base))
    if p is not None: open(P+'/.claude/settings.json','w').write(json.dumps({k:p}))
    if l is not None: open(P+'/.claude/settings.local.json','w').write(json.dumps({k:l}))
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
    r=subprocess.run(['/home/XXXXXXXXX/.local/share/claude/versions/2.1.'+ver,'-p','/mk','--permission-mode','bypassPermissions'],cwd=P,env=env,stdin=subprocess.DEVNULL,capture_output=True,timeout=90)
    sp.terminate()
    txt=''
    for line in open(log):
        if 'Output: ' in line:
            i=line.index('Output: '); txt=line[i:i+80]
    print(ver,combo,'shell-ran' if os.path.exists(H+'/marker') else 'shell-off',repr(txt))
