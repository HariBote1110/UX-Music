#!/usr/bin/env python3
"""独立 CLI による再現実験。全書込み先を研究ディレクトリに限定する。"""
import hashlib,json,os,pathlib,platform,shutil,statistics,subprocess,time
ROOT=pathlib.Path(__file__).resolve().parents[1]
REPO=ROOT.parent
GEN=ROOT/'generated'; RESULTS=ROOT/'results'; TOOLS=ROOT/'tools'; BIN=TOOLS/'bin'
for d in [GEN,RESULTS,BIN,ROOT/'tmp',ROOT/'cache/build',ROOT/'cache/modules']: d.mkdir(parents=True,exist_ok=True)
env=dict(os.environ,TMPDIR=str(ROOT/'tmp'),GOTMPDIR=str(ROOT/'tmp'),GOCACHE=str(ROOT/'cache/build'),GOMODCACHE=str(ROOT/'cache/modules'),GOFLAGS='-mod=mod',GOPROXY='off',CGO_ENABLED='1')
# Copy cached modules locally: Go must not write its checksums or lock files to the host cache.
for name in ['go.senan.xyz/taglib@v0.15.0','github.com/dhowden/tag@v0.0.0-20240417053706-3d75831295e8','github.com/tetratelabs/wazero@v1.11.1-0.20260428013916-2bbd517b7633','golang.org/x/sys@v0.43.0']:
 src=pathlib.Path('/Users/yuki/go/pkg/mod')/name; dst=ROOT/'cache/modules'/name
 if not dst.exists(): shutil.copytree(src,dst)
# Use local replacements to avoid network and module-download-cache writes outside this tree.
mod=TOOLS/'go.mod'
text=mod.read_text().split('\n// Local cache')[0]
text+='\n// Local cache\n'
for name in ['go.senan.xyz/taglib@v0.15.0','github.com/dhowden/tag@v0.0.0-20240417053706-3d75831295e8','github.com/tetratelabs/wazero@v1.11.1-0.20260428013916-2bbd517b7633','golang.org/x/sys@v0.43.0']:
 module,version=name.rsplit('@',1); text+=f'replace {module} {version} => ../cache/modules/{name}\n'
mod.write_text(text)
commands=[]
def cmd(argv,cwd=TOOLS,timeout=180,extra=None):
 commands.append({'argv':list(map(str,argv)),'cwd':str(cwd),'environment_overrides':extra or {}})
 (RESULTS/'commands.json').write_text(json.dumps(commands,ensure_ascii=False,indent=2))
 p=subprocess.run(list(map(str,argv)),cwd=cwd,env=env|dict(extra or {}),capture_output=True,text=True,timeout=timeout)
 if p.returncode: raise RuntimeError(f'{argv}: {p.returncode}\n{p.stdout}\n{p.stderr}')
 return p.stdout
info=cmd(['go','version'])+cmd(['sw_vers'])+f'platform={platform.platform()}\nmachine={platform.machine()}\n'+cmd(['/opt/homebrew/bin/ffmpeg','-version'])
(RESULTS/'environment.txt').write_text(info+'\n'+json.dumps({k:env[k] for k in ['TMPDIR','GOTMPDIR','GOCACHE','GOMODCACHE','GOFLAGS','GOPROXY','CGO_ENABLED']},indent=2))
ff='/opt/homebrew/bin/ffmpeg'; fp='/opt/homebrew/bin/ffprobe'
formats={'mp3':('mp3','libmp3lame'),'flac':('flac','flac'),'aac':('m4a','aac'),'alac':('m4a','alac'),'vorbis':('ogg','libvorbis'),'opus':('opus','libopus'),'wav':('wav','pcm_s16le')}
for name,(ext,codec) in formats.items():
 cmd([ff,'-v','error','-y','-f','lavfi','-i','sine=frequency=440:sample_rate=48000:duration=0.4','-c:a',codec,GEN/f'{name}.{ext}'])
cmd([ff,'-v','error','-y','-f','lavfi','-i','color=c=blue:s=32x32','-frames:v','1',GEN/'cover.png'])
cmd(['go','build','-tags','baseline','-o',BIN/'baseline','.'])
# Baseline is measured before even building the taglib probe.
def runjson(args,**kw): return [json.loads(x) for x in cmd(args,**kw).splitlines() if x.strip()]
cost={'baseline':[],'warm':[],'cold':[]}
for i in range(6):
 cost['baseline'].append(runjson([BIN/'baseline','cost',GEN/'flac.flac']))
 (RESULTS/'cost.json').write_text(json.dumps(cost,ensure_ascii=False,indent=2))
 print(f'baseline {i}',flush=True)
