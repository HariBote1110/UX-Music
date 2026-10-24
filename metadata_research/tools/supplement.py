#!/usr/bin/env python3
import pathlib,os,subprocess,json,shutil
R=pathlib.Path(__file__).resolve().parents[1]
env=dict(os.environ,TMPDIR=str(R/'tmp'),GOTMPDIR=str(R/'tmp'),GOCACHE=str(R/'cache/build'),GOMODCACHE=str(R/'cache/modules'),GOFLAGS='-mod=mod',GOPROXY='off',CGO_ENABLED='1')
def cmd(args,timeout=60):
 p=subprocess.run(list(map(str,args)),cwd=R/'tools',env=env,text=True,capture_output=True,timeout=timeout)
 if p.returncode: raise RuntimeError(p.stderr)
 return p.stdout
cmd(['go','build','-o',R/'tools/bin/compat','./compat'])
results={}
for name,ext in [('mp3','mp3'),('flac','flac'),('aac','m4a'),('alac','m4a'),('vorbis','ogg'),('opus','opus'),('wav','wav')]:
 results[name]=[]
 for i in range(6):
  p=R/'generated'/f'display-{name}-{i}.{ext}';shutil.copyfile(R/'generated'/f'{name}.{ext}',p)
  r=json.loads(cmd([R/'tools/bin/compat',p,R/'generated/cover.png']));r['ffprobe_deleted']=json.loads(cmd(['/opt/homebrew/bin/ffprobe','-v','error','-show_format','-show_streams','-of','json',p]));results[name].append(r)
(R/'results/supplement.json').write_text(json.dumps(results,ensure_ascii=False,indent=2))
fs=[]
for i in range(6):
 directory=R/'generated'/f'別の親 {i}'/'nested';directory.mkdir(parents=True,exist_ok=True);p=directory/'temp-without-extension';shutil.copyfile(R/'generated/flac.flac',p)
 relative=os.path.relpath(p,R/'tools')
 p1=subprocess.run([str(R/'tools/bin/probe'),'safe',relative],cwd=R/'tools',env=env,text=True,capture_output=True,timeout=30)
 fs.append({'relative_path':relative,'exit_code':p1.returncode,'stdout':p1.stdout,'stderr':p1.stderr})
(R/'results/fs.json').write_text(json.dumps(fs,ensure_ascii=False,indent=2))
