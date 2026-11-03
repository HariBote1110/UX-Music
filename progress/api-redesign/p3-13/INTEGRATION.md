# P3-13 媒体ダウンロード・キャッシュ・先読み

## 接続する API

`mediadownloads.New(Options{Repository, Clock, Random, Jobs, Blobs, Peers, Leases, Sessions, HostDeviceID, FreeSpace})` は `*Service` を返す。時計・乱数の省略時は `time.Now`・`crypto/rand.Reader` を使う。

- `DownloadTracks(ctx, application.Caller, api.DownloadTracksRequest) (api.Job, error)` と `EvictCache(ctx, application.Caller, api.EvictCacheRequest) (api.Job, error)` は既存 MediaService のシグネチャに一致する。ResolveMedia / InspectMedia は既存 media.Service に委譲する合成ポートが必要。
- `PlanPrefetch(ctx, Caller, api.PlanPrefetchRequest) (api.TransferPlan, error)`、`GetCache(ctx, Caller, api.GetCacheRequest) (api.CacheState, error)`、`SetCachePolicy(ctx, Caller, api.SetCachePolicyRequest) (api.CacheState, error)` を公開した。P3-16 がポートへ追加する。
- `Touch(ctx, assetID) error` は ready entry のアクセス時刻を1分以上経過した場合だけ更新する。メディアの正常なローカル読取りから呼ぶ。
- `WithLeaseGuard(ctx, func() error) error` は lease 発行と排除を同じロックで直列化する補助メソッド。callback 内で本サービスの別メソッドを呼ばない。Touch は callback 完了後に呼ぶ。

## P3-16 が渡すもの

- Repository と Jobs はアプリ共通のインスタンス。Jobs は `AcceptInCommit` / `Start` だけの狭い interface。起動時の jobs.Recover と終了時の jobs.Close は合成側が管理する。
- Blobs は P3-15 と**同じ** `*uploadservice.FileBlobStore` インスタンスを渡す。本 package の BlobStore interface を満たすことをコンパイル時に検証し、同じバイト列を uploadservice の公開 API から登録する試験でも同一 AssetId を確認した。
- Leases は `ActiveLease(assetID) bool`。既存 media に照会 API がないので P3-16 が追加・接続する。期限切れ、失効、更新を含む有効性を判断すること。
- lease 発行全体を WithLeaseGuard で囲むこと。bool の ActiveLease を確認するだけでは、確認直後に発行される lease と blob 削除の競合を防げない。この guard と既存 lease の照会を併用すると、発行と排除を直列化できる。正常 read 後の Touch も接続する。
- Sessions は `ReadQueue(ctx, Caller, repository.Snapshot, sessionID) (api.PlaybackQueueRecord, error)`。渡した Snapshot から読み、Caller の session 所有権を検査する adapter。サービス側で別 Snapshot を開かない。
- FreeSpace はキャッシュの blob volume の空き容量を返す。P3-11 のプラットフォーム実装と接続し、パスは公開 DTO に含めない。HostDeviceID は安定したホストの DeviceId。
- Peers の本番実装は `NewHTTPSPeerMedia(PeerOptions{Repository, Secrets})`。Secrets は `Get(reference) ([]byte, error)` のみ。P3-17 が Credentials に保存した SecretRef と同じ SecretStore を渡す。

## ダウンロードと保存

対象はこのホストだけで、別 targetDeviceId は Job 受付前に invalid_request。local の生きた FileLocator または blob が存在する ready entry は転送を省略する。catalogue replica は ReplicaProvenance の originDeviceId / originTrackId から owning peer に解決する。quarantined は取得しない。未解決曲は not_found の失敗項目として残す。

peer は resolveMedia の original profile / download purpose、次に lease URL の readMedia を呼ぶ。PeerAuthorisations の保存済み address / SPKI fingerprint と Credentials の SecretRef を利用する。HTTPS の全接続で TLS 1.3 と SPKI SHA-256 を検証し、redirect と環境 proxy を無効化する。Range 応答の status / Content-Length / Content-Range / ETag を検証する。初回 address の接続失敗時に別 address を順に試す機能と lease 期限切れ時の再解決は未実装。

中断時は受信済みの64 KiB以下のチャンクを staging に確定し、次の Range をその offset から再開する。最大4回の読取り試行。プロセス再起動をまたぐ転送再開ではなく、同じ Job 内での中断再開に対応する。全体をストリームで SHA-256 検証し、peer の ETag / Sha256 / AssetId と一致したものだけ Promote する。AssetId は P3-15 と同じ `ast_` + SHA-256先頭32桁。hash 不一致・取消し時は staging を除去する。

Asset、ready CacheEntryRecord、FileLocator、Track.source.assetId と revision、JobItemPage、JobDefinition、JobRecord、各 entity の ChangeLog、batch Receipt を同じ commit で確定する。FileLocator のパスはホスト内部の既存 x-internal record にだけ保存する。ReplicaProvenance は維持する。Track.availability は保存索引として使わない。これにより既存 librarycatalog の availability 投影と media の track 解決に接続できる。

