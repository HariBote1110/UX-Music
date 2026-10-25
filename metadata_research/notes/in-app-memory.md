# 実アプリ（ネイティブ Mac）に go-taglib を組み込んだ場合のメモリ増加

## 目的／仮説

[go-taglib-verdict.md](go-taglib-verdict.md) §次の一手の実測。独立 CLI の RSS ではなく、実際の UX Music（Swift ＋ Go c-archive）に go-taglib（TagLib の WebAssembly を wazero で実行）をリンクして実際にタグ書込みをしたときの `footprint` 増加量を測る。

事前仮説（製品合意済みの基準ではなく、判定用の暫定値）:

- H1: 編集後に app を hide して 40 秒後の physical footprint 増加は **15 MiB 以下**。
- H2: 継続編集（100 → 400 回）で footprint に**増加傾向がない**。
- H3: 依存を導入しただけ（一度も書かない）なら footprint は増えない。

反証条件: H1 は中央値が 15 MiB 超、H2 は 100 回ごとの計測で単調増加、H3 は未使用ビルドが baseline より有意に大きい。

## 環境

- macOS 26.6.2 (25G83)、Apple M4、32 GiB。Go 1.25.5、go-taglib v0.15.0（TagLib 2.1.1）、wazero v1.11.1-0.20260428013916-2bbd517b7633。ffmpeg は /opt/homebrew/bin/ffmpeg。
- ビルド: `UX-Music-Mac` を xcodebuild（Debug、arm64、`-derivedDataPath` を A/B で分離）。研究ブランチ `research/taglib-mem`（HEAD 619ad256 起点の使い捨て worktree、研究後に削除）。
  - **A（基準）**: HEAD 無変更。
  - **B**: `go.senan.xyz/taglib` と wazero を go.mod に追加（`GOFLAGS=-mod=mod GOPROXY=off go get`。副作用として `golang.org/x/sys` v0.31.0 → v0.43.0 に上がった。これは変数が 1 つ増えているが taglib の必須依存）。研究専用の `*App` の公開メソッド 3 つを追加:
    - `ResearchTaglibWrite(path, title)`: `taglib.WriteTags(path, {TITLE, ARTIST, ALBUM}, 0)`
    - `ResearchTaglibWriteN(dir, n, offset)`: dir 内のファイルを巡回して n 回書き、遅延（ms）の first／median／max を返す
    - `ResearchGoMemStats()`: `runtime.MemStats` の HeapAlloc／HeapSys／HeapInuse／HeapIdle／HeapReleased／Sys／NumGC
    - Go ディスパッチャは reflection で `*App` の公開メソッドを全部公開するため Swift の CoreClient 表は変更不要。Swift 側は DEBUG の `--debug-input-script` に `rcall <Method> <JSON 配列>`、`wait-file`、`is-hidden` を追加しただけ。
- バイナリ差: `libuxcore.a` 46,339,064 → 54,492,568 byte、`UX Music.debug.dylib` 42,720,672 → 46,403,344 byte（+3.51 MiB）。
- データ: `UXM_USER_DATA_PATH` は fixture-data-4d-cd の複製（library.json 約 2.3 KB。**極小ライブラリ**。旧 baseline-footprint の 700 KB・約 100 MB とは母集団が違う）。実 `~/Library/Application Support/ux-music` と利用者のインスタンス（pid 63948）には触れていない。再生なし（音声出力なし）。
- 書込み対象: ffmpeg で生成した 3 秒の正弦波 mp3／flac／m4a 各 3 本（計 9 本、約 45–50 KB）を**毎回新しい複製**にして使用。ライブラリ・利用者ファイルへは書いていない。
- コンパイルキャッシュ: wazero は `os.TempDir()/go-taglib-wasm-<uid>` を使う。実行ごとに専用 `TMPDIR`（`--env TMPDIR=`）を指定。cold は空、warm は cold 初回で作ったキャッシュの複製を毎回新しい TMPDIR に置く（実キャッシュは消していない）。

## 手順

スクリプト（使い捨て、scratchpad 配下）: `tm-driver.py`（起動・pid 特定・停止・マーカー待ち）、`tm-driver2.py`（本番ドライバ）、`tm-analyse2.py`（集計）。

```sh
# 条件ごとの起動（pid は pgrep -f でアプリ実行パスから特定し、自分の pid だけ SIGTERM で終了）
open -g -n --stderr LOG --stdout LOG.out "<dd-A|dd-B>/Build/Products/Debug/UX Music.app" \
  --env UXM_USER_DATA_PATH=<scratchpad>/fixture-data-taglib --env TMPDIR=<専用dir>/ \
  --args --debug-input-script <script>
python3 tm-driver2.py idle 7   # A_idle／B_idle を交互に 7 回（起動 15 秒後に計測）
python3 tm-driver2.py full 7   # A_ctrl／Bnw_ctrl／B_cold／B_warm を交互に 7 回
```

