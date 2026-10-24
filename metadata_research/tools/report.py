#!/usr/bin/env python3
"""測定 JSON から中央値・範囲を再計算し、日本語ノートを生成する。"""
import pathlib,json,statistics as S
R=pathlib.Path(__file__).resolve().parents[1];N=R/'notes';D=R/'results'
def load(n):return json.loads((D/(n+'.json')).read_text())
def spread(xs,d=3):return f'{S.median(xs):.{d}f} ({min(xs):.{d}f}–{max(xs):.{d}f})'
env='''## 環境
- 実測ホスト: darwin/arm64、macOS 26.6.2 (25G83)、Go 1.25.5。CPU 製品名は取得していない。旧メモリ調査の M4／macOS 26.5.2 と同一環境とは仮定しない。
- go.senan.xyz/taglib v0.15.0（同梱 TagLib 2.1.1）、wazero v1.11.1-0.20260428013916-2bbd517b7633、x/sys v0.43.0。
- dhowden/tag v0.0.0-20240417053706-3d75831295e8（主 go.mod と一致）、ffmpeg／ffprobe 8.0.1。
- 環境変数・ツール情報は [environment.txt](../results/environment.txt)。基礎実験の全 argv／cwd は [commands.json](../results/commands.json)。各補足の正確な argv はリンク先 Python スクリプト内にある。
'''
def write(name,title,purpose,commands,procedure,results,verdict,nextstep):
 (N/(name+'.md')).write_text(f'# {title}\n\n## 目的／仮説\n{purpose}\n\n{env}\n実行コマンド（リポジトリルート）:\n```sh\n{commands}\n```\n\n## 手順\n{procedure}\n\n## 結果\n{results}\n\n## 結論\n{verdict}\n\n## 次の一手／未検証\n{nextstep}\n')
r=load('roundtrip');su=load('supplement');nums=load('numbers');dele=load('deletion')
rows=['| 形式 | 曲名 | Artist 複数値 | Album | AlbumArtist | 年 | Genre | Track n/total | Disc n/total | Composer | 表紙 |','|---|---|---|---|---|---|---|---|---|---|---|']
for k,v in r.items():
 if k=='wav':cells=['×']*10
 else:cells=['○','×','○','○','○','○','○'if k in ['mp3','aac','alac']else'× (0/0)','○'if k in ['mp3','aac','alac']else'× (0/0)','○','○']
 rows.append('| '+k+' | '+' | '.join(cells)+' |')
rows+='\n| 形式 | 既存タグ保持 回/回 | デコード MD5 一致 回/回 | 表紙 go-taglib byte | 表紙 dhowden/tag byte |\n|---|---:|---:|---:|---:|'.splitlines()
for k,v in r.items():
 v=v[1:];pres=sum(x['after']['taglib'].get('UX_CUSTOM')==['保持する日本語']and x['after']['taglib'].get('REPLAYGAIN_TRACK_GAIN')==['-7.23 dB'] for x in v);a=v[0]['after'];rows.append(f"| {k} | {pres}/5 | {sum(x['audio_before']==x['audio_after']for x in v)}/5 | {a['image_bytes']} | {a.get('dhowden',{}).get('image_bytes','読取不可')} |")
