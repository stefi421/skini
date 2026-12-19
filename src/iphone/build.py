import base64,zlib,os
W=os.path.join(os.path.dirname(os.path.abspath(__file__)),"..","windows","web")
d={n:base64.b64encode(zlib.compress(open(os.path.join(W,n),"rb").read(),9)).decode() for n in ("index.html","app.js","app.css","icon.svg","sg.woff2","sgx.woff2","qr.js")}
d["qr.js"]=base64.b64encode(zlib.compress(b"")).decode()
s=open("skini_src.py").read(); m="WEB = {}  # @@WEB@@"; assert m in s
open(os.path.join("..","..","docs","skini.py"),"w").write(s.replace(m,"WEB = {\n"+"".join(f"    {k!r}: {v!r},\n" for k,v in d.items())+"}"))
print("ok")