計測は `footprint -j`（physical footprint、`phys_footprint_peak`、カテゴリ別 dirty／swapped）＋ `ps -o rss= -p <pid>`（KiB）＋ `rcall ResearchGoMemStats`。全条件 7 起動、**1 回目を捨てて 2–7 回目の 6 回**を中央値（min–max）で示す。

`full` のタイムライン（スクリプトの sleep とマーカーで同期。各点は `log Mn` のマーカー検出直後に計測）:

| 点 | 内容 |
|---|---|
| M0 | 起動約 8 秒後、未編集（B は MemStats のみ呼ぶ） |
| M1 | 初回書込み 1 回直後 |
| M2 | 累計 100 回書込み後 |
| M3 | `call app-hide`（NSApp.hide）直後 |
| M4 | hide＋38.1 秒（38.0–38.3）、書込みなし |
| M5 | hide＋117.2 秒（117.1–117.5）。仕様の 40／120 秒よりやや短い |
| M6–M8 | hide したまま 100 回ずつ追加（累計 200／300／400 回）後 |

条件: **A_ctrl** = A ビルドで同じスクリプト（`rcall` は未知コマンドで無害）。**Bnw_ctrl** = B ビルド・リンク済み・一度も書かない。**B_cold** = 空キャッシュ。**B_warm** = キャッシュありの新プロセス。idle は M0 とは別に、スクリプト無しで起動 15 秒後に測る（A_idle／B_idle）。

注意（実装上、hide の意味）: ネイティブ版には旧 Wails 版の WebView 破棄（park）と `releaseMemoryAfterPark` に相当する処理が無いため、hide は `NSApp.hide` のみで Go 側のメモリ回収は走らない。HEAD（A）には `is-hidden` コマンドが無く A の hide 成立は未確認（`app-hide` 自体は実行）。B 系は `is-hidden: true` を全回確認。

## 結果

### 計測ノイズの特定（重要）

起動 16 秒前後から、**taglib と無関係に** MALLOC_LARGE が 0 → 15.6 MiB（footprint は約 +16 MiB）になる一過性の増加が A でも出る。`MallocStackLogging=1` ＋ `heap` で内訳を取ると ColorSync の `CMMParaCurveTag::MakeInvertedTRC`／`MakeTRC` の calloc（約 10 MiB）が主体（色変換 LUT のキャッシュ）。数十秒～数分で突然消え、消える時刻がばらつく（A_ctrl の M4 時点で 6 回中 1 回、M5 で 2 回消えている）。生の footprint はこれで ±16 MiB 振れるため、**主指標は「footprint − MALLOC_LARGE」（調整後）**とし、生の値も併記する。taglib/Go は MALLOC_LARGE を使わない（wasm は VM_ALLOCATE）。A_ctrl の同点と比較して差し引く（対照は同じタイムライン）。

### 1. 依存導入だけ（H3、起動 15 秒後、スクリプト無し、n=6）

| 条件 | footprint MiB | peak MiB | untagged VM_ALLOCATE dirty MiB | MALLOC dirty MiB | RSS MiB |
|---|---|---|---|---|---|
| A_idle | 47.2 (46.7–47.7) | 47.3 (46.8–47.8) | 9.7 (9.4–10.1) | 25.3 (25.3–25.4) | 141.0 (140.6–141.4) |
| B_idle | 47.0 (46.8–47.8) | 47.1 (46.9–47.9) | 9.6 (9.4–10.3) | 25.3 (25.1–25.3) | 141.5 (141.4–142.3) |

差は測定誤差内。Go ヒープも同様（Bnw_ctrl M0: HeapAlloc 2.0、HeapSys 7.1、Sys 14.0 MiB）。**リンクしただけでは増えない**（H3 維持）。

### 2. 書込みを伴うタイムライン（調整後 footprint MiB、n=6）

