import json,sys,re
log=sys.argv[1]
best={}
order=[]
for line in open(log):
    try: d=json.loads(line)
    except Exception: continue
    body=d.get('body') or d.get('request') or d
    if isinstance(body,str):
        try: body=json.loads(body)
        except Exception: continue
    if not isinstance(body,dict) or 'messages' not in body: continue
    txt=json.dumps(body.get('messages'))
    m=re.search(r'hi style \[([^\]]*)\]', txt)
    if not m: continue
    k=m.group(1)
    if k not in best: order.append(k)
    if k not in best or len(body.get('tools') or [])>=len(best[k].get('tools') or []): best[k]=body
for k in order:
    body=best[k]
    sysv=body.get('system')
    blocks=[b.get('text','') for b in sysv] if isinstance(sysv,list) else [sysv or '']
    full='\n'.join(blocks)
    msgs=[]
    for mm in body['messages']:
        c=mm.get('content')
        if isinstance(c,str): msgs.append(c)
        else: msgs += [str(x.get('text','')) for x in c]
    mt='\n'.join(msgs)
    intro=[l for l in full.split('\n') if l.startswith('You are ')][:1]
    heads=[l for l in full.split('\n') if l.startswith('# ')]
    def where(pat):
        out=[]
        if re.search(pat, full): out.append('system')
        if re.search(pat, mt): out.append('messages')
        return '+'.join(out) or '-'
    i=mt.find('# Output Style'); j=full.find('# Output Style')
    seg=(mt[i:i+90] if i>=0 else full[j:j+90] if j>=0 else '').replace('\n','\\n')
    print(k, '| intro:', (intro[0][:60] if intro else '-'), '| style head in', where(r'# Output Style'), '| bodies', sorted(set(re.findall(r'[A-Z-]+-BODY', full+mt))), 'in', where(r'-BODY'), '| heads', len(heads), '| seg', seg)
