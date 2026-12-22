import json
T=lambda t,**k:dict(content=[dict(type='text',text=t)],**k)
R=lambda n,m,r,t=0: dict(name=n,match=m,reply=r,**({'times':t} if t else {}))
def ag(bg,**k): return dict(content=[dict(type='tool_use',id='toolu_ag',name='Agent',input=dict(description='do sub',prompt='SUBTASK one',subagent_type='general-purpose',run_in_background=bg,**k))])
def sm(i,msg='AGAIN more',to='AGENTID'): return dict(type='tool_use',id=f'toolu_sm{i}',name='SendMessage',input=dict(to=to,summary='follow up',message=msg))
def dump(n,bg,again,main2=None,later=False,extra=[],first=None):
    m=[]
    m+=extra
    m.append(R('sub-again',dict(prompt='SUBTASK',last='AGAIN'),again))
    m.append(R('sub',dict(prompt='SUBTASK'),first or T('First report.')))
    m.append(R('m0',dict(last='go',tools=True,step=0),ag(bg),1))
    if later: m.append(R('m2',dict(last='later',tools=True),dict(content=main2 or [sm(1)]),1))
    else: m.append(R('m1',dict(prompt='go',tools=True,step=1),dict(content=main2 or [sm(1)]),1))
    json.dump(dict(rules=m,default=T('Hi.')),open(f's-i{n}.json','w'))
A=T('Second report.')
dump('sm1',False,A); dump('sm2',True,A,later=True); dump('sm3',False,A,later=True)
dump('sm4',False,T('Slow report.',delay_ms=60000)); 
dump('sm5',False,dict(status=400,error_type='invalid_request_error',message='bad thing'))
dump('sm6',False,A,main2=[sm(1),sm(2,'AGAIN two')])
dump('sm7',False,dict(content=[dict(type='tool_use',id='toolu_b1',name='Bash',input=dict(command='echo hi',description='x'))]),extra=[R('sub-b',dict(prompt='SUBTASK',last='hi'),T('After bash.'),1)])
dump('sm8',False,T(''))
dump('sm9',True,A,later=True,main2=[sm(1)])