| 点 | A_ctrl | Bnw_ctrl | B_cold | B_warm |
|---|---|---|---|---|
| M0 未編集 | 47.2 (46.2–47.8) | 47.5 (46.4–47.6) | 46.7 (45.5–47.0) | 46.8 (46.8–47.3) |
| M1 初回書込み直後 | 47.3 (46.2–47.9) | 47.7 (46.5–47.9) | **66.8 (65.1–67.4)** | 50.7 (50.2–51.5) |
| M2 100 回後 | 47.4 (46.3–48.0) | 47.8 (46.0–47.9) | 59.1 (53.8–63.1) | 53.5 (53.2–53.8) |
| M3 hide 直後 | 47.6 (46.5–48.2) | 48.0 (46.2–48.1) | 59.3 (53.9–63.3) | 53.7 (53.3–54.0) |
| M4 hide＋38 s | 48.0 (46.8–48.8) | 48.0 (46.6–48.6) | 59.2 (53.7–63.1) | 53.5 (51.9–54.0) |
| M5 hide＋117 s | 47.8 (46.9–49.1) | 48.0 (47.0–48.9) | 59.2 (53.7–63.2) | 52.7 (52.0–53.7) |
| M6 累計 200 回 | 47.8 | 48.0 | 59.2 (53.7–63.2) | 52.8 (52.1–53.9) |
| M7 累計 300 回 | 47.8 | 48.0 | 59.3 (53.8–63.2) | 52.9 (52.1–54.0) |
| M8 累計 400 回 | 47.8 (46.9–49.1) | 48.0 (47.0–48.9) | 59.3 (53.8–63.3) | 52.9 (52.6–54.0) |

生の footprint（MALLOC_LARGE の一過性を含む）の M0／M4／M5／M8: A_ctrl 47.2／63.6 (46.8–64.4)／63.3／63.3、Bnw_ctrl 47.5／63.6／48.0／48.0、B_cold 46.7／74.8 (59.5–78.8)／74.8 (53.7–78.8)／74.9、B_warm 46.8／69.1 (67.5–69.6)／52.7 (52.0–69.3)／52.9。生は ColorSync の有無で 2 峰になり、中央値が不安定。

### 3. 増加量（調整後、点間の差、n=6）

| 差 | A_ctrl | Bnw_ctrl | B_cold | B_warm |
|---|---|---|---|---|
| M4 − M0（hide＋38 s の増加、H1） | +0.7 (0.1–1.2) | +0.6 (−0.1–1.0) | **+12.4 (7.8–16.1)** | **+6.5 (4.9–7.2)** |
| M5 − M0（hide＋117 s） | +0.7 (−0.3–1.4) | +0.6 (0.1–1.3) | +12.5 (7.7–16.1) | +5.9 (5.0–6.8) |
| M8 − M5（hide 後の 300 回追加、H2） | 0.0 | 0.0 | +0.1 (0.1–0.1) | +0.3 (−0.4–0.7) |
| M2 − M0（100 回後） | +0.2 | +0.3 | +12.4 (7.9–16.0) | +6.5 (6.3–7.0) |

A_ctrl の +0.7 は時間経過だけの基礎ドリフトなので、taglib の純増は **cold で約 +11.7 MiB、warm で約 +5.8 MiB**（中央値同士の引き算）。ばらつきの min–max では cold の最大 +16.1 が 15 MiB を僅かに超える。M1 の初回書込み直後は一過的に cold で **+20.1 MiB**（46.7 → 66.8）、warm で +3.9 MiB。

### 4. 内訳・Go MemStats（B_cold／B_warm の中央値、MiB）

| 点 | cold VM_ALLOC dirty | cold MALLOC dirty | cold HeapAlloc／HeapSys／Sys | warm VM_ALLOC dirty | warm HeapAlloc／HeapSys／Sys |
|---|---|---|---|---|---|
| M0 | 9.3 | 25.2 | 1.7／7.2／13.8 | 9.5 | 1.7／7.2／13.5 |
| M1 | 29.4 | 25.2 | 16.8／23.1／31.4 | 13.3 | 2.5／7.2／13.9 |
| M2 | 21.6 | 40.9（ColorSync 15.6 を含む） | 2.7／31.2／39.3 | 16.0 | 2.5／7.2／14.9 |
| M4 | 21.7 | 41.0 | 1.9／31.1／39.3 | 16.1 | 1.9／7.2／14.9 |
| M8 | 21.8 | 41.0 | 2.7／31.1／39.4 | 16.5 | 2.5／7.2／14.9 |

- 増分は**ほぼ全て untagged VM_ALLOCATE**。native MALLOC（ColorSync を除く）は不変。
- cold: 初回に Go ヒープ約 17 MiB（コンパイル中）が立ち、GC 後 HeapAlloc は約 2–3 MiB に戻るが、**HeapSys／Sys は約 31／39 MiB のまま下がらない**（hide しても Go は OS へ返さない。この app の hide では FreeOSMemory も走らない）。footprint は 66.8 → 59.1 と一部返るが +12 MiB は残る。
- warm: コンパイルが無く（初回 19 ms）、増分は wasm 線形メモリ＋ mmap したコード分の約 +6.5 MiB。
- peak（A_ctrl M8 79.0／B_cold 90.6／B_warm 84.9 MiB）は ColorSync 込みで、cold は A_ctrl＋11.6、warm は＋5.9。
- RSS（ps）は参考値: M0 約 141 MiB → cold M2 185.6、warm 164.8、A_ctrl 157.0（ColorSync 込み）。physical footprint と別指標。

