import json,hashlib,itertools
S1="export const meta = {name: 'probe', description: 'Probe run'}\nreturn 1"
cases=[(None,"718038380251256eaf6f0bc1ef7b2cf40373a73defe6b94b29863954656708b3"),("x","f41ff466e611492c0f6cfa39736c086b4b124b54faea555a8be86338385a9b0d"),({"a":1},"f2c992e0a1c514b1c2ecd1470fa9956ea1369de7c8af73802b1d14dc7039c0b9"),([1,2],"5d42bcedc999df35d5a82134360128ee5ddf451a6257b47be7cf11085dd5213a")]
H=lambda b: hashlib.sha256(b if isinstance(b,bytes) else b.encode()).hexdigest()
def js(v,sp=False):
    return json.dumps(v,separators=(', ',': ') if sp else (',',':'),ensure_ascii=False)
def argforms(a):
    f={}
    f['json']= 'undefined' if a is None else js(a)
    f['jsonnull']= 'null' if a is None else js(a)
    f['empty']= '' if a is None else js(a)
    f['str']= '' if a is None else (a if isinstance(a,str) else js(a))
    return f
def scriptforms(s):
    return {'raw':s,'sha':H(s),'json':js(s),'trim':s.strip(),'nl':s+'\n','body':s.split('\n',1)[1]}
seps=['','\n','\0',':','|',' ','\n\n','\x1f']
found=[]
for name,(a,t) in [('none',cases[0])]:
    pass
def test(fn):
    return all(fn(a)==t for a,t in cases)
cands={}
for sk in scriptforms(S1):
  for ak in argforms(None):
    for sep in seps:
      for order in (0,1):
        def fn(a,sk=sk,ak=ak,sep=sep,order=order):
            s=scriptforms(S1)[sk]; x=argforms(a)[ak]
            return H(s+sep+x if order==0 else x+sep+s)
        cands[('cat',sk,ak,repr(sep),order)]=fn
# object forms
objs={
 'script,args':lambda a:{"script":S1,**({} if a is None else {"args":a})},
 'args,script':lambda a:{**({} if a is None else {"args":a}),"script":S1},
 'script,argsnull':lambda a:{"script":S1,"args":a},
 'argsnull,script':lambda a:{"args":a,"script":S1},
 'arr':lambda a:[S1,a],
 'arr2':lambda a:[a,S1],
 'argsonly':lambda a:a,
 'argsobj':lambda a:{"args":a},
}
for k,o in objs.items():
  for sp in (False,True):
    cands[('obj',k,sp)]=lambda a,o=o,sp=sp:H(js(o(a),sp))
    cands[('obj-ascii',k,sp)]=lambda a,o=o,sp=sp:H(json.dumps(o(a),separators=(', ',': ') if sp else (',',':')))
for k,fn in cands.items():
    try:
        r=[fn(a)==t for a,t in cases]
    except Exception as e: continue
    if any(r): print(k,r)
print('done',len(cands))