1 batch は1項目（契約上限200以下）。キャンセルより前に確定した項目は保持し、Cancel の repository revision が先なら後続の項目・asset の commit を拒否する。受付は Job と Request Receipt を AcceptInCommit で原子的に保存する。Job の durable progress と最終通知は jobs に従う。batch ごとの独立 progress 通知は発行しない。

各転送前に `freeBytes - transferBytes >= minimumFreeBytes` と ready entry 合計に対する quota を検査する。失敗は insufficient_storage の項目とし、次の曲へ進む。サービス内の転送・排除は直列化する。別サービスによる同時ディスク使用まで予約する仕組みはないため、書込み時の ENOSPC も同じエラーへ変換する。

## キャッシュ方針と排除

CacheState.revision は request Snapshot の repository revision。usedBytes は ready CacheEntryRecord の合計、freeBytes は FreeSpace から返す。Settings.cache を typed Set / Clear で更新し、Settings・ChangeLog・Receipt を1 commit に保存する。Clear は既存 migration と同じ既定値（minimumFreeBytes=0、quotaBytes=0、manual、original）へ戻す。quotaBytes=0 は上限なしと解釈し、正の quota がある場合は minimumFreeBytes 未満への quota 設定を拒否する。

trackIds 指定時は対応する cached asset だけを選び、明示した pinned も対象にする。未指定時は pinned と active lease を skipped 項目として報告し、LRU または leastPlayed で空き容量の目標まで削除する。各候補の前に FreeSpace を再計測し、削除した byte 数から空き容量を推定しない。manual の暗黙選択は受付前に invalid_request。leastPlayed はその asset を参照する曲の TrackStatistics.playCount を合計し、同数なら最終アクセス時刻、さらに AssetId で決める。LRU の同時刻も AssetId 順。

排除は ready→evicting の commit、blob 削除、項目と cache entry 削除の commit の順。FileLocator がなお asset を参照している場合は Asset descriptor を保持する。Track.source.assetId による参照は、locator の実ファイルが既に消えていても保持する。外部のローカルコピーも内容 hash で参照判定する。FileLocator を消していない cache 由来の曲は、排除後も provenance から再取得できる。削除後の locator は生きたファイルとは判定されない。

I/O 失敗または最後の lease 再検査で拒否された entry は項目と一緒に ready に戻す。ただし削除と repository commit の間のプロセス停止・取消しは完全なファイルシステムトランザクションにはならない。evicting が残る場合の起動時照合と未参照 blob の回収は P3-16 で統合する必要がある。upload の staging と共有するため、全 staging を一括削除してはならない。

## 先読みの順序と P3-08

現在 entry から保存済み PlayOrder の後方へ進む。shuffle は playback が生成した PlayOrder をそのまま使用し、この package では引き直さない。repeat=off は末尾で停止、all は先頭へ一度だけ折り返し、one は現在 entry だけ。各 queue entry は一度まで、同じ曲の別 entry は残す。PlayOrder が空なら Entries の保存順を使う。現在 entry が未設定なら先頭から開始する。

配信可能な file track のみを最大200件含める。生きた locator は TrackMediaRef、locator がなくても ready blob がある場合は AssetRef。公式 YouTube と locator / ready cache のない catalogue replica は既存 media が配信できないため除外する。先読み計画は転送せず Receipt だけを1 commit に保存する。200件を超える継続 page は作らない。

P3-08 の pull は次の interface を使用できる。

```go
type Downloader interface {
    DownloadTracks(context.Context, application.Caller, api.DownloadTracksRequest) (api.Job, error)
}
```

sync runner が catalogue import 後のホスト側 TrackId と targetDeviceId=HostDeviceID、安定した RequestID を渡す。返却された Job の追跡・取消しは共通 jobs.Service。originTrackId をそのままホスト側 TrackId として渡さない。

## 冪等性・契約との差分と依頼

- mutation の RequestID は必須。principal kind / device / credential generation、operation、RequestID に束縛する。同一キー・同一入力は初回応答を返して commit しない。入力違いは precondition_failed。競合時は新しい Snapshot で最大8回再評価し、上限で resource_busy。
- P3-00 の「cache collection 未定」は HEAD の CacheEntryRecord / CacheEntries で解消済み。新 collection・schema・module は追加していない。
- P3-15 の FileBlobStore には blob の削除メソッドがない。既存 BlobPath から内部パスを取得し os.Remove する選択をした。共有ストアの管理 API に DeleteBlob / 耐久削除を追加する場合はここを差し替える。P3-15 の Promote と排除の同時実行に対する共通ロックも、その共有ストア境界で統合する必要がある。アップロード側の interface は編集していない。
- P3-16: media の lease 照会、WithLeaseGuard、Touch、queue 認可、SecretStore、共有 blob store、実 FreeSpace、キャッシュ変更→availability イベント、evicting 回復を接続する。FileLocator / Credentials 等の private ChangeLog を公開イベントに丸ごと露出しないこと。
- P3-11: キャッシュ volume の FreeSpace adapter を供給する。file grant は本 unit では使わない。
- P3-C: 追加 schema の依頼なし。source.assetId と FileLocator の既存配置を利用する。quota=0 の無制限解釈と先読みの200件打切りは契約説明に明記する余地がある。
- deviceservice.PinningClient は認証付き byte stream の公開 API がないため、pin 検証用 transport 設定を複製した。P3-16 で共通 client にまとめられる。

