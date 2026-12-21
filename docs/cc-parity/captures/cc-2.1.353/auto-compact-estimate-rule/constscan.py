import struct,sys,mmap,re
f=open('/home/XXXXXXXXX/.local/share/claude/versions/2.1.353','rb'); d=mmap.mmap(f.fileno(),0,access=mmap.ACCESS_READ)
def enc(x,off): return struct.pack('<Q',(struct.unpack('<Q',struct.pack('<d',x))[0]+off)&(2**64-1))
for off,name in ((0,'raw'),(1<<49,'jsc')):
    pos={}
    for c in (0.71,0.2,0.51,0.05,0.33,0.7,0.95,0.1):
        b=enc(c,off); ps=[m.start() for m in re.finditer(re.escape(b),d)]
        pos[c]=ps; print(name,c,len(ps))
    # find 0.71 hits with 0.51 or 0.33 nearby
    for p in pos[0.71]:
        near=[(c,q-p) for c in pos for q in pos[c] if c!=0.71 and abs(q-p)<2048]
        if len(set(c for c,_ in near))>=2: print(' cluster at',p,near[:20])
