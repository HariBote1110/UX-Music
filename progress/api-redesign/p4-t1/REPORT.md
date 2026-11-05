# P4-T1 AAC rendition と同期 push の事前変換

## 実装

`resolveMedia`・`readMedia`・`downloadTracks` と同期 push が、同じ変換器・内容アドレス付きキャッシュを使う。AAC は 128 / 192 / 256 / 320 kbps、AAC-LC、44.1 kHz、ステレオ、faststart M4A とした。TV は `aac_*` を要求し、`preparing` のジョブ完了後に再解決する。旧 `?stream=aac` は残している。

- 元データを許可する要求は従来どおり `original` を返す。それ以外は、許可された profile のキャッシュを要求順に探し、なければ最初の対応 profile のジョブを開始する。
- キーは元 Asset の SHA-256 と profile。合流する要求は同じ jobId を受け取る。変換プロセスの上限はプロセス全体で 2。
- 一時ファイルは `<user data>/cache/transcode`。確定データは、既存の cache / upload / eviction が使う `<user data>/blobs` に置く。既存 blob store の検証・fsync・rename 後に、cache の ready 登録とジョブ成功を同じ repository commit で確定する。
- quota と最低空き容量を確認し、既存の LRU / leastPlayed / manual eviction の対象にする。rendition の lease で eviction を防ぎ、元 track を指定した削除でも rendition を選べるようにした。
- 取消しと shutdown は CommandContext を取り消し、ffmpeg の終了と回収を待つ。取り消されたジョブから ready entry を作らない。既存 blob store の rename と repository commit の間で失敗した参照のない blob は、既存の起動時回収の対象になる。
- 欠落した変換器は `transcoder_unavailable`、変換失敗は `transcode_failed`。ジョブも failed になる。
- 別端末が合流した場合も、その credential generation と media grant に限定してジョブを参照・取消しでき、進捗・完了通知を受け取れる。他のジョブの所有権ルールは既存のまま。

同期 push では、記録された encoding をアップロード前に適用する。カタログの `SyncChange` を書き換えると payload hash と再送照合が壊れるため、`UploadCreate.rendition` に元 Asset と profile、必要に応じて trackId を渡す。受信側はそれをキャッシュに登録し、元 Asset の identity を保って AAC を解決する。

調査時に、既存 push は AssetId のない FileLocator だけの曲を転送対象から外していることも確認した。今回、その場合はローカルファイルから Asset を計算し、upload の track 関連付けで受信側から解決できるようにした。カタログ自体を書き換える必要はない。

## TDD

コミットは実行していない。以下のログは、このディレクトリに保存した生出力。

### Red

変更ファイル:

- `internal/transcode/service_test.go`: miss / join / hit、取消し、欠落・失敗。
- `internal/media/transcode_test.go`: AAC 解決、seek、lease 更新、複数許可 profile のキャッシュ選択。
- `internal/mediadownloads/transcode_test.go`: 要求 profile の peer への伝達、ローカル変換と共有ロック。
- `internal/syncrunner/transcode_test.go`: policy encoding、カタログ identity の保持、AssetId のないローカル曲。
- `internal/contracttest/p4_t1_test.go`: HTTP Range、欠落変換器、別端末のジョブ合流。
- `tools/apigen/p4_t1_test.go`: profile enum と upload 関連付け。

