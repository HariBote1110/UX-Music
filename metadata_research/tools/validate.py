#!/usr/bin/env python3
"""生データと既知の制限が結論と一致するか照合する。"""
import pathlib,json,hashlib,statistics
R=pathlib.Path(__file__).resolve().parents[1]
def load(n):return json.loads((R/'results'/(n+'.json')).read_text())
checks=0
def check(ok):
 global checks
 assert ok
 checks+=1
rounds=load('roundtrip')
for name,runs in rounds.items():
 check(len(runs)==6)
 for x in runs[1:]:
  a=x['after'];t=a['taglib'];check(x['audio_before']==x['audio_after']);check(t['UX_CUSTOM']==['保持する日本語']);check(t['REPLAYGAIN_TRACK_GAIN']==['-7.23 dB']);check(t['ARTIST']==['歌手一','歌手二']);check(a['image_bytes']==121)
  tags=dict(x['ffprobe']['format'].get('tags',{}))
  for stream in x['ffprobe']['streams']:
   if stream.get('codec_type')=='audio':tags.update(stream.get('tags',{}))
  tags={k.lower():v for k,v in tags.items()};check(tags.get('title')=='日本語の曲');check(tags.get('ux_custom')=='保持する日本語')
  if name=='wav':check(a['dhowden_error']=='no tags found')
  else:
   d=a['dhowden'];check(d['title']=='日本語の曲');check(d['composer']=='日本語作曲者');check(d['image_sha256']==a['image_sha256']);check(d['year']==2024)
for name,runs in load('supplement').items():
 for x in runs[1:]:
  if name!='wav':check(x['before']['artist']=='歌手一 / 歌手二')
for name,runs in load('numbers').items():
 for x in runs[1:]:check([x[k]for k in ['track','track_total','disc','disc_total']]==[3,12,2,4])
for name,modes in load('deletion').items():
 for mode,runs in modes.items():
  check(len(runs)==6)
  for x in runs[1:]:
   d=x['deleted']
   if mode=='title':check('TITLE'not in d['tags'])
   if mode=='composer':check('COMPOSER'not in d['tags'])
   if mode=='image':check(d['image_bytes']==0)
   if name in ['aac','alac']and mode=='image':check('invalid encoding'in d['dhowden_error'])
   elif name!='wav':check(d['dhowden_error']=='<nil>')
for x in load('safe')[1:]:check(x['old_fd_unchanged']and x['new_bytes_different']and x['read_loops']>0)
for x in load('fs')[1:]:check(x['exit_code']==0);check(json.loads(x['stdout'])['old_fd_unchanged'])
for x in load('concurrent')[1:]:check(x['failures']==[]and x['calls']==160)
check(load('race')[0]['failures']==[])
for name,rows in load('corrupt').items():
 check(len(rows)==18)
 for row in rows[3:]:check('panic'not in row and 'timeout_seconds'not in row)
check(load('c-archive')['runs'][1:]==['Probe=0\n']*5)
d=load('duplication');check(d['source_sha256']==hashlib.sha256((R.parent/'server/app_scanner.go').read_bytes()).hexdigest())
for x in d['results']:
 if x['run']==0:continue
 check(x['entries']==(2 if x['case']in ['library-album','library-albumartist','external-edited']else 1));check(x['retained_id']==x['original_id'])
for kind,runs in load('cost').items():
 check(len(runs)==6)
 for rows in runs:
  check(len([x for x in rows if 'stage'in x])==5)
  times=next(x['subsequent_ms']for x in rows if 'subsequent_ms'in x);check(len(times)==100)
size=load('size-control');check(size['delta_bytes']==size['taglib_bytes']-size['baseline_bytes'] and size['delta_bytes']>0)
for name in ['roundtrip','cost','safe-replace','c-archive','concurrency-corruption','reimport-duplication','go-taglib-verdict']:
 text=(R/'notes'/(name+'.md')).read_text()
 for section in ['目的／仮説','環境','手順','結果','結論','次の一手／未検証']:check('## '+section in text)
print(f'照合成功: {checks} 項目。既知の失敗も期待値として確認。')