## TDD 記録

### Red

変更: service_test.go（ダウンロード、容量、cache policy、先読み、排除のテスト）。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/mediadownloads -count=1
```

出力（exit 1、主要部分）:

```text
internal/mediadownloads/service_test.go:30:7: undefined: New
internal/mediadownloads/service_test.go:30:11: undefined: Options
FAIL ux-music-sidecar/internal/mediadownloads [build failed]
FAIL
```

提案コミット: `test: 媒体キャッシュと先読みの仕様テストを追加`

### Green

変更: service.go、download.go、eviction.go、prefetch.go、peer.go、peer_test.go、service_test.go。

peer adapter のテストも先に実行し、`undefined: NewHTTPSPeerMedia` / `undefined: PeerOptions` の Red を確認した。実装後、同じ package 全体のコマンドで次を確認した。

```text
ok  ux-music-sidecar/internal/mediadownloads 7.756s
```

追加の回帰 Red と修正:

```text
--- FAIL: TestDownloadReadyCacheAndReplay (0.47s)
    service_test.go:424: missing durable track asset association
--- FAIL: TestPrefetchSkipsUnresolvableReplica (0.50s)
    service_test.go:552: host cannot resolve a catalogue-only replica
--- FAIL: TestDownloadResultPage (0.49s)
    service_test.go:553: revision_conflict: revision conflict
--- FAIL: TestEvictNamedPinnedWithoutLocator (0.43s)
    service_test.go:795: []
```

追加の回帰 Red（後続の修正前に実行）:

```text
--- FAIL: TestDownloadCancellation (0.44s)
    service_test.go:593: cancelled job changed acceptance replay
--- FAIL: TestDownloadOwnsRequest (0.18s)
    service_test.go:878: [{0x14001e6e4b0 transfer_00000000000000000000 <nil> failed}]
--- FAIL: TestEvictionUsesMeasuredFreeSpace (0.50s)
    service_test.go:902: stopped before measured free space reached target [{<nil> transfer_00000000000000000000 0x14002303650 succeeded}]
--- FAIL: TestAssetReferenceSurvivesMissingLocatorFile (0.45s)
    service_test.go:952: descriptor removed while a file locator still references it
```

各回帰は個別の `go test ./internal/mediadownloads -run <テスト名> -count=1`（同じ Go 環境変数）で確認した。source.assetId の保存、解決不能 replica の先読み除外、最終 Job revision の PageRef、locator のない明示 asset の選択を修正した。

提案コミット: `feat: ホスト媒体ダウンロードとキャッシュ管理を実装`

### Refactor・受入検証

変更: service.go（契約 schema 読込の共有・エラー変換）、eviction.go（asset 索引の利用）、download.go（既存 ready cache / pin）、service_test.go、peer_test.go、本書。

実 repository・固定時計を使用し、Job 入力の所有権・取消し後の受付再送・削除後の空き容量の実測にも回帰 Red を確認して修正した。Job 入力の slice は受付時に複製し、呼出元の後続変更と runner が共有しない。取消し済み Job の再送も初回 queued 応答を復元する。返却 DTO と保存 entity を OpenAPI の該当 schema で検証する。内容 hash・byte 数・順序は入力から計算する。受付の原子性、項目と asset の同時 commit、upload との asset 一致、Range 再開、取消し、revision 競合8回、lease 発行との直列化も検証する。

最終コマンドと出力は下記の受入結果を参照。

提案コミット: `refactor: 媒体キャッシュの競合制御と契約検証を整理`

## 受入結果とホスト側での確認

最終受入コマンド（両方 exit 0）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/mediadownloads -count=1 -race
```

```text
ok  ux-music-sidecar/internal/mediadownloads 40.111s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/mediadownloads
```

出力なし。変更は internal/mediadownloads/** と progress/api-redesign/p3-13/** のみ。go.mod / go.sum は変更していない。コミットは行っていない。

ホスト側では全 worker 統合後の build / test、実 SecretStore と peer token の rotation / revoke、実 TLS 接続、長時間転送での lease 期限と再試行、ディスク容量変動、クラッシュ後の evicting / orphan 照合、HTTP・bridge・Wails の DTO とイベントを確認する。Swift・Xcode・実機はこの作業では実行していない。既知の legacy server 赤テストと他 worker の package は実行・変更していない。