最初のコマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/transcode ./tools/apigen -run 'TestMissJoinHit|TestCancelNoCache|TestMissingAndFailed|TestP4T1Profiles'
```

`tools/apigen` は独立 module なので、この指定には main module 外という失敗も含まれる。以後は `go test -C tools/apigen ...` に切り替えた。

`red.txt` の末尾:

```text
internal/transcode/service_test.go:20:35: undefined: EncodeFunc
internal/transcode/service_test.go:20:49: undefined: Service
internal/transcode/service_test.go:20:81: undefined: OpenSource
FAIL ux-music-sidecar/internal/transcode [build failed]
```

追加の Red と実行コマンド:

| ログ | コマンドの本体 | 確認した失敗 |
|---|---|---|
| `red-contract.txt` | `go test -C tools/apigen . -run TestP4T1Profiles` | `MediaProfile is missing` |
| `red-media.txt` | `go test ./internal/media -run TestAACResolveRead` | `Options.Transcoder undefined` |
| `red-transfer.txt` | `go test ./internal/mediadownloads ./internal/syncrunner -run 'TestDownloadAACProfile\|TestPushAppliesAACEncoding'` | profile 未伝達、Transcoder 未実装 |
| `red-upload-contract.txt` | `go test -C tools/apigen . -run TestP4T1Profiles` | `UploadRendition is missing` |
| `red-joined.txt` | `go test ./internal/contracttest -run TestP4T1Joined` | 合流した端末の `getJob` が `not_found` |
| `red-accepted-cache.txt` | `go test ./internal/media -run TestAACResolveRead` | 許可済みのキャッシュがあっても `preparing` |
| `server-race-final.txt` | `go test -race ./server` | repository ラッパーによる `TestRepositoryBoundary` の同一性違反。runtime の参照を保ち、factory だけに依存を渡す形で修正 |
| `red-eviction-source.txt` | `go test ./internal/mediadownloads -run TestEvictOriginalKeepsAACSourceDescriptor` | 元の bytes の eviction で AAC の元 Asset メタデータまで消える |
| `red-shared-eviction-count.txt` | `go test ./internal/transcode -run TestRenditionSourcesCountSharedBytesOnce` | 同じ bytes を共有する複数 profile で source が重複 |
| `red-self-eviction-count-corrected.txt` | `go test ./internal/mediadownloads -run TestRenditionEvictionCountsTrackOnce` | ダウンロードした AAC の再生回数を二重計上 |
| `red-official-media-corrected.txt` | `go test ./internal/syncrunner -run TestPushDoesNotEncodeOfficialYouTube` | 公式 YouTube の補助ファイルを誤ってアップロード |
| `red-local-push.txt` | `go test ./internal/syncrunner -run TestPushLocalFileWithoutAsset` | 転送後の media 解決が `file_missing` |

### Green

変更ファイル:

- `api/openapi.yaml`、`api/fixtures/**`、生成器の fixture 登録と Swift / TS fixture テスト。
- `internal/transcode/**`: 共通の変換・ジョブ・キャッシュ・同時実行制限。
- `internal/media/{service,rendition,lease}.go`: profile 選択、rendition 読出し、lease。
- `internal/mediadownloads/{service,download,peer,eviction,transcode}.go`: profile 伝達、peer の preparing 待ち、quota と削除。
- `internal/syncrunner/{service,assets,transcode}.go`: policy 適用、ローカル参照ファイル、元カタログを保つ upload。
- push が使用する `internal/uploadservice/{service,rendition}.go`: upload の関連付け・受信側キャッシュ登録・quota。これらは今回指定された「push path it uses」として変更した。
- `server/apiruntime.go`、`server/apiruntime_playback.go`、`server/apiruntime_transcode.go`: 共有依存、shutdown、合流ジョブの権限・通知の接続。
- `api/generated/**`: すべて `tools/apigen` で再生成。手編集なし。

代表的な実行コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/media ./internal/transcode
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner ./internal/mediadownloads ./internal/media ./internal/transcode ./internal/uploadservice -run 'TestPushAppliesAACEncoding|TestDownloadAACProfile|TestAACResolveRead|TestMissJoinHit|TestMissingAndFailed|TestCancelNoCache'
```

`green-push.txt` の末尾:

```text
ok ux-music-sidecar/internal/syncrunner 2.176s
ok ux-music-sidecar/internal/mediadownloads 1.215s
ok ux-music-sidecar/internal/media 0.677s
ok ux-music-sidecar/internal/transcode 2.383s
ok ux-music-sidecar/internal/uploadservice 1.777s [no tests to run]
```

`green-joined.txt`:

```text
ok ux-music-sidecar/internal/contracttest 5.251s
```

`green-local-push.txt`:

```text
ok ux-music-sidecar/internal/syncrunner 4.814s
```

### Refactor・回帰検査

profile 選択・peer download の検証処理・ローカル push の入力処理を共通化した。元ファイルや元カタログを置換せず、受信した rendition も同じ cache entry に揃えた。元 bytes の削除後にも rendition の source メタデータを保持し、再生回数の集計では同じ source と自己参照を重複計上しない。公式 YouTube はローカル補助ファイルがあっても転送しない。既存 fixture の自由文字列 `profile: "x"` は、enum 化に合わせて `original` にした。

- `internal/transcode/extra_test.go`: profile 間で同一 bytes を共有する場合の source 重複も検査。Go テスト用の子プロセスによる kill / reap、同時実行上限と shutdown、実 ffmpeg の単一 integration test。
- `command -v ffmpeg` は `/opt/homebrew/bin/ffmpeg`。実 ffmpeg のテストはファイルだけを変換し、音声デバイスを使用しない。ffmpeg がないホストでは `t.Skip`。他の新規テストは決定的な fake encoder を使う。
- 期待するサイズ・SHA-256 はテストコードで実データから計算する。
- runtime を構築する新規テストは `UXM_USER_DATA_PATH` を `t.TempDir()` に設定する。全体コマンドにも worktree 内の検証専用パスを渡した。

## 検証コマンドの前提

すべての Go 実行に `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を渡した。生成器・TS 検査は加えて `npm_config_cache=$PWD/.gocache/npm npm_config_offline=true`。この worktree の Node 依存がなかったため、既存のローカル npm cache から offline で復元した（`node-setup.txt`）。依存定義・lockfile は変更していない。

`tools/apigen` は独立 module であり、引数なし実行は対応していない。実際の再生成は `go run -C tools/apigen . generate`、照合は `go run -C tools/apigen . check`。未コミットの生成物は HEAD と差があるため、2 回目の再生成前後のファイル一覧・SHA-256 比較と `check` を使って冪等性を確認した。

全体の race 検査は既存の YAML 解析で長時間になる。3 分と 30 分の一括実行はタイムアウトしたため、通常テストは全件一括、契約の race は `go test ./internal/contracttest -run '^$' -list '^Test'` の全 52 件を重複のない 18 / 17 / 17 件に分けて実行する方式も使った。割当ては `contract-race-shards.json`、列挙元は `contract-test-list.txt`。skip やテストの変更で実行対象を減らしていない。

## 最終検証結果（2026-11-05 再実行）

最終受け入れだけを再実行し、今回は機能追加・実装変更を行っていない。以下のコマンド本体には、前述の Go 環境変数と検証専用の `UXM_USER_DATA_PATH` を渡した。再現用の一覧は [acceptance-commands.txt](acceptance-commands.txt)。

| 検査・コマンド本体 | exit code | 生ログ |
|---|---|---|
| `go run -C tools/apigen . generate` を 2 回 | 0 / 0 | [acceptance-apigen.txt](acceptance-apigen.txt) |
| 2 回目の前後で生成全 45 ファイルのパス・SHA-256 を比較 | 0 | 同上 |
| `go run -C tools/apigen . check` | 0 | 同上 |
| `go test -C tools/apigen -count=1 ./...` | 0 | 同上。TS 型検査・fixture 実行・Go fixture round trip を含む |
| `go test -p 2 -count=1 -timeout 45m ./internal/...` | 0 | [acceptance-internal.txt](acceptance-internal.txt) |
| `go test -race -count=1 -timeout 45m ./internal/transcode/... ./internal/media/... ./internal/mediadownloads/... ./internal/syncrunner/... ./internal/uploadservice/...` | 0 | [acceptance-services-race.txt](acceptance-services-race.txt) |
| `go test -race -count=1 -timeout 60m ./internal/contracttest -run "$contract_pattern"`、全 52 件を 3 分割 | 0 / 0 / 0 | [分割 1](acceptance-contract-race-1.txt)・[分割 2](acceptance-contract-race-2.txt)・[分割 3](acceptance-contract-race-3.txt) |
| `go test -race -count=1 -timeout 60m ./server`（他の全件検査と並行） | 1 | [acceptance-server-race.txt](acceptance-server-race.txt)。既知 metadata 失敗と CLI の 20 秒待機超過 |
| `go test -race -count=1 -timeout 10m -v ./server -run '^TestRunSyncCLIStandaloneHoldsInstanceLock$'` | 0 | [acceptance-cli-recheck.txt](acceptance-cli-recheck.txt)。45.90 秒で成功 |
| `go test -race -count=1 -timeout 60m ./server`（他の全件検査終了後の単独実行） | 1（指定済みの既知失敗のみ） | [acceptance-server-race-serial.txt](acceptance-server-race-serial.txt) |
| `go vet ./internal/... ./server ./cmd/...` | 0 | [acceptance-vet.txt](acceptance-vet.txt) |
| `go build -o /dev/null .` | 1 | [acceptance-build-plain.txt](acceptance-build-plain.txt)。未生成の renderer dist の embed 入力不足 |
| `go build -overlay "$PWD/.gocache/embed-check/overlay.json" -o /dev/null .` | 0 | [acceptance-build-overlay.txt](acceptance-build-overlay.txt)。代替の Go リンク検証。入力は [acceptance-overlay-input.txt](acceptance-overlay-input.txt) |
| `UXM_LEDGER_STRICT=1 go test -count=1 ./internal/contracttest -run TestLegacyCoverageLedger` | 0 | [acceptance-legacy-ledger.txt](acceptance-legacy-ledger.txt) |
| `go test -count=1 ./internal/contracttest -run TestClientDecisionLedger` | 0 | [acceptance-client-ledger.txt](acceptance-client-ledger.txt) |
| `go test ./internal/contracttest -run '^$' -list '^Test'`、`-race` 付きの列挙 | 0 / 0 | [通常](acceptance-list.txt)・[race](acceptance-race-list.txt)。52 件すべて一致 |
| 52 件の列挙・分割・実行正規表現の集合照合 | 0 | [coverage-52-audit.txt](coverage-52-audit.txt) |
| 全受け入れログ・52 件の個別結果・リンク・未確定項目の最終照合 | 0 | [acceptance-audit.txt](acceptance-audit.txt) |
| `git diff --check`、module / バイナリの差分検査、変更範囲検査 | 0 | [acceptance-scope.txt](acceptance-scope.txt) |

サーバー全体の最終単独実行では、`TestMetadataLibrarySaveFailureRestoresFiles` だけが失敗した。受け入れで除外指定された既知の失敗以外に失敗・data race はない。初回の並行実行で起きた CLI の 20 秒待機超過は、対象テスト再実行と最終の全件単独実行では再現しなかった。実装や待機時間を変えずに確認した。

通常 build の代わりに overlay 付き build で Go のリンクまで検証した。ホストでは renderer を生成してから通常 build を再確認する。未コミットの生成物は HEAD との diff を持つため、再生成の冪等性は 2 回目の前後を直接比較して確認した。`go test -list` 単独では既存 TestMain の operation 網羅検査が動くため、列挙には `-run '^$'` を併用した。

契約テスト全 52 件の定義ファイル・分割・結果は [coverage-52.md](coverage-52.md)。18 / 17 / 17 件、重複 0 件・未割当て 0 件であり、147 operation の網羅検査とは区別している。通常・race とも全 52 件が成功した。

再実行の末尾出力:

```text
generate_exit=0
generated_files=45
second_generate_exit=0
PASS: regeneration left all 45 generated files byte-for-byte unchanged
idempotence_exit=0
Generated files match the contract.
check_exit=0
ok  ux-music/tools/apigen 19.797s
exit=0
```

```text
ok  ux-music-sidecar/internal/transcode 19.286s
ok  ux-music-sidecar/internal/media 18.597s
ok  ux-music-sidecar/internal/mediadownloads 99.493s
ok  ux-music-sidecar/internal/syncrunner 410.233s
ok  ux-music-sidecar/internal/uploadservice 19.322s
exit=0
```

```text
main.go:25:12: pattern all:src/renderer/dist: no matching files found
exit=1
```

通常の internal 全件の末尾:

```text
ok  	ux-music-sidecar/internal/transcode	3.586s
ok  	ux-music-sidecar/internal/uploadservice	11.969s
ok  	ux-music-sidecar/internal/uxsync	0.510s
ok  	ux-music-sidecar/internal/wailsapi	0.640s
ok  	ux-music-sidecar/internal/youtube	0.397s
exit=0
```

契約 race 分割 1 の末尾（18 件）:

```text
ok  	ux-music-sidecar/internal/contracttest	1308.205s
exit=0
```

契約 race 分割 2 の末尾（17 件）:

```text
ok  	ux-music-sidecar/internal/contracttest	2090.017s
exit=0
```

契約 race 分割 3 の末尾（17 件）:

```text
ok  	ux-music-sidecar/internal/contracttest	1504.772s
exit=0
```

CLI 対象テスト再実行の末尾:

```text
=== RUN   TestRunSyncCLIStandaloneHoldsInstanceLock
--- PASS: TestRunSyncCLIStandaloneHoldsInstanceLock (45.90s)
PASS
ok  	ux-music-sidecar/server	47.619s
exit=0
```

サーバー全体の最終単独実行（失敗名と末尾）:

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.16s)
FAIL
FAIL	ux-music-sidecar/server	1234.688s
FAIL
exit=1
```

## 生成型の変更

| 型・フィールド | クライアント側の変更 |
|---|---|
| `MediaProfile` | `original`, `aac_128`, `aac_192`, `aac_256`, `aac_320`, 既存の `mp3_320` |
| `MediaResolve.acceptedProfiles` | 自由文字列配列から MediaProfile 配列へ |
| `MediaReady.profile` | 自由文字列から MediaProfile へ。AAC の Content-Type は `audio/mp4`、renditionId は `aac_<kbps>` |
| `EngineProfile.acceptedProfiles` | MediaProfile 配列へ |
| `CachePolicy.preferredProfile` | MediaProfile へ |
| `CachePolicyPatch.preferredProfile` | StringPatch から MediaProfilePatch へ。set の value も enum |
| `DownloadCreate.profile` | 任意の MediaProfile を追加。省略時は cache policy、初期値は original |
| `UploadRendition` | source: Asset、profile: MediaProfile、任意の trackId。元データとアップロードした rendition を関連付ける |
| `UploadCreate.rendition` | 任意の UploadRendition を追加。sync push の内部経路で使用 |
| `MediaResolution` | ready / preparing / unavailable の形は既存のまま。preparing.jobId の完了後に再解決する |

Swift は生成 package の schema enum、TS は生成 union を使う。Go は既存サービスの string API と接続するため `x-go-type: string` による alias としたが、契約の enum 検証は有効。operation は 147 のまま。C ABI の形は変更していない。

## 判断・既存実装との差異

- `mp3_320` は旧 CachePolicy の実際の出力値として既存だった（`internal/migration/settings.go` と `TestCodeOnlySettingsMigration`）。自由文字列だったこの値を削除せず、条件付き保持の判断を適用した。既存の MP3 320 kbps を維持し、新たな codec は追加していない。migration 自体は変更していない。
- 元ファイルが AAC / M4A でも、新しい変換では常に encode する。既存メタデータだけでは AAC-LC・実 bitrate・コンテナ条件を確実に判定できないため。確定した rendition の再利用は encode しない。
- SyncPolicy の encoding は既存の DiscEncoding の形を保った。AAC の bitrate 省略時は 256。既存の lossless 指定は original 扱いとして既定動作を維持する。MP3 は既存の 320 のみを扱う。
- 内部変換ジョブは既存の `downloadTracks` ジョブ種別を利用し、元 Asset と profile を private input に保持する。進捗は既存 DownloadProgress、完了は既存 jobs.completed を使う。
- 共有変換器は factory 用の repository port に Provider を添えて渡す。runtime の repository 参照は legacy store と同じハンドルを保持する。範囲外の composition factory の変更や、依存を引くためのグローバル registry を避けるための接続方法。
- API の AssetRef.renditionId を指定した解決にも対応する。ready の assetId は元 Asset、SHA-256 / byteSize / ETag は実際に配信する rendition のもの。

## ホストでの確認

1. 実際の renderer をビルドしたうえで通常の `go build -o /dev/null .`。この worktree は `src/renderer/dist` が未生成なので、ここでは frontend を変更せず overlay による Go リンク検証を併用した。
2. 生成 Swift package と全 Xcode scheme のビルド、Swift fixture decode。Swift / Xcode は今回実行していない。TS fixture は生成器テスト内で実行する。
3. iPhone の品質 128 / 192 / 256 / 320 を `DownloadCreate.profile` に渡し、容量・再ダウンロード・offline 再生を確認する。
4. TV から `aac_*` を要求し、preparing → job 完了 → ready → Range seek を確認する。別の live-stream profile はない。
5. AAC push 後、受信ホストで元カタログの identity が保たれ、同じ profile を再解決できること。AssetId をまだ持たない参照ファイルも対象にする。
6. 実 ffprobe で 4 bitrate の AAC-LC / 44.1 kHz / stereo / M4A を確認し、実機で長い曲の seek・音質・取消し・終了を確認する。
7. cache quota を小さくし、eviction と lease 保護、空き容量不足、runtime 再起動後の cache hit を確認する。

## 残るリスク

- 既存 CLI テストの 20 秒待機制限は、重い検査を並行実行した際に一度超過した。当該 CLI テストは、対象テストの再実行と、ほかの検査が完了した後のサーバー全件単独実行の両方で成功した。ホストでも全件検査を順番に実行して確認する。

- 実機でのデコード・連続再生・品質の聴感確認はホスト側の確認対象。代わりに、ここでは生成コンテナの faststart と AAC sample entry、HTTP Range、サイズ・hash を検査した。
- 変換失敗は同じ runtime 内で記憶する。ffmpeg の導入や一時障害・容量不足の解消後に同じキーを再試行するには runtime を再起動する。失敗 cache の再試行方針は将来の改善候補。
- 取消しが rename 後・repository commit 前に勝った場合、ready entry は残らないが、確定先の参照なし blob は次の起動時回収まで残り得る。ユーザーへ部分ファイルを配信しない。
- AAC だけを push した場合、元の original bytes は受信側にない。受信側は転送 profile を acceptedProfiles に含めるか、downloadTracks に profile を渡す必要がある。
- Job と関連付け metadata の保持上限は、既存の Phase 3 からの保持方針と同じ課題が残る。音声 bytes 自体は既存 quota / eviction の対象。

## コミット案

1. `test: AAC rendition と同期 push の品質指定を検証`
2. `feat: AAC 変換をメディア解決と同期 push の共有キャッシュへ接続`
3. `docs: P4-T1 の検証結果とクライアント移行手順を記録`
