from PIL import Image
import struct,zlib,io,random
random.seed(1)
im=Image.new('RGB',(64,48)); im.putdata([(random.randrange(256),)*3 for _ in range(64*48)])
def enc(f,**k):
    b=io.BytesIO(); im.save(b,f,**k); return b.getvalue()
png=enc('PNG'); w=lambda n,b: open('img/'+n,'wb').write(b)
w('good.png',png); w('trunc.png',png[:len(png)//2])
im2=im.transpose(1); b=io.BytesIO(); im2.save(b,'PNG'); w('good2.png',b.getvalue())
w('hdr.png',png[:33]); w('sig.png',png[:8])
c=bytearray(png); 
for i in range(60,200): c[i]^=0x55
w('corrupt.png',bytes(c))
c=bytearray(png); c[-20]^=0xff; w('crc.png',bytes(c))
w('noiend.png',png[:-12])
def z(wd,h):
    d=b'IHDR'+struct.pack('>IIBBBBB',wd,h,8,2,0,0,0); return png[:8]+struct.pack('>I',13)+d+struct.pack('>I',zlib.crc32(d))+png[33:]
w('zero.png',z(0,48)); w('text.png',b'hello, not a picture\n'); w('empty.png',b'')
j=enc('JPEG'); w('good.jpg',j); w('trunc.jpg',j[:len(j)//2]); w('hdr.jpg',j[:20]); w('tail.jpg',j[:-40])
g=enc('GIF'); w('good.gif',g); w('trunc.gif',g[:len(g)//2]); p=enc('WEBP',lossless=True); w('good.webp',p); w('trunc.webp',p[:len(p)//2])
w('jpeg-named.png',j)
big=Image.new('RGB',(3000,2500)); bb=io.BytesIO(); big.save(bb,'PNG'); w('big.png',bb.getvalue()); w('bigtrunc.png',bb.getvalue()[:len(bb.getvalue())//2])
from PIL import Image
import struct,zlib,io,random
g=open('img/good.png','rb').read()
w=lambda n,b: open('img/'+n,'wb').write(b)
def chunks(b):
    i=8;o=[]
    while i<len(b):
        n=struct.unpack('>I',b[i:i+4])[0]; o.append((b[i+4:i+8],b[i+8:i+8+n])); i+=12+n
    return o
def ch(t,d,bad=0): return struct.pack('>I',len(d))+t+d+struct.pack('>I',zlib.crc32(t+d)^bad)
C=chunks(g); S=g[:8]; ihdr=ch(*C[0]); idat=b''.join(d for t,d in C if t==b'IDAT'); end=ch(b'IEND',b'')
w('a-idatcrc.png',S+ihdr+ch(b'IDAT',idat,1)+end)
w('b-ihdrcrc.png',S+ch(b'IHDR',C[0][1],1)+ch(b'IDAT',idat)+end)
w('c-textcrc.png',S+ihdr+ch(b'tEXt',b'a\0b',1)+ch(b'IDAT',idat)+end)
raw=zlib.decompress(idat)
w('d-short.png',S+ihdr+ch(b'IDAT',zlib.compress(raw[:len(raw)//2]))+end)   # valid zlib, too few rows
w('e-long.png',S+ihdr+ch(b'IDAT',zlib.compress(raw+b'x'*500))+end)
w('f-trail.png',g+b'junk junk')
w('g-noiend4.png',g[:-4])
w('h-filter.png',S+ihdr+ch(b'IDAT',zlib.compress(b'\x09'+raw[1:]))+end)
w('i-noidat.png',S+ihdr+end)
w('j-crit.png',S+ihdr+ch(b'ABCD',b'xx')+ch(b'IDAT',idat)+end)
im=Image.open('img/good.png')
im.convert('P').save('img/k-pal.png'); 
# palette without PLTE
c=chunks(open('img/k-pal.png','rb').read()); w('l-noplte.png',S+b''.join(ch(t,d) for t,d in c if t!=b'PLTE'))
big=Image.effect_noise((2600,2200),40).convert('RGB')
for f,e in (('JPEG','jpg'),('GIF','gif'),('WEBP','webp')):
    b=io.BytesIO(); big.save(b,f); b=b.getvalue(); w('m-big.'+e,b); w('n-bigtrunc.'+e,b[:len(b)//2])
z=bytearray(open('img/good.gif','rb').read()); z[6:10]=b'\0\0\x10\0'; w('o-zero.gif',bytes(z))
j=bytearray(open('img/good.jpg','rb').read()); i=j.find(b'\xff\xc0'); j[i+7:i+9]=b'\0\0'; w('p-zero.jpg',bytes(j))
j=bytearray(open('img/good.jpg','rb').read()); 
for k in range(700,1500): j[k]=(j[k]^0x5a)&0x7f
w('q-corrupt.jpg',bytes(j))
w('r-gifhdr.gif',open('img/good.gif','rb').read()[:13])
w('s-webphdr.webp',open('img/good.webp','rb').read()[:30])
exec(open('img2.py').read().split("w('a-idat")[0])
import os
bad=os.urandom(3000)
w('t1-badzlib.png',S+ihdr+ch(b'IDAT',bad)+end)
w('t2-shortzlib.png',S+ihdr+ch(b'IDAT',idat[:len(idat)//2])+end)
c=chunks(open('img/k-pal.png','rb').read()); w('t3-pltecrc.png',S+b''.join(ch(t,d,1 if t==b'PLTE' else 0) for t,d in c))
w('t4-iendcrc.png',S+ihdr+ch(b'IDAT',idat)+ch(b'IEND',b'',1))
w('t5-trailnoend.png',S+ihdr+ch(b'IDAT',idat)+b'junk junk junk junk junk')
w('t6-emptyidat.png',S+ihdr+ch(b'IDAT',b'')+end)
w('t7-twoidat.png',S+ihdr+ch(b'IDAT',idat[:3000])+ch(b'IDAT',idat[3000:])+end)
w('t8-twoidatbad2.png',S+ihdr+ch(b'IDAT',idat[:3000])+ch(b'IDAT',idat[3000:],1)+end)
w('t9-ihdrlate.png',S+ch(b'tEXt',b'a\0b')+ihdr+ch(b'IDAT',idat)+end)
v=bytearray(open('img/good.webp','rb').read()); 
lossy=io.BytesIO(); Image.open('img/good.png').save(lossy,'WEBP'); L=bytearray(lossy.getvalue()); print(L[:32]); w('u1-lossy.webp',bytes(L)); L[26:30]=b'\0\0\0\0'; w('u2-zero.webp',bytes(L))
w('u3-iendlen.png',g[:-8]); w('u4-iendonlylen.png',g[:-9]); w('u5-anctrunc.png',S+ihdr+ch(b'IDAT',idat)+ch(b'tEXt',b'a\0b'*20)[:20])
w('u6-ihdrlen.png',S+struct.pack('>I',12)+ihdr[4:]+ch(b'IDAT',idat)+end)
w('u7-bitdepth.png',S+ch(b'IHDR',struct.pack('>IIBBBBB',64,48,7,9,0,0,0))+ch(b'IDAT',idat)+end)
exec(open('img2.py').read().split("w('a-idat")[0])
w('v1-anctruncbefore.png',S+ihdr+ch(b'tEXt',b'a\0b'*20)[:20])
w('v2-anccrit.png',S+ihdr+ch(b'IDAT',idat)+ch(b'IDAT',idat)[:20])
