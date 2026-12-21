# The rule as recovered: Python reference of Claude Code 2.1.353's estimate.
import json,sys,math
T=16
RANGES=[((0x61,0x7a),'l'),((0x41,0x5a),'u'),((0x30,0x39),'d'),((0x20,0x20),'s'),((9,9),'s'),((10,10),'n'),((13,13),'n'),
 ((0xc0,0x36f),'x1'),((0x1e00,0x1eff),'x1'),((0x370,0x3ff),'gr'),((0x400,0x52f),'cy'),((0x530,0x8ff),'he'),((0x900,0x1dff),'in'),
 ((0x3040,0x30ff),'ka'),((0x3400,0x9fff),'han'),((0xac00,0xd7af),'hg'),((0,0x7f),'p'),((0x80,0xffff),'o')]
W={'l':[.2,.46,.71],'u':[.74,.64,.92],'d':[.15,1.47,.33],'s':[.05,0],'n':[0,1.25],'x1':[1.6,0],'gr':[.74,0],'cy':[.42,0],'he':[.72,0],'in':[.9,0],'ka':[.77,0],'han':[1.07,0],'hg':[1.31,0],
   'p':[.4,.88,.95,.1],'o':[.92,0,.92,.6]}
W_OLD=dict(W,l=[.06,.68,.6],u=[.35,.28,.65],p=[.36,.74,.78,.1])
def cls(o):
    for (a,b),k in RANGES:
        if a<=o<=b: return k
def est_raw(s,mode=1,W=W):
    b=s.encode('utf-16-le'); u=[int.from_bytes(b[i:i+2],'little') for i in range(0,len(b),2)]
    tot=0.0; i=0; n=len(u)
    while i<n:
        k=cls(u[i]); j=i
        while j<n and cls(u[j])==k: j+=1
        L=j-i; w=W[k]
        if mode==0:   # per-character accumulation
            tot+=w[1]
            for q in range(L):
                if len(w)==2 or q<T: tot+=w[0]
                elif len(w)==4 and u[i+q]==u[i+q-1]: tot+=w[3]
                else: tot+=w[2]
        else:         # per-run products
            if len(w)==2: tot+=w[0]*L+w[1]
            else:
                rep=sum(1 for q in range(T,L) if u[i+q]==u[i+q-1]) if len(w)==4 else 0
                tot+=w[1]+w[0]*min(L,T)+w[2]*(max(0,L-T)-rep)+(w[3]*rep if rep else 0)
        i=j
    return tot
def est(s,W=W): return math.floor(est_raw(s,1,W)+.5)
if __name__=='__main__':
    K=10; bad=0
    for l in open('/var/tmp/cc353/f1/est/results.jsonl'):
        r=json.loads(l)
        if r['ver']!='353' or '@' in r['id']: continue
        e=[est_raw(r['sent'],h) for h in (0,1)]
        m=r['M']-K
        ok=[math.floor(x+.5)==m for x in e]
        if not all(ok) or '-v' in sys.argv: print(('OK ' if ok[0] else 'BAD'),r['id'].replace('\n','\\n')[:24].ljust(24),m,['%.4f'%x for x in e],ok)
        bad+=not ok[1]
    print('bad',bad)
