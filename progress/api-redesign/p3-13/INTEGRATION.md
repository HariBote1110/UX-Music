# P3-13 媒体ダウンロード・キャッシュ・先読み

## 接続する API

`mediadownloads.New(Options{Repository, Clock, Random, Jobs, Blobs, Peers, Leases, Sessions, HostDeviceID, FreeSpace})` は `*Service` を返す。時計・乱数の省略時は `time.Now`・`crypto/rand.Reader` を使う。

- `DownloadTracks(ctx, application.Caller, api.DownloadTracksRequest) (api.Job, error)` と `EvictCache(ctx, application.Caller, api.EvictCacheRequest) (api.Job, error)` は既存 MediaService のシグネチャに一致する。ResolveMedia / InspectMedia は既存 media.Service に委譲する合成ポートが必要。
- `PlanPrefetch(ctx, Caller, api.PlanPrefetchRequest) (api.TransferPlan, error)`、`GetCache(ctx, Caller, api.GetCacheRequest) (api.CacheState, error)`、`SetCachePolicy(ctx, Caller, api.SetCachePolicyRequest) (api.CacheState, error)` を公開した。P3-16 がポートへ追加する。
- `Reconcile(ctx) (ReconcileReport, error)` を起動時、要求受付前に呼ぶ。中断した evicting entry を最大200件ずつ1 commit（ChangeLog・内部 Receipt 付き）で修復し、参照のない最終 blob を回収する。報告は RestoredEntries / DeletedEntries / DeletedBlobs。
- `Touch(ctx, assetID) error` は ready entry のアクセス時刻を1分以上経過した場合だけ更新する。メディアの正常なローカル読取りから呼ぶ。
- `WithLeaseGuard(ctx, func() error) error` は lease 発行と排除を同じロックで直列化する補助メソッド。callback 内で本サービスの別メソッドを呼ばない。Touch は callback 完了後に呼ぶ。

## P3-16 が渡すもの

- Repository と Jobs はアプリ共通のインスタンス。Jobs は `AcceptInCommit` / `Start` だけの狭い interface。起動時の jobs.Recover と終了時の jobs.Close は合成側が管理する。
- Blobs は P3-15 と**同じ** `*uploadservice.FileBlobStore` インスタンスを渡す。本 package の BlobStore interface を満たすことをコンパイル時に検証し、同じバイト列を uploadservice の公開 API から登録する試験でも同一 AssetId を確認した。
- Leases は `ActiveLease(assetID) bool`。P3-INF の `media.Service.ActiveLease` を接続する。期限切れ、失効、更新を含む有効性を判断すること。
- lease 発行全体を WithLeaseGuard で囲むこと。bool の ActiveLease を確認するだけでは、確認直後に発行される lease と blob 削除の競合を防げない。この guard と既存 lease の照会を併用すると、発行と排除を直列化できる。正常 read 後の Touch も接続する。
- Sessions は `ReadQueue(ctx, Caller, repository.Snapshot, sessionID) (api.PlaybackQueueRecord, error)`。渡した Snapshot から読み、Caller の session 所有権を検査する adapter。サービス側で別 Snapshot を開かない。
- FreeSpace はキャッシュの blob volume の空き容量を返す。P3-11 のプラットフォーム実装と接続し、パスは公開 DTO に含めない。HostDeviceID は安定したホストの DeviceId。
- Peers の本番実装は `NewHTTPSPeerMedia(PeerOptions{Repository, Secrets})`。Secrets は `Get(reference) ([]byte, error)` のみ。P3-17 が Credentials に保存した SecretRef と同じ SecretStore を渡す。

## ダウンロードと保存

対象はこのホストだけで、別 targetDeviceId は Job 受付前に invalid_request。local の生きた FileLocator または blob が存在する ready entry は転送を省略する。catalogue replica は ReplicaProvenance の originDeviceId / originTrackId から owning peer に解決する。quarantined は取得しない。未解決曲は not_found の失敗項目として残す。

peer は resolveMedia の original profile / download purpose、次に lease URL の readMedia を呼ぶ。PeerAuthorisations の保存済み address / SPKI fingerprint と Credentials の SecretRef を利用する。HTTPS の全接続で TLS 1.3 と SPKI SHA-256 を検証し、redirect と環境 proxy を無効化する。Range 応答の status / Content-Length / Content-Range / ETag を検証する。初回 address の接続失敗時に別 address を順に試す機能と lease 期限切れ時の再解決は未実装。

中断時は受信済みの64 KiB以下のチャンクを staging に確定し、次の Range をその offset から再開する。最大4回の読取り試行。プロセス再起動をまたぐ転送再開ではなく、同じ Job 内での中断再開に対応する。全体をストリームで SHA-256 検証し、peer の ETag / Sha256 / AssetId と一致したものだけ Promote する。AssetId は P3-15 と同じ `ast_` + SHA-256先頭32桁。hash 不一致・取消し時は staging を除去する。

