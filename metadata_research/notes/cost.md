# 初回・反復呼出しの時間、RSS、Go heap、バイナリサイズ

## 目的／仮説

初回にコンパイル費用が偏り、100 回後にメモリが定常化する仮説。事前の反証条件は protocol.md。解放可能性は実装も調べる。

## 環境

- 実測ホスト: darwin/arm64、macOS 26.6.2 (25G83)、Go 1.25.5。CPU 製品名は取得していない。旧メモリ調査の M4／macOS 26.5.2 と同一環境とは仮定しない。
- go.senan.xyz/taglib v0.15.0（同梱 TagLib 2.1.1）、wazero v1.11.1-0.20260428013916-2bbd517b7633、x/sys v0.43.0。
- dhowden/tag v0.0.0-20240417053706-3d75831295e8（主 go.mod と一致）、ffmpeg／ffprobe 8.0.1。
- 環境変数・ツール情報は [environment.txt](../results/environment.txt)。基礎実験の全 argv／cwd は [commands.json](../results/commands.json)。各補足の正確な argv はリンク先 Python スクリプト内にある。

実行コマンド（リポジトリルート）:
```sh
python3 metadata_research/tools/run.py
python3 metadata_research/tools/size.py
```

## 手順

先にタグ非 import の同じ main.go を baseline build tag で測定。次に共有ディスク cache の warm、各回空 cache の cold を測る。各 6 プロセス、先頭除外の 5 回。RSS は mach_task_basic_info.resident_size（現在 RSS）、heap は runtime.ReadMemStats。初回は compile＋instantiate＋小さい FLAC の WriteTags 全体。compile 単独時間ではない。初回後に追加 1 回を除外し 100 回測定、10 秒 idle、最後に debug.FreeOSMemory を実施。before／first 等のサンプリング直後の JSON 出力も後続段階の微小な割当量に含まれる。

## 結果

| 条件 | 段階 | RSS MiB 中央値 (min–max) | HeapAlloc MiB 中央値 (min–max) |
|---|---|---:|---:|
| baseline | before | 8.453 (8.328–8.484) | 0.151 (0.151–0.151) |
| baseline | first | 8.688 (8.578–8.734) | 0.156 (0.156–0.156) |
| baseline | writes100 | 8.734 (8.625–8.766) | 0.179 (0.179–0.179) |
| baseline | idle10s | 8.734 (6.516–8.766) | 0.180 (0.180–0.180) |
| baseline | forced_gc | 9.250 (7.781–9.281) | 0.164 (0.159–0.164) |
| warm | before | 10.094 (9.906–10.141) | 0.224 (0.224–0.229) |
| warm | first | 15.250 (15.109–15.297) | 1.330 (1.329–1.335) |
| warm | writes100 | 20.250 (19.938–20.500) | 2.133 (2.122–3.403) |
| warm | idle10s | 20.000 (9.109–20.500) | 2.134 (2.123–3.403) |
| warm | forced_gc | 20.000 (12.031–20.500) | 0.850 (0.844–0.860) |
| cold | before | 9.922 (9.906–10.188) | 0.224 (0.224–0.229) |
| cold | first | 33.781 (33.484–34.109) | 15.984 (15.855–16.096) |
| cold | writes100 | 39.969 (38.672–40.547) | 2.855 (2.341–3.414) |
| cold | idle10s | 13.938 (10.078–39.969) | 2.856 (2.341–3.414) |
| cold | forced_gc | 17.203 (13.812–39.969) | 0.860 (0.850–0.861) |

| 条件 | 初回 WriteTags ms 中央値 (min–max) | 以降 100 回のプロセス内中央値 ms：5 プロセスの中央値 (min–max) |
|---|---:|---:|
| baseline | 0.063 (0.047–0.107) | 0.017 (0.017–0.018) |
| warm | 9.305 (6.883–11.212) | 0.171 (0.139–0.185) |
| cold | 134.501 (126.699–139.538) | 0.120 (0.113–0.161) |

1 MiB = 1,048,576 byte。before はリンク済み・未使用、first は初回直後、writes100 は初回＋除外 1 回＋測定 100 回の後。baseline の操作は os.Open/Close でタグ処理を含まない。cold／warm はそれぞれ新プロセスであり、warm は同一 runtime 内再呼出しという意味ではない。

| サイズ対象 | byte | MiB |
|---|---:|---:|
| 最小対照（taglib 無） | 2388242 | 2.278 |
| 最小対照（taglib 有） | 7839826 | 7.477 |
| 差分 | 5451584 | 5.199 |
| 全実験プローブ差分（dhowden/tag 追加分も含む） | 6182592 | 5.896 |

sizecontrol は同じ CLI と os.Open/Close 又は ReadTags の差だけ。strip なし、既定 go build。同梱 wasm は module cache 内 taglib.wasm。サイズは決定的な build 成果物なので反復統計の対象外。

実装 taglib.go:353–393 の sync.OnceValues は runtime／CompiledModule をプロセス中保持し、356–357 で TMPDIR/go-taglib-wasm-<uid> のディスク cache も作る。404–434 で各 call ごとに新 module を作り、592–596 でそれだけ Close。公開 Close／Reset／runtime 注入 API はない。context は Background 固定。GC で heap は減るがコンパイル済コードの解放・runtime 再生成はできない。

raw: [cost.json](../results/cost.json)、[sizes.json](../results/sizes.json)、[size-control.json](../results/size-control.json)。


## 結論

**遅延初期化を採用。自動解放できるという案は棄却済み。** cold 初回は約 135 ms、warm 約 9 ms、以後 1 call 約 0.12–0.17 ms。cold の一時 RSS は約 40 MiB。idle の RSS には大きな幅があり、100 回だけでリークなし・定常化を断定しない。

## 次の一手／未検証

最初の編集でのみ使い、起動時・通常スキャンでは import した API を呼ばない。N 秒後 Close は現バージョンで実現不可。常駐予算を超えるなら別プロセスか、明示 runtime 所有を提供する upstream／fork が必要。実アプリで footprint と RSS を同じ指標で前後比較する手順は go-taglib-verdict.md。