results='\n'.join(rows)+'''

○／× は基礎実験の入力との完全一致。年は DATE=2024、Track=3/12、Disc=2/4、Artist は配列「歌手一」「歌手二」。各セル 5 回とも同一（ばらつき 0 回）。他の文字列は tagged.go の fields に固定した日本語。画像は 32×32 px PNG、121 byte、go-taglib と dhowden/tag の画像 SHA-256 も一致（WAV を除く）。

- go-taglib 自身は 7 形式すべてで全入力配列を完全に復元した。
- dhowden/tag の Artist は MP3 で `歌手一歌手二`、FLAC／Vorbis／Opus で `歌手二`、m4a で 2 番目の data atom のバイナリまで文字列に混入した。
- ffprobe は全形式でその他の文字列・年・3/12・2/4 と既存カスタムタグを取得。Artist は MP3／m4a／WAV で先頭値のみ、FLAC／Vorbis／Opus で `歌手一;歌手二`。表紙ストリームも確認（詳細 raw JSON）。
- 既存タグは先に WriteTags(opts=0) で REPLAYGAIN_TRACK_GAIN と UX_CUSTOM を追加してから編集した。MP3 の raw で ID3 TXXX、m4a の raw とバイト列で `----/mean=com.apple.iTunes/name=UX_CUSTOM` を確認。任意の未知フレーム全部の保持を証明したわけではない。

| 補足条件 | 成功 回/回 | 結果 |
|---|---:|---|
| 連名を ARTIST 単一値 `歌手一 / 歌手二` に保存 | 各 5/5（WAV 除く） | dhowden/tag で完全一致 |
| FLAC／Vorbis／Opus の番号を整数、総数を TRACKTOTAL／DISCTOTAL に分離 | 各 5/5 | 3/12、2/4 を正しく取得 |
| TITLE 単独削除 | 各 5/5（WAV 除く） | 空文字で取得 |
| COMPOSER 単独削除 | ファイル上は全形式 5/5 | Vorbis 系 Composer() は Artist へフォールバック |
| 表紙単独削除 | ファイル上は全形式 5/5 | m4a は dhowden/tag 全体が読取エラー（各 5/5） |

画像削除と項目削除を同時にした最初の補足に続き、削除操作を 1 個ずつ分離した。m4a のエラーは表紙単独削除で再現、TITLE／COMPOSER 単独削除では発生しない。`invalid encoding: expected at least 8 bytes, got 0`。原因候補は空 covr atom と dhowden/tag の扱いであり、atom を修正する実装実験はしていない。

原データ: [roundtrip.json](../results/roundtrip.json)、[supplement.json](../results/supplement.json)、[numbers.json](../results/numbers.json)、[deletion.json](../results/deletion.json)。
'''
write('roundtrip','形式別タグ・画像往復と既存タグ保持','事前仮説は protocol.md と supplement-protocol.md。全形式で現行 reader と一致する、という無条件の仮説を検証する。','python3 metadata_research/tools/run.py\npython3 metadata_research/tools/supplement.py\npython3 metadata_research/tools/numbering.py\npython3 metadata_research/tools/deletion.py','48000 Hz・mono・0.4 秒の正弦波を ffmpeg で生成。各形式 6 回、先頭除外。別コピーで補足条件だけを変更する。音声 MD5 は `ffmpeg -v error -i <path> -map 0:a:0 -f md5 -` の書込み前後。これはデコード PCM の一致でありコンテナ全体の一致ではない。',results,'**制約付き採用。** MP3、FLAC、m4a AAC／ALAC、Ogg Vorbis、Opus はマッピングを合わせればタグ書込可能。WAV のファイル編集は棄却済み、ライブラリのみ。配列 Artist の scanner 完全互換という仮説、m4a の無制限な画像削除、Composer() だけによる空値確認は棄却済み。','Phase 1 では単一値の連名、Vorbis 系の分離番号、go-taglib/raw による削除検証を必須にする。m4a 画像削除は reader 対応を検証するまで failed として原本を維持。複数表紙の全消去は ReadProperties().Images で枚数確認後、末尾 index から削除する別テストが必要。ReadImage/WriteImage(nil) は先頭 1 枚のみ。大画像・長時間音源・既存の実ファイル群は未検証。')
c=load('cost'); table=['| 条件 | 段階 | RSS MiB 中央値 (min–max) | HeapAlloc MiB 中央値 (min–max) |','|---|---|---:|---:|']
for k,runs in c.items():
 for stage in ['before','first','writes100','idle10s','forced_gc']:
  xs=[next(x for x in run if x.get('stage')==stage)for run in runs[1:]]
  table.append(f'| {k} | {stage} | '+spread([x['rss_bytes']/1048576 for x in xs])+' | '+spread([x['heap_alloc_bytes']/1048576 for x in xs])+' |')
table+=['','| 条件 | 初回 WriteTags ms 中央値 (min–max) | 以降 100 回のプロセス内中央値 ms：5 プロセスの中央値 (min–max) |','|---|---:|---:|']
for k,runs in c.items():
 a=[next(x['first_ms']for x in run if 'first_ms'in x)for run in runs[1:]];b=[S.median(next(x['subsequent_ms']for x in run if 'subsequent_ms'in x))for run in runs[1:]];table.append(f'| {k} | {spread(a)} | {spread(b)} |')
