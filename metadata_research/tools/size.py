#!/usr/bin/env python3
import pathlib,os,subprocess,json
R=pathlib.Path(__file__).resolve().parents[1]
env=dict(os.environ,TMPDIR=str(R/'tmp'),GOTMPDIR=str(R/'tmp'),GOCACHE=str(R/'cache/build'),GOMODCACHE=str(R/'cache/modules'),GOFLAGS='-mod=mod',GOPROXY='off',CGO_ENABLED='1')
r={}
for name,args in [('baseline',['-tags','baseline']),('taglib',[])]:
 p=R/'tools/bin'/('size-'+name);subprocess.run(['go','build',*args,'-o',str(p),'./sizecontrol'],cwd=R/'tools',env=env,check=True);r[name+'_bytes']=p.stat().st_size
r['delta_bytes']=r['taglib_bytes']-r['baseline_bytes'];(R/'results/size-control.json').write_text(json.dumps(r,indent=2));print(r)