Asset、ready CacheEntryRecord、Track.source.assetId と revision、JobItemPage、JobDefinition、JobRecord、各 entity の ChangeLog、batch Receipt を同じ commit で確定する。キャッシュ replica の FileLocator は作らない。P3-INF の media が source.assetId から ready blob を配信する。既存のローカル FileLocator は維持する。ReplicaProvenance は維持する。Track.availability は保存索引として使わない。これにより既存 librarycatalog の availability 投影と media の track 解決に接続できる。

1 batch は1項目（契約上限200以下）。キャンセルより前に確定した項目は保持し、Cancel の repository revision が先なら後続の項目・asset の commit を拒否する。受付は Job と Request Receipt を AcceptInCommit で原子的に保存する。Job の durable progress と最終通知は jobs に従う。batch ごとの独立 progress 通知は発行しない。

各転送前に `freeBytes - transferBytes >= minimumFreeBytes` と ready entry 合計に対する quota を検査する。失敗は insufficient_storage の項目とし、次の曲へ進む。サービス内の転送・排除は直列化する。別サービスによる同時ディスク使用まで予約する仕組みはないため、書込み時の ENOSPC も同じエラーへ変換する。

## キャッシュ方針と排除

CacheState.revision は request Snapshot の repository revision。usedBytes は ready CacheEntryRecord の合計、freeBytes は FreeSpace から返す。Settings.cache を typed Set / Clear で更新し、Settings・ChangeLog・Receipt を1 commit に保存する。Clear は既存 migration と同じ既定値（minimumFreeBytes=0、quotaBytes=0、manual、original）へ戻す。quotaBytes=0 は上限なしと解釈し、正の quota がある場合は minimumFreeBytes 未満への quota 設定を拒否する。

trackIds 指定時は対応する cached asset だけを選び、明示した pinned も対象にする。未指定時は pinned と active lease を skipped 項目として報告し、LRU または leastPlayed で空き容量の目標まで削除する。各候補の前に FreeSpace を再計測し、削除した byte 数から空き容量を推定しない。manual の暗黙選択は受付前に invalid_request。leastPlayed はその asset を参照する曲の TrackStatistics.playCount を合計し、同数なら最終アクセス時刻、さらに AssetId で決める。LRU の同時刻も AssetId 順。

排除は ready→evicting の commit、共有ストアの `WithBlobLock(hash)` 内での参照・lease 再検査と `DeleteBlob`、項目と cache entry 削除の commit の順。FileLocator または ready entry が同じ hash を参照する場合は削除せず skipped にし、entry を ready に戻す。ロック取得前に対象自身が ready に戻された場合も保護する。FileLocator は track の source.assetId と内部パス・内容 hash から判定し、実ファイルが消えた locator も source の関連付けがあれば保護する。Asset descriptor は locator 参照がなければ排除時に削除する。

I/O 失敗または最後の参照・lease 再検査で拒否された entry は項目と一緒に ready に戻す。削除と repository commit の間の停止・取消しで残った evicting は `Reconcile` が修復する。blob があれば ready、なければ entry を削除する。Asset descriptor が欠けた evicting は internal_error として保持し、推測で削除しない。

孤立回収は `ListBlobs` の最終 blob だけを対象に、hash の guard 内で新しい Snapshot から Asset / FileLocator / 全状態の CacheEntryRecord と active lease を再確認する。upload staging は列挙・削除しない。StatBlob は欠損と I/O エラーを区別できないため、復旧時の存在判定も ListBlobs を使う。既存 Asset descriptor がある blob はキャッシュ entry がなくても保持する。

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
- P3-INF の DeleteBlob / ListBlobs / WithBlobLock を採用済み。アップロード側の interface は編集していない。共有 store のコンパイル時適合検査を本体にも配置した。
- P3-16: media の ActiveLease、WithLeaseGuard、Touch、queue 認可、SecretStore、共有 blob store、実 FreeSpace、キャッシュ変更→availability イベント、起動時 Reconcile を接続する。FileLocator / Credentials 等の private ChangeLog を公開イベントに丸ごと露出しないこと。
- P3-11: キャッシュ volume の FreeSpace adapter を供給する。file grant は本 unit では使わない。
- P3-C: 追加 schema の依頼なし。source.assetId と FileLocator の既存配置を利用する。quota=0 の無制限解釈と先読みの200件打切りは契約説明に明記する余地がある。
- deviceservice.PinningClient は認証付き byte stream の公開 API がないため、pin 検証用 transport 設定を複製した。P3-16 で共通 client にまとめられる。

## 検証と引継ぎ

今回の Red / Green / 整理、実出力、日本語コミット案は [RF2D-REPORT.md](RF2D-REPORT.md)。go.mod / go.sum と担当外ファイルは編集していない。git commit は実行していない。

起動時 Reconcile は要求受付前に行う。共有 store のロックは同一インスタンス・同一プロセスに限る。Promote 完了後から別サービスの metadata commit までの区間を含む公開の原子性は、このロックだけでは保証できないため P3-16 で確認する。実プロセス停止・電源断、実ディスク容量変動、transport 経由の blob fallback と availability 投影、TLS・SecretStore の更新を統合時に検証する。