size=load('size-control')
write('cost','初回・反復呼出しの時間、RSS、Go heap、バイナリサイズ','初回にコンパイル費用が偏り、100 回後にメモリが定常化する仮説。事前の反証条件は protocol.md。解放可能性は実装も調べる。','python3 metadata_research/tools/run.py\npython3 metadata_research/tools/size.py','先にタグ非 import の同じ main.go を baseline build tag で測定。次に共有ディスク cache の warm、各回空 cache の cold を測る。各 6 プロセス、先頭除外の 5 回。RSS は mach_task_basic_info.resident_size（現在 RSS）、heap は runtime.ReadMemStats。初回は compile＋instantiate＋小さい FLAC の WriteTags 全体。compile 単独時間ではない。初回後に追加 1 回を除外し 100 回測定、10 秒 idle、最後に debug.FreeOSMemory を実施。before／first 等のサンプリング直後の JSON 出力も後続段階の微小な割当量に含まれる。', '\n'.join(table)+f'''

1 MiB = 1,048,576 byte。before はリンク済み・未使用、first は初回直後、writes100 は初回＋除外 1 回＋測定 100 回の後。baseline の操作は os.Open/Close でタグ処理を含まない。cold／warm はそれぞれ新プロセスであり、warm は同一 runtime 内再呼出しという意味ではない。

| サイズ対象 | byte | MiB |
|---|---:|---:|
| 最小対照（taglib 無） | {size['baseline_bytes']} | {size['baseline_bytes']/1048576:.3f} |
| 最小対照（taglib 有） | {size['taglib_bytes']} | {size['taglib_bytes']/1048576:.3f} |
| 差分 | {size['delta_bytes']} | {size['delta_bytes']/1048576:.3f} |
| 全実験プローブ差分（dhowden/tag 追加分も含む） | 6182592 | {6182592/1048576:.3f} |

sizecontrol は同じ CLI と os.Open/Close 又は ReadTags の差だけ。strip なし、既定 go build。同梱 wasm は module cache 内 taglib.wasm。サイズは決定的な build 成果物なので反復統計の対象外。

実装 taglib.go:353–393 の sync.OnceValues は runtime／CompiledModule をプロセス中保持し、356–357 で TMPDIR/go-taglib-wasm-<uid> のディスク cache も作る。404–434 で各 call ごとに新 module を作り、592–596 でそれだけ Close。公開 Close／Reset／runtime 注入 API はない。context は Background 固定。GC で heap は減るがコンパイル済コードの解放・runtime 再生成はできない。

raw: [cost.json](../results/cost.json)、[sizes.json](../results/sizes.json)、[size-control.json](../results/size-control.json)。
''','**遅延初期化を採用。自動解放できるという案は棄却済み。** cold 初回は約 135 ms、warm 約 9 ms、以後 1 call 約 0.12–0.17 ms。cold の一時 RSS は約 40 MiB。idle の RSS には大きな幅があり、100 回だけでリークなし・定常化を断定しない。','最初の編集でのみ使い、起動時・通常スキャンでは import した API を呼ばない。N 秒後 Close は現バージョンで実現不可。常駐予算を超えるなら別プロセスか、明示 runtime 所有を提供する upstream／fork が必要。実アプリで footprint と RSS を同じ指標で前後比較する手順は go-taglib-verdict.md。')
safe=load('safe')[1:];fs=load('fs')[1:]
write('safe-replace','同一ディレクトリの一時コピー・rename と開いた FD','一時コピーの path API による編集・検証・rename ができ、開いた FD は旧内容を維持する。反証条件は protocol.md。','python3 metadata_research/tools/run.py\npython3 metadata_research/tools/supplement.py','FLAC の原本を os.Open し、goroutine で Seek(0)→ReadAll を繰り返す。同じ親フォルダの別名コピーを編集・両 reader で検査し、os.Rename 後も 20 ms 読み続ける。正否は旧全バイトとの一致と新 open のバイト差で判定する。追加で異なる親、入れ子、日本語・空白、相対パス、拡張子なしを試す。各 6 回の先頭除外。',f'''| 条件 | 成功 回/回 | 旧 FD 読取ループ 回 中央値 (min–max) |
|---|---:|---:|
| 同一親の日本語・空白を含む一時コピー | 5/5 | {spread([x['read_loops']for x in safe],0)} |
| 別の親・相対パス・拡張子なし | {sum(x['exit_code']==0 for x in fs)}/5 | {spread([json.loads(x['stdout'])['read_loops']for x in fs],0)} |

全例で old_fd_unchanged=true、新バイトは異なり、タグの書込を確認。基礎の番号・Artist の reader 不一致は roundtrip.md に記載したため、これは「全項目が正しいと判定して差し替えた」テストではなく、FD と rename の機構実験。

ReadTags/WriteTags は filepath.Abs 後、対象親フォルダをその絶対パスに mount（taglib.go:404–418）。読み取りは WithReadOnlyDirMount、書込みは WithDirMount。固定の事前登録ディレクトリに限られず、ホストプロセスがアクセスできる指定対象の親が都度選ばれる。本実験は研究ディレクトリ内だけ。macOS sandbox／TCC／symlink 越境／外部 volume は未検証。

raw: [safe.json](../results/safe.json)、[fs.json](../results/fs.json)。''','**採用。** 同一ディレクトリのコピーと原本 FD の独立性を実測確認。macOS の FD を保った decoder に適する。','本番では変更項目の厳密な検証を通してから rename。コピー時の permission／拡張属性維持、同一曲排他、fsync とクラッシュ整合性、失敗時 cleanup、symlink の方針も実装する。decoder が close/reopen する場合と OSStatus 等の再生挙動は実機確認。')
write('c-archive','darwin arm64 c-archive と C main','TagLib を含む c-archive が現行 frameworks でリンク・実行できる。','python3 metadata_research/tools/run.py','CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -buildmode=c-archive -o tools/bin/libprobe.a .（cwd=metadata_research/tools、正確な絶対 argv は commands.json）。cc -arch arm64 で cmain.c.txt をコンパイル、生成 header と archive をリンク。project.yml の CoreAudio/CoreFoundation/Foundation/AppKit/MediaPlayer/AudioToolbox/AudioUnit/CoreServices/IOKit/Security と -lresolv を付与。C→export Probe→ReadTags を 6 回、先頭除外。','''| 対象 | 結果 | 単位 |
|---|---|---|
| c-archive build | 成功 | 1 build |
| archive サイズ | 16,377,960 | byte |
| C main link | 成功、追加 linker 指定不要 | 1 link |
| C main 実行 | Probe=0、5/5（範囲 0–0） | 戻り値 |

[原データ](../results/c-archive.json)。研究用 main.go の mach RSS helper も cgo を使うが TagLib 自体は cgo 不要。tiny C main はアプリではなく独立 CLI。''','**採用。** この依存だけを導入する c-archive 上のリンク障害は再現しなかった。','実アプリ全体の ABI／署名／配布・macOS 14.2 deployment target・Windows は未検証。本実験の既定 deployment target と scripts/build-uxcore.sh の -mmacosx-version-min=14.2 を同一視しない。')
write('concurrency-corruption','並行呼出しと破損ファイル','別ファイル並行処理が混線せず、破損入力は有限時間でエラーとなる。','python3 metadata_research/tools/run.py','既存 TestConcurrent（taglib_test.go:225–247）は 250 goroutine の ReadTags のみと確認。研究プローブは 8 goroutine、各別 FLAC に 10 回 WriteTags＋ReadTags、個別の日本語文字列を比較。6 回の先頭除外、別途 go build -race。破損は各拡張子で 32 byte 切断・garbage 256 byte・空ファイルを作り、各 6 回。1 subprocess 30 秒 timeout。ReadTags→WriteTags→ReadImage→WriteImage→ReadProperties の順であり後段は書込後の状態。','''| 対象 | 結果 | 単位 |
|---|---|---|
| 別ファイル 8 並行、160 API call／回 | 5/5、失敗 0–0 | 回、件 |
| 同条件 race detector | 検出 0、160 call | 件、call |
| 全 7 形式×3 破損条件 | panic／timeout 0/105 | 件／試行（先頭除外） |
| FLAC／m4a／Vorbis／Opus の破損 | ReadTags=invalid file、WriteTags/WriteImage=can't save file | 各条件 5/5 |
| MP3／WAV の破損 | ReadTags と書込みが成功扱い、音声 properties は 0 等 | 各条件 5/5 |
| ReadImage／ReadProperties の破損扱い | nil error になる（空画像・ゼロ properties を許す） | 各条件 5/5 |

raw: [concurrent.json](../results/concurrent.json)、[race.json](../results/race.json)、[corrupt.json](../results/corrupt.json)。race detector 1 回は補助診断、並列正否の主集計は 5 回。''','**別ファイル並行の採用可。ただし Phase 1 は直列。破損が必ずエラーになる仮説は棄却済み。** API 成功を音声の正常性の証拠にしない。','ReadProperties の duration／sample rate／channels と入力の既存音声を確かめる。panic recover を境界に置く。Context／deadline API がなく、goroutine select の timeout だけでは WASM 実行を停止できない。研究では親 subprocess を kill できる timeout guard を使用。任意破損への強制停止保証が必要なら worker process。共有ファイル同時書込・全破損入力に安全という保証はしていない。')
write('reimport-duplication','タグ変更後の再スキャン・外部再取り込みによる重複','同じ path を保てば重複しないという計画上の仮説をコードと独立実験で検証。','python3 metadata_research/tools/duplication.py','server は編集せず importSongsToLibrary・sort helpers・mergeScannedSong と ScanLibrary の merge loop を抜き出して独立 CLI 化。scanner.Song をローカル型、UUID を連番へ置換し、SamePath は原実装と同じ Abs/Clean 比較。走査／store／event は模擬、FLAC の書込と dhowden/tag の読込・コピーは実行する。各ケースを新フォルダで 6 回、先頭除外。ソース SHA-256 を raw に記録。','''| 入力条件 | 最終エントリ数 中央値 (min–max)、件 | 追加数 件 | 正否 回/回 |
|---|---:|---:|---:|
| library 内で TITLE 変更後の再スキャン | 1 (1–1) | 0 | 5/5 |
| library 内で ALBUM 変更後の再スキャン | 2 (2–2) | 1 | 5/5 |
| library 内で ALBUMARTIST 変更後の再スキャン | 2 (2–2) | 1 | 5/5 |
| 外部原本は未変更、library 内 ALBUM のみ変更して原本を再取込 | 1 (1–1) | 0 | 5/5 |
| 外部原本の ALBUM も新値に変えて再取込 | 2 (2–2) | 1 | 5/5 |

全例で最初の行の ID は保持。外部未変更の再取込で既存の新しい album が古値に戻らないことも確認。

根拠（現行 server/app_scanner.go）:
- **38–39 行**: library をスキャンした場合も importSongsToLibrary を通す。
- **139–154 行**: AlbumArtist（空なら Artist）、Album、basename から destination を再計算。
- **161–174 行**: 元ファイルと destination が違い、destination がなければコピー。新しい path にする。
- **175 行**: import ごとに UUID を新規発行。
- **43–64 行**: merge の重複判定は import 後 path の完全一致のみ。
- **293–339 行**: mergeScannedSong は通常の既存タグを上書きせず、ID も空等でなければ維持。
- internal/scanner/scanner.go:129–131 は走査直後の ID を path にするが import で再発行される。

[原データ](../results/duplication.json)。production の統合テストではなく、関数を抜き出した境界実験。''','**「path を固定すれば library 再スキャンでも重複しない」は棄却済み。** 外部未変更の再取込は現状の元フォルダ構成のままなら重複しないが、library 再スキャン又は外部のタグ変更で再コピーされる。','Phase 1 前提として library 配下の既存ファイルを import で移動・コピーしない経路と、元 ID/path の維持を用意する。外部源のタグ変更にも一般に対応するなら source provenance／内容同一性の照合が別途必要。タイトルだけ変えた外部 source は basename 不変なので別名コピーにはならない。')
print('notes generated')

import re
for note in N.glob("*.md"):
 note.write_text(re.sub(r"(^#{1,6} [^\n]+)\n(?!\n)",r"\1\n\n",note.read_text(),flags=re.M))
