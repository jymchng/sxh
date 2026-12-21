#!/usr/bin/env python3
# usage: measure.py VER TEXTS.json [workers]
# TEXTS.json: {"id": "text" | {"text":..., "guess":N}}. For each text finds
# I* = the smallest stub input_tokens at which Claude Code compacts after the
# `cat big.txt` result, and appends {"id","ver","text","sent","M"} to
# results.jsonl, where M = 67000 - I* (= estimate of everything after the
# last reported usage: a constant plus the estimate of the tool result).
import json,sys,subprocess,os,concurrent.futures as cf,threading
ver=sys.argv[1]; texts=json.load(open(sys.argv[2])); workers=int(sys.argv[3]) if len(sys.argv)>3 else 10
B='/var/tmp/cc353/f1/est'; lock=threading.Lock()
done=set()
if os.path.exists(B+'/results.jsonl'):
    for l in open(B+'/results.jsonl'):
        r=json.loads(l); done.add((r['ver'],r['id']))
def run(i,name,text,itok,model=None):
    tf='%s/runs/in-%s.txt'%(B,name); open(tf,'w',encoding='utf-8').write(text)
    for attempt in range(3):
        o=subprocess.run(['python3',B+'/scripts/probe.py',ver,name,tf,str(itok)],capture_output=True,text=True,env=dict(os.environ,PROBE_MODEL=model or ''))
        try:
            r=json.loads(o.stdout.strip().splitlines()[-1])
            if r['result_chars'] is not None and r['requests']>=3: return r['compact']
        except Exception: pass
    raise RuntimeError('probe failed %s %s'%(name,o.stdout[-300:]+o.stderr[-300:]))
def measure(item):
    i,(tid,spec)=item
    if (ver,tid) in done: return
    text=spec if isinstance(spec,str) else spec['text']
    guess=None if isinstance(spec,str) else spec.get('guess')
    if guess is None: guess=len(text.encode('utf-16-le'))//2//2+70
    name='%s-%d-%d'%(ver,os.getpid(),i)
    # M: compaction iff itok >= 67000-M. f(m)= compacts at itok=67000-m ; true iff m<=M... find largest m with f true
    model=None if isinstance(spec,str) else spec.get('model')
    f=lambda m: run(i,name,text,67000-m,model)
    lo=hi=None; step=8; m=max(guess,1)
    if f(m):
        lo=m
        while True:
            m2=lo+step
            if f(m2): lo=m2; step*=4
            else: hi=m2; break
    else:
        hi=m
        while True:
            m2=max(hi-step,0)
            if m2==0 or f(m2): lo=m2; break
            hi=m2; step*=4
    while hi-lo>1:
        mid=(lo+hi)//2
        if f(mid): lo=mid
        else: hi=mid
    sent=open('%s/runs/h-%s/result.txt'%(B,name),encoding='utf-8').read()
    with lock:
        open(B+'/results.jsonl','a').write(json.dumps({'id':tid,'ver':ver,'text':text,'sent':sent,'M':lo},ensure_ascii=False)+'\n')
        print(tid,lo,len(sent),flush=True)
    subprocess.run(['rm','-rf','%s/runs/h-%s'%(B,name),'%s/runs/in-%s.txt'%(B,name)])
with cf.ThreadPoolExecutor(workers) as ex:
    for r in ex.map(measure,enumerate(texts.items())): pass
