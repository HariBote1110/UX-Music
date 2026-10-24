#!/usr/bin/env python3
import pathlib,subprocess,os,shutil,json
R=pathlib.Path(__file__).resolve().parents[1]
env=dict(os.environ,TMPDIR=str(R/'tmp'),GOTMPDIR=str(R/'tmp'),GOCACHE=str(R/'cache/build'),GOMODCACHE=str(R/'cache/modules'),GOFLAGS='-mod=mod',GOPROXY='off',CGO_ENABLED='1')
def cmd(args):return subprocess.check_output(list(map(str,args)),cwd=R/'tools',env=env,text=True,timeout=60)
cmd(['go','build','-o',R/'tools/bin/numbers','./numbers']);r={}
for name,ext in [('flac','flac'),('vorbis','ogg'),('opus','opus')]:
 r[name]=[]
 for i in range(6):
  p=R/'generated'/f'numbers-{name}-{i}.{ext}';shutil.copyfile(R/'generated'/f'round-{name}-{i}.{ext}',p);row=json.loads(cmd([R/'tools/bin/numbers',p]));row['ffprobe']=json.loads(cmd(['/opt/homebrew/bin/ffprobe','-v','error','-show_format','-show_streams','-of','json',p]));r[name].append(row)
(R/'results/numbers.json').write_text(json.dumps(r,ensure_ascii=False,indent=2))
