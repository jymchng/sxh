# Decodes the estimator's constant table from the Claude Code binary:
# serialized arrays (int32 pairs tagged 0xfffe, doubles, pointer arrays) and
# small objects, found by scanning for the double 0.71 next to 0.2 and 0.46.
import struct,mmap,sys
f=open(sys.argv[1],'rb'); d=mmap.mmap(f.fileno(),0,access=mmap.ACCESS_READ)
pat=struct.pack('<3d',0.2,0.46,0.71); p=d.find(pat)+16
base=p-248-226348
lo=int(sys.argv[2]) if len(sys.argv)>2 else 226172; hi=int(sys.argv[3]) if len(sys.argv)>3 else 228392
q=base+lo
def u64(o): return struct.unpack('<Q',d[o:o+8])[0]
while q<base+hi:
    n,t=struct.unpack('<II',d[q:q+8]); n2=struct.unpack('<I',d[q+8:q+12])[0]
    rel=q-base
    if t==0x0828 and n==n2 and n<1000:
        vals=[u64(q+16+8*i) for i in range(n)]
        print(rel,'ints',[hex(v&0xffffffff) if v>>48==0xfffe else 'raw%x'%v for v in vals]); q+=16+8*n
    elif t==0x0838 and n==n2 and n<1000:
        print(rel,'doubles',[struct.unpack('<d',d[q+16+8*i:q+24+8*i])[0] for i in range(n)]); q+=16+8*n
    elif t==0x48 and n==n2 and n<1000:
        print(rel,'ptrs',[u64(q+16+8*i) for i in range(n)]); q+=16+8*n
    else:
        print(rel,'?',d[q:q+8].hex(),u64(q)); q+=8