cmd(['go','build','-o',BIN/'probe','.'])
for condition in ['warm','cold']:
 for i in range(6):
  local=ROOT/'tmp'/(f'cold-{i}' if condition=='cold' else 'shared')
  if condition=='cold' or i==0:
   if local.exists(): shutil.rmtree(local)
  local.mkdir(exist_ok=True)
  cost[condition].append(runjson([BIN/'probe','cost',GEN/'flac.flac'],extra={'TMPDIR':str(local)}))
  (RESULTS/'cost.json').write_text(json.dumps(cost,ensure_ascii=False,indent=2))
  print(f'{condition} {i}',flush=True)
sizes={p.name:p.stat().st_size for p in [BIN/'baseline',BIN/'probe']}; (RESULTS/'sizes.json').write_text(json.dumps(sizes,indent=2))
rounds={}
def md5(p): return cmd([ff,'-v','error','-i',p,'-map','0:a:0','-f','md5','-']).strip()
for name,(ext,_) in formats.items():
 rounds[name]=[]
 for i in range(6):
  p=GEN/f'round-{name}-{i}.{ext}'; shutil.copyfile(GEN/f'{name}.{ext}',p); before=md5(p)
  result=runjson([BIN/'probe','round',p,GEN/'cover.png'])[0]
  result.update(audio_before=before,audio_after=md5(p),ffprobe=json.loads(cmd([fp,'-v','error','-show_format','-show_streams','-of','json',p])))
  result['custom_marker_in_bytes']='保持する日本語'.encode() in p.read_bytes()
  rounds[name].append(result)
 (RESULTS/'roundtrip.json').write_text(json.dumps(rounds,ensure_ascii=False,indent=2)); print('round',name,flush=True)
safe=[]
for i in range(6):
 p=GEN/f'safe 日本語 {i}.flac'; shutil.copyfile(GEN/'flac.flac',p); safe+=runjson([BIN/'probe','safe',p])
(RESULTS/'safe.json').write_text(json.dumps(safe,ensure_ascii=False,indent=2))
concurrent=[runjson([BIN/'probe','concurrent',GEN/'flac.flac',GEN])[0] for _ in range(6)]
(RESULTS/'concurrent.json').write_text(json.dumps(concurrent,ensure_ascii=False,indent=2))
cmd(['go','build','-race','-o',BIN/'probe-race','.'])
(RESULTS/'race.json').write_text(json.dumps(runjson([BIN/'probe-race','concurrent',GEN/'flac.flac',GEN]),indent=2))
corrupt={}
for name,(ext,_) in formats.items():
 corrupt[name]=[]
 for i in range(6):
  for variant,data in [('truncated',(GEN/f'{name}.{ext}').read_bytes()[:32]),('garbage',b'corrupt\x00'*32),('empty',b'')]:
   p=GEN/f'bad-{name}-{variant}.{ext}'; p.write_bytes(data)
   try: out=runjson([BIN/'probe','corrupt',p],timeout=30)[0]
   except subprocess.TimeoutExpired: out={'timeout_seconds':30}
   corrupt[name].append(dict(run=i,variant=variant,**out))
(RESULTS/'corrupt.json').write_text(json.dumps(corrupt,ensure_ascii=False,indent=2))
cmd(['go','build','-buildmode=c-archive','-o',BIN/'libprobe.a','.'],extra={'GOOS':'darwin','GOARCH':'arm64'})
frameworks=['CoreAudio','CoreFoundation','Foundation','AppKit','MediaPlayer','AudioToolbox','AudioUnit','CoreServices','IOKit','Security']
flags=[x for f in frameworks for x in ['-framework',f]]+['-lresolv']
# The .txt suffix keeps the C harness out of the Go package's C source set.
cmd(['cc','-arch','arm64','-I',BIN,'-x','c',TOOLS/'cmain.c.txt','-x','none',BIN/'libprobe.a','-o',BIN/'cmain']+flags)
cresults=[cmd([BIN/'cmain',GEN/'flac.flac']) for _ in range(6)]
(RESULTS/'c-archive.json').write_text(json.dumps({'runs':cresults,'archive_bytes':(BIN/'libprobe.a').stat().st_size},indent=2))
print('complete',flush=True)