### 5. 書込み遅延（B、n=6）

| 項目 | cold | warm |
|---|---|---|
| 初回の書込み（ms、プロセス内初回） | 143.4 (140.2–146.7) | 19.0 (15.8–20.4) |
| 2–100 回目の中央値（ms） | 0.4 (0.3–0.4) | 0.4 (0.4–0.4) |
| 2–100 回目の最大（ms） | 2.8 (1.8–4.6) | 2.9 (1.6–3.5) |

キャッシュは実行後に `go-taglib-wasm-<uid>` に 1 ファイル。ディスパッチは `rcall` の同期呼出し（メインスレッド）。書込みエラー 0（ログの `LIBUSB_ERROR_NOT_FOUND` は既存の MTP ノイズで無関係）。

## 結論

- **H3（リンクのみで増えない）: 維持**。A_idle 47.2 vs B_idle 47.0 MiB、Go ヒープも同じ。
- **H2（継続編集で増加傾向なし）: 維持**。hide 後に 300 回追加しても cold +0.1、warm +0.3 MiB。100／200／300／400 回の各点は単調増加せず横ばい。
- **H1（hide＋約 40 秒の増加 ≤ 15 MiB）: 中央値では維持、最悪値は僅かに超える**。cold は調整後 +12.4 MiB（7.8–16.1、基礎ドリフト差引で約 +11.7）、warm は +6.5 MiB（4.9–7.2）。生の footprint で見ると ColorSync の一過性（約 +16 MiB、taglib 無関係）が重なり +28 MiB 級に見えるが、それは対照 A でも出る。
- **採用（条件付き）**: 常駐コストは「初回編集で +6（キャッシュあり）〜+12 MiB（キャッシュなし）、以後ほぼ一定」。Go は Sys を返さないため**編集後の増分は hide しても戻らない**。遅延初期化（最初の編集時のみ）が前提。製品として許容するかは数字を見た上での判断（基準 15 MiB 自体は暫定）。

棄却済み: 「編集後 hide で増分が自然に戻る」（cold／warm とも M3→M5 で変化なし）。「footprint の生の差はそのまま taglib の増分」（ColorSync の 2 峰ノイズで不成立。調整後と対照で見ること）。

制約・限界: (1) fixture ライブラリが極小（baseline 47 MiB。旧 Wails 版の約 100 MB と絶対値は比較不可）。(2) サンプルは 3 秒・約 50 KB の小ファイルで、長い実音源や大きな表紙では wasm 線形メモリの伸びが大きい可能性（未測定）。(3) Debug ビルド（Go 部分は Release と同じ設定だが Swift 側は異なる）。(4) hide は `NSApp.hide` のみで park／メモリ回収処理は無い。(5) 実書込みは 3 形式を巡回しただけで画像書込みなし。(6) 計測点は M4=hide＋38 s、M5=hide＋117 s で指定の 40／120 秒より約 2–3 秒短い。(7) 利用者の別インスタンスが同時に動作しており CPU／メモリ競合のノイズが入り得る（交互実行で緩和）。(8) 最初の 1 起動（先頭）は各条件で捨てた。

## 次の一手／未検証事項

1. 実ライブラリサイズ（数千曲）と長尺 FLAC、大きな表紙の書込みで同じタイムラインを再測定し、wasm 線形メモリの伸びを確認する。
2. 「Go が Sys を返さない」対策の検討: 編集バッチ後の `debug.FreeOSMemory()` が VM_ALLOCATE を減らすか（別変数として 1 つだけ変えて測る）。それで足りなければ別 worker process か、runtime を閉じられる upstream／fork（verdict §9）。
3. cold の +20 MiB 一過性ピーク（M1）を許容できるか（Jetsam／低メモリ機）を実機で確認。起動時ではなく最初の編集時のみ初期化する方針を維持。
4. ColorSync 由来の 2 峰ノイズ自体は既存アプリの挙動。今後の footprint 測定は「footprint − MALLOC_LARGE」と A 対照の併記を標準にする。
5. Phase 1 実装時は本研究の `Research*` メソッドを再利用せず、TDD で書き直す（研究コードは worktree ごと削除済み）。
