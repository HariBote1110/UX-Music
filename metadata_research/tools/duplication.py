#!/usr/bin/env python3
"""production の関数を読み取り、独立型へ置換した研究用プローブを生成する。"""
import pathlib,subprocess,os,json,hashlib
R=pathlib.Path(__file__).resolve().parents[1]; repo=R.parent
source=(repo/'server/app_scanner.go').read_text()
def extract(name):
 start=source.index('func '+name+'('); end=source.find('\nfunc ',start+1)
 return source[start:end if end>=0 else len(source)]
functions='\n'.join(extract(n) for n in ['importSongsToLibrary','sortSongsForLibrary','compareSortText','compareSortOrdinal','sortOrdinalValue','sanitiseFileName','copyFile','mergeScannedSong','firstNonEmpty'])
functions=functions.replace('scanner.Song','Song').replace('uuid.NewString()','newID()')
prefix='''package main
import("os";"fmt";"io";"path/filepath";"sort";"strings";"encoding/json";"go.senan.xyz/taglib";"github.com/dhowden/tag")
type Song struct { ID,Path,Title,Artist,Album,AlbumArtist,Genre,FileType string; Year,TrackNumber,DiscNumber,SampleRate,BitDepth int; Duration float64; FileSize int64; Artwork interface{} }
var serial int
func newID() string { serial++; return fmt.Sprintf("id-%d",serial) }
func samePath(a,b string) bool { aa,e:=filepath.Abs(a); bb,f:=filepath.Abs(b); if e!=nil||f!=nil{return filepath.Clean(a)==filepath.Clean(b)};return filepath.Clean(aa)==filepath.Clean(bb) }
func check(e error){if e!=nil{panic(e)}}
func scan(p string) Song {f,e:=os.Open(p);check(e);defer f.Close();m,e:=tag.ReadFrom(f);check(e);return Song{ID:p,Path:p,Title:m.Title(),Album:m.Album(),AlbumArtist:m.AlbumArtist(),Artist:m.Artist()} }
'''
# The merge loop is copied from ScanLibrary, excluding store and event side effects.
loop=source[source.index('\texistingPathIndex :='):source.index('\n\t_ = store.Instance.Save')].replace('scanner.Song','Song').replace('scanResult.Songs','scanned')
main='''
func merge(existingSongs []interface{},scanned []Song) ([]interface{},int) {
'''+loop+'''
 return existingSongs,len(newSongs)
}
func main(){root:=os.Args[1];seed:=os.Args[2];results:=[]map[string]interface{}{}
 for _,mode:=range []string{"library-title","library-album","library-albumartist","external-original","external-edited"} {for run:=0;run<6;run++ {
 dir:=filepath.Join(root,fmt.Sprintf("%s-%d",mode,run));check(os.RemoveAll(dir));check(os.MkdirAll(dir,0700));ext:=filepath.Join(dir,"source.flac");check(copyFile(seed,ext));check(taglib.WriteTags(ext,map[string][]string{"TITLE":{"旧曲"},"ARTIST":{"旧歌手"},"ALBUMARTIST":{"旧代表"},"ALBUM":{"旧アルバム"}},0));lib:=filepath.Join(dir,"library");first:=importSongsToLibrary([]Song{scan(ext)},lib)[0]
 existing:=[]interface{}{map[string]interface{}{"id":first.ID,"path":first.Path,"title":"旧曲","album":"旧アルバム","albumartist":"旧代表"}}
 field:="TITLE";if mode=="library-album"||strings.HasPrefix(mode,"external"){field="ALBUM"};if mode=="library-albumartist"{field="ALBUMARTIST"}
 check(taglib.WriteTags(first.Path,map[string][]string{field:{"変更済み"}},0))
 key:=map[string]string{"TITLE":"title","ALBUM":"album","ALBUMARTIST":"albumartist"}[field];existing[0].(map[string]interface{})[key]="変更済み"
 input:=first.Path;if strings.HasPrefix(mode,"external"){input=ext};if mode=="external-edited"{check(taglib.WriteTags(ext,map[string][]string{field:{"変更済み"}},0))}
 scanned:=importSongsToLibrary([]Song{scan(input)},lib);merged,added:=merge(existing,scanned)
 results=append(results,map[string]interface{}{"case":mode,"run":run,"entries":len(merged),"added":added,"original_path":first.Path,"imported_path":scanned[0].Path,"original_id":first.ID,"retained_id":merged[0].(map[string]interface{})["id"],"retained_album":merged[0].(map[string]interface{})["album"]})
 }};check(json.NewEncoder(os.Stdout).Encode(results)) }
'''
file=R/'generated/dup.go';file.write_text(prefix+functions+main)
env=dict(os.environ,TMPDIR=str(R/'tmp'),GOTMPDIR=str(R/'tmp'),GOCACHE=str(R/'cache/build'),GOMODCACHE=str(R/'cache/modules'),GOFLAGS='-mod=mod',GOPROXY='off',CGO_ENABLED='1')
p=subprocess.run(['go','run',str(file),str(R/'generated/duplication'),str(R/'generated/flac.flac')],cwd=R/'tools',env=env,capture_output=True,text=True,timeout=180)
if p.returncode: raise RuntimeError(p.stderr)
(R/'results/duplication.json').write_text(json.dumps({'source_sha256':hashlib.sha256(source.encode()).hexdigest(),'results':json.loads(p.stdout)},ensure_ascii=False,indent=2))
print(p.stdout)
