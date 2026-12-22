import json
def use(n,i=None): return {"content":[{"type":"tool_use","name":n,"input":i or {}}]}
def txt(t): return {"content":[{"type":"text","text":t}]}
A="mcp__osrv__authenticate"; K="mcp__osrv__complete_authentication"
def sc(name,port,modes,args,steps,tui=None):
    rules=[]
    for i,(last,r) in enumerate(steps):
        m={"prompt":"probe os","step":i,"tools":True}
        if last: m["last"]=last
        rules.append({"name":"s%d"%i,"match":m,"reply":r})
    rules.append({"name":"c","match":{"prompt":"probe os","tools":True},"reply":txt("Further answer.")})
    d={"name":name,"description":"MCP sign-in","prompt":"probe os","modes":modes,"args":args,"settings":{"enableAllProjectMcpServers":True},
       "files":{".mcp.json":json.dumps({"mcpServers":{"osrv":{"type":"http","url":"http://127.0.0.1:%d/mcp"%port}}})},"timeout":240,"script":{"rules":rules}}
    if tui: d["tui"]=tui
    json.dump(d,open("sc/%s.json"%name,"w"),indent=1)
def tui(second="Second answer given"):
    return [{"preset":"start"},{"preset":"ask"},{"wait":"Open the link please","timeout":60},{"settle":1000},{"capture":"asked"},
      {"wait":"Choose Yes|Signed in to","timeout":15},{"settle":2500},{"capture":"after"},
      {"type":"second try"},{"key":"Enter"},{"wait":second+"|Do you want","timeout":40},{"settle":2500},{"capture":"second"}]
flow=[(None,use(A)),(None,txt("Open the link please.")),("second try",use("mcp__osrv__hello")),(None,use(A)),(None,txt("Second answer given."))]
p=18941
for n,mode in (("osdef","default"),("osdont","dontAsk"),("osbyp","bypassPermissions"),("osauto","auto"),("osplan","plan")):
    sc(n,p,["tui"],["--permission-mode",mode],flow,tui()); p+=1
bad=[(None,use(A)),(None,use(A)),(None,txt("Open the link please.")),("second try",use(K,{"callback_url":"http://localhost:1/callback?x=1"})),(None,use(K,{"callback_url":"http://localhost:1/callback?code=a&state=b"})),(None,txt("Second answer given."))]
sc("oscomp",18951,["tui"],["--permission-mode","default"],bad,tui())
sc("osp",18952,["stream-json","sdk"],[],[(None,use(A)),(None,use("mcp__osrv__hello")),(None,txt("Done."))])
wait=[{"preset":"start"},{"preset":"ask"},{"wait":"Open the link please|Do you want","timeout":60},{"settle":1000},{"capture":"asked"},{"type":"second try"},{"key":"Enter"},{"wait":"Second answer given|Do you want","timeout":40},{"settle":2500},{"capture":"second"},{"key":"Enter"},{"settle":3000},{"capture":"after"},{"key":"Enter"},{"settle":3000},{"capture":"after2"},{"key":"Enter"},{"settle":4000},{"capture":"after3"}]
comp=[(None,use(A)),(None,txt("Open the link please.")),("second try",use(K,{"callback_url":"http://localhost:1/callback?x=1"})),(None,use(K,{"callback_url":"http://localhost:1/callback?code=a&state=b"})),(None,use(K,{"callback_url":"@@CALLBACK@@"})),(None,txt("Second answer given."))]
import copy
sc("oswcomp",18953,["tui"],["--permission-mode","default"],comp,wait)
sc("oswdont",18954,["tui"],["--permission-mode","dontAsk"],comp,wait)
sc("osden",18955,["tui"],["--permission-mode","default"],flow,tui())
yes=[{"preset":"start"},{"preset":"ask"},{"wait":"Open the link please|Do you want","timeout":60},{"settle":1000},{"capture":"asked"},{"type":"second try"},{"key":"Enter"},{"wait":"Second answer given|Do you want","timeout":40},{"settle":2500},{"capture":"second"},{"key":"Down"},{"key":"Enter"},{"settle":6000},{"capture":"after"}]
one=[(None,use(A)),(None,txt("Open the link please.")),("second try",use(K,{"callback_url":"@@CALLBACK@@"})),(None,txt("Second answer given."))]
def var(n,port,args,script=one,settings=None,env=None,t=None):
    sc(n,port,["tui"],args,script,t or yes)
    d=json.load(open("sc/%s.json"%n)); d["settings"].update(settings or {})
    if env: d["env"]=env
    json.dump(d,open("sc/%s.json"%n,"w"),indent=1)
D=["--permission-mode","default"]
var("oxyes",18961,D)
var("oxbyp",18962,["--permission-mode","bypassPermissions"],settings={"skipDangerousModePermissionPrompt":True})
var("oxauto",18963,["--permission-mode","auto"])
var("oxallow",18964,D,settings={"permissions":{"allow":["mcp__osrv","mcp__osrv__complete_authentication"]}})
var("oxdip",18965,D,settings={"permissions":{"denyInsteadOfPrompting":True}})
var("oxssh",18966,D,env={"SSH_CONNECTION":"1.2.3.4 5 6.7.8.9 22"})
var("oxsshd",18967,["--permission-mode","dontAsk"],env={"SSH_CONNECTION":"1.2.3.4 5 6.7.8.9 22"})
var("oxplan",18968,["--permission-mode","plan"])
d=json.load(open("sc/osp.json")); d["modes"]=["sdk"]; d["name"]="osdk"; d["args"]=["--permission-prompt-tool","stdio"]
d["sdk"]=[{"answer":"can_use_tool","response":{"behavior":"allow","updatedInput":"{{input}}"}},{"send":{"type":"control_request","request_id":"init","request":{"subtype":"initialize"}}},{"wait":"\"request_id\":\"init\""},{"send":{"type":"user","message":{"role":"user","content":"probe os"}}},{"wait":"\"type\":\"result\""}]
json.dump(d,open("sc/osdk.json","w"),indent=1)
