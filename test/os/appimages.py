# Downloads images (amd64) as a registry has them: blobs by checksum, and a list of names.
import re,json,urllib.request,urllib.error,sys,os,hashlib,threading,concurrent.futures as c
D=sys.argv[1]; tags={}; lock=threading.Lock()
TYPES=', '.join('application/vnd.'+x for x in('oci.image.index.v1+json','docker.distribution.manifest.list.v2+json','oci.image.manifest.v1+json','docker.distribution.manifest.v2+json'))
def one(img):
    r,tag=img.rsplit(':',1); p=r.split('/'); host='registry-1.docker.io'
    if '.' in p[0]: host=p.pop(0)
    n='/'.join(p); n='library/'+n if '/' not in n else n; head={}
    def get(path,out=None):
        for k in range(8):
            try:
                q=urllib.request.Request(f'https://{host}/v2/{n}/{path}',headers={'User-Agent':'curl/8','Accept':TYPES}); [q.add_unredirected_header(a,b) for a,b in head.items()]
                with urllib.request.urlopen(q,timeout=60) as f:
                    if out is None: return f.read(),f.headers
                    h=hashlib.sha256()
                    with open(out,'wb') as o:
                        while b:=f.read(1<<20): h.update(b); o.write(b)
                    return h.hexdigest(),None
            except urllib.error.HTTPError as e:
                if e.code!=401: 
                    if k==7: raise
                    continue
                a=dict(re.findall(r'(\w+)="([^"]*)"',e.headers['WWW-Authenticate'])); t=json.load(urllib.request.urlopen(a['realm']+f"?service={a.get('service','')}&scope=repository:{n}:pull",timeout=30)); head['Authorization']='Bearer '+(t.get('token') or t['access_token'])
            except OSError:
                if k==7: raise
    def keep(b,kind):
        d=hashlib.sha256(b).hexdigest(); open(f'{D}/blobs/{d}','wb').write(b); open(f'{D}/blobs/{d}.type','w').write(kind); return 'sha256:'+d
    b,h=get('manifests/'+tag); j=json.loads(b)
    if 'manifests' in j:
        d=next(x['digest'] for x in j['manifests'] if x['platform'].get('architecture')=='amd64' and x['platform'].get('os')=='linux'); b,h=get('manifests/'+d); assert 'sha256:'+hashlib.sha256(b).hexdigest()==d; j=json.loads(b)
    dg=keep(b,h['Content-Type'])
    for l in [j['config']]+j['layers']:
        d=l['digest'].split(':')[1]; f=f'{D}/blobs/{d}'
        if os.path.exists(f) and os.path.getsize(f)==l['size']: continue
        t=f+'.part%d'%threading.get_ident(); x,_=get('blobs/'+l['digest'],t); assert x==d,img; os.replace(t,f)
    with lock: tags[f'{host}/{n}:{tag}']=dg; json.dump(tags,open(D+'/tags.json','w'),indent=1)
    return img
with c.ThreadPoolExecutor(4) as e:
    for f in c.as_completed({e.submit(one,i.strip()):i for i in sys.stdin if i.strip()}):
        try: print('got',f.result(),flush=True)
        except Exception as x: print('FAILED',repr(x)[:200],flush=True)
print('DONE',len(tags),flush=True)
