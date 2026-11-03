# P3-08 Sync runner の統合

`internal/syncrunner` に RunSync、ProposeSyncMutation、GetSyncPolicy、SetSyncPolicy、SetSyncPeerAuthorisation を実装した。前二者は既存 application.SyncService にそのまま適合する。新しい collection、schema、module は追加していない。署名は使わない。契約差異がある経路は、以下の制約を残している。

## コンストラクターと P3-16 の配線

```go
runner := syncrunner.New(syncrunner.Options{
    Repository: repo,
    Clock: clock,
    Random: random,
    Jobs: runnerJobs,
    Protocol: protocol,
    Peers: peerClient,
    Downloader: downloader,
    Uploader: uploads,
    HostDeviceID: hostDeviceID,
    FreeSpace: freeSpace,
})
```

New は `*Service` を返す。Clock は省略時 time.Now、Random は crypto/rand.Reader。Random へのアクセスは直列化する。Repository と HostDeviceID は全サービス共通で、ID はサービスの寿命中に変更しない。Job 操作には Jobs が必須。RunSync には Protocol と Peers も必須。FreeSpace は Settings.cache.minimumFreeBytes の判定に使うので、本番では必ず注入する。未保存 Settings の閾値は0で、空き容量が0以下なら停止する。

| 依存 | 注入するもの |
|---|---|
| Protocol | P3-18 の `*syncprotocol.Service`。5操作のポートを package 内で宣言し、テストで適合を検査する |
| Jobs | AcceptInCommit と Start。通常は共通 `*jobs.Service` を以下の通知アダプターで包む |
| Peers | `NewPeerClient(PeerClientOptions{Repository: repo, Secrets: secrets, Clock: clock})`。テストでは別 repository の実 syncprotocol.Service に接続する |
| Downloader | P3-13 の DownloadTracks。application.MediaService と同じ署名だけに依存する |
| Uploader | P3-15 の `*uploadservice.Service`。OpenAsset で原本を開く。リモートへの書込みは PeerSync の upload 操作を使う |
| Secrets | deviceservice／pairingservice と共通の SecretStore。PeerClient が使うのは Get だけ |

runner が entity と Job の終端状態を原子的に保存する箇所では、jobs.Service の Finish は後から終端状態を上書きしない。このため **runnerJobs は jobs.Notifier も実装し、共通 jobNotifier に委譲すること**。runner は Commit 成功後、終端 Job を `Notify(jobs.Notification{Job: j, Lane: "invalidation"})` で通知する。進捗は既存 JobHandle.ReportProgress を使用する。通知から repository.Subscribe 内への Commit 呼出しは行わない。

```go
type syncRunnerJobs struct {
    *jobs.Service
    Notifier jobs.Notifier
}
func (j syncRunnerJobs) Notify(n jobs.Notification) {
    j.Notifier.Notify(n)
}
```

埋込みにより Cancel も公開すること。親 run の取消し時は、そのメソッドを使って待機中の download 子 Job も取消す。通知と Cancel を持たず AcceptInCommit／Start だけを実装した依存では、この二つの補助機能は接続されない。

P3-16 は起動時の jobs.Recover の後、公開受付を開始する。RunAuto(ctx) を定期処理と peer 発見時に呼ぶ。サービス自身はスケジューラーや常駐 goroutine を作らない。enabled=false は何もしない。policy.peerIds だけを対象にし、同じ peer に queued/running/waitingForOwner の run がある場合は重複起動しない。この検査は永続 JobDefinition と repository revision に基づき、同じ repository の別サービス間でも競合時に再検査する。

終了時はスケジューラーを止め、jobs.Service.Close で runner と子 Job を終了・回収してから repository を閉じる。終了処理の context は各 peer client／downloader でも尊重すること。

## 設定・認可・受理

- GetSyncPolicy は一つの Snapshot で読む。未作成は enabled=false、peerIds=[]、direction=both、catalogueOnly=false、encoding=flac、revision=0。
- SetSyncPolicy は policy.revision と expectedRevision を比較する。peerIds は Devices、Credentials、PeerAuthorisations が存在し、失効・期限切れでない peer に限定する。
- SyncPolicyRecord.policy と encoding を同時に書く。catalogueOnly は mode=catalogOnly、それ以外は push→push、pull→pull、both→auto。既存 limits は保持する。
- SetSyncPeerAuthorisation は local または devices.manage の保持者。対象 record がなければ not_found。authorisation.peerDeviceId と record.deviceId、authorisation.mayRelay と record.relayAllowed を常に一致させる。未設定 authorisation の revision は0。更新時刻も同じ Commit に保存する。
- 設定変更は entity、同内容の ChangeLog、Receipt を一回の Commit にまとめる。ExpectedRevision 競合だけ、新しい Snapshot から最大8回再試行し、上限は resource_busy。
- 冪等キーは Caller.RequestID を principal kind／device ID／credential generation に結合する。操作と入力も保存する。同じキー・入力は保存結果を返し、異なる操作・入力は precondition_failed、空キーは invalid_request。
- Job 受理は AcceptInCommit。Receipt、JobDefinition、JobRecord と run の encoding 記録を同じ受理 Commit にまとめる。再送は受理時の queued DTO を復元する。Start は受理後、共通 jobs 基盤に委譲する。
- jobs 基盤自身が追加する受理・進捗の JobDefinition ChangeLog がない点は P3-17 と同じ既存差異。P3-16 で jobs 側の共通処理に追加すること。runner 自身の変更には全 entity の ChangeLog を付けている。

## pull・push・媒体・再開

run は peer と direction の組ごとに JobItem を保存する。both は pull→push。preparing、transferring、verifying、committing の SyncTransferProgress を ReportProgress する。媒体のない準備段階は renditionId=original を使う。

pull のローカル import は、保存された peer の scopes と credential generation を使う DevicePrincipal として Protocol を呼ぶ。local principal に昇格しない。最初の pull と cursor_expired では相手に snapshot を作らせ、固定ページを検証・走査した後、保持中の実 delta を最初から再生する。snapshot の entity identity／owner revision を保持し、対応する真正な delta が不足していれば cursor を進めず resync_required とする。集合のメモリは snapshot の entity 数に比例する。snapshot の不足については下記を参照。

push は相手の DevicePrincipal としてローカル Protocol.ListSyncChanges を呼び、その変更を PeerSync.ImportSyncChanges に送る。batch は origin ごと、最大200件。同じ制約で pull も import する。受信結果の ack は送信元 host の origin に一致する場合だけ、送信側の changes cursor を checkpoint に入れて AckSyncChanges へ渡す。relay origin の ack を送信元 host の stream の ack に読み替えない。疎な sequence の prefix を推測で進めない。

pull cursor の保存先は `syncCheckpoints[peerId+"/pull:"+peerId]`、checkpointId は `pull:<peerId>`。revision は peer の page.Revision。cursor 本文の専用欄がないので、同じ Commit の永久 Receipt `syncrunner:cursor:pull:<peerId>` に `{Cursor, Revision}` を保持する。push も `push:<peerId>` の同じ方式。checkpoint だけを cursor 本体とみなさない。復元時は repository 全体を一緒に扱う。

ページに未解決 deferred がある間はそのページ以降の保存 cursor を進めない。次の run で再読込みしても P3-18 の origin／sequence の Receipt が二重適用を防ぐ。解決済みページは cursor から再開し、再 import しない。

catalogueOnly=false の媒体処理:

- pull は import 済みの file track にローカル FileLocator がなければ、host を target、pin=false にして DownloadTracks の子 Job を起動し、終端まで待つ。rejected な track をダウンロードしない。
- push は相手が deferred とした track の不足 asset を原本で送る。CreateUpload の offset から最大1 MiBずつ WriteUpload、最後に CommitUpload。Upload の戻り値は Upload、CommitUpload は契約どおり **Asset** である。
- upload ID、受理済み offset、完了を既存永久 Receipt に保存する。各 chunk の RequestID は peer／upload／offset／length に結合し、ローカル保存前に切断されても同じ chunk を冪等に再送できる。原本と受領 asset の ID／sha256／サイズを照合する。
- deferred は依存 track／asset の補完後、新しい RequestID で一度再送する。まだ deferred なら次回へ残す。非空 playlist は entries が転送できないので完了扱いにしない。

## pause・拒否・取消し・owner proposal

pauseReason は現契約では enum のない文字列であり、peerUnreachable、insufficientStorage、cancelled を使う。前二者は部分成功、resumable=true。deferred だけの場合も部分成功・resumable=true で、pauseReason は省略する。永久拒否だけの場合は部分成功で、再開可能とはしない。transfersRef はその Job の items を指す。

拒否の changeId／originSequence／ApiError、applied／duplicate／deferred の件数、停止理由を JobDefinition.input.archive に保存する。親 JobItem の itemId は `peerId:direction`、拒否時の先頭エラーは JobItem.error にも残す。TransferArchive(ctx, principal, jobId) で全拒否記録を読める。JobItemResult に Sync 用の型がないので、無関係な assetId や trackId を捏造して result に入れる代用はしていない。

ProposeSyncMutation は owner 側のみ。ownerDeviceId は HostDeviceID、caller はペア済み DevicePrincipal、authorisation.allowedOriginIds に caller 自身が必要。非 owner 指定や observation は Job 受理前に invalid_request、未認可 origin は permission_denied。track／album／playlist の full payload を同型 entity に適用する。entity の不存在、別 owner、owner revision の不一致は Job failed＋revision_conflict を保存する。公開 status に conflicted はないので、この組合せで表す。

track の source／availability／statistics／loudness／availableActions と、別 collection の file locator／asset／統計は保存前の値を保持する。playlist の entryCount／entriesPageRef も既存 entry の実体と矛盾しないよう保持する。新しい entity revision は適用 Commit の repository revision。entity、ChangeLog、JobItemPage、JobDefinition、終端 JobRecord、Receipt を一回の Commit に入れる。Cancel が先に確定すると、その revision と running 状態の再検査で適用しない。

P3-16 の cancelJob 接続には以下が必要:

- 通常は既存 jobs.Cancel／CancelAtRevision を呼ぶ。取消された run は runner の終了処理で RecordCancelledRun を呼び、cancelled／resumable=true の結果を付ける。公開取消し応答に直ちに result を含める場合、P3-16 が同メソッドを呼んでもよい。
- 原子的に適用済みの proposal は既に succeeded であるため、現 jobs.Cancel は precondition_failed を返す。その場合、対象と expectedRevision を確認し、CancelAppliedProposal(ctx, caller, jobId) を呼ぶ。これは succeeded を維持して cancelOutcome=tooLate を記録する。Job 基盤を範囲外から編集せず、この補助メソッドで接続する。

## 契約差異と他 unit への依頼

| 担当 | 必要な追補・確認 |
|---|---|
| P3-C／P3-18 | **snapshot からの直接復旧**。SyncEntity は originSequence、changeId、payloadHash／元 provenance を持たない。これらを捏造して ImportSyncChanges へ送ると dedup と ack を壊す。現実装は固定ページ走査後に真正な delta を再生するため、保持中 log が必要。全履歴が圧縮済みなら resync_required で停止する。元 SyncChange を取得できる snapshot または専用の原子的 snapshot import 契約を追加すること |
| P3-C | SyncCheckpointRecord に cursor と direction を追加する。現在は固定 checkpointId＋永久 Receipt で補っている。upload の進捗も将来は型付き保存欄へ移す |
| P3-C | SyncTransferItemResult を JobItemResult に追加し、件数、未解決項目、拒否履歴、停止理由を公開する。proposal 用 result も追加する。現在の proposal 結果は最も近い SyncRunResult＋items で返す |
| P3-C／P3-13／P3-18 | **asset 未着の新規 track の pull**。P3-18 は参照 asset 不在の track 自体を deferred にする一方、現在の P3-13 DownloadTracks は既存 Track と ReplicaProvenance を要求する。狭い Downloader ポートだけでは未 import の track を download できない。catalogue と媒体 readiness を分離するか、検証済み未適用 replica を入力できる download 契約が必要。現実装は偽の Track／provenance を先に書かず、deferred を残す。catalogueOnly でも asset 参照のある新規 track は同じ制約がある |
| P3-C／P3-18 | 非空 playlist の固定 entry 転送、relay origin の送信 ack、private ChangeLog による sequence 欠番の表現は P3-18 の既報どおり。host 所有 entity の通常 import は拒否し、編集要求は明示的な owner proposal 操作を使う。SyncChange から expectedOwnerRevision を推測して提案へ変換しない |
| P3-16 | 上記5操作の委譲、RunAuto の定期・発見時起動、Notifier／Cancel を持つ Jobs ラッパー、late cancel の補助フック、private record を公開イベントへ流さない射影、JobDefinition ChangeLog を接続する |
| P3-11 | 安定したホスト ID、共通 SecretStore と spool／blob root の配置、実 FreeSpace probe を構成へ提供する。file grant の追加は不要 |
| Phase 4 | encoding は policy に記録するだけで、push 前の transcoding は実装しない。playlist entry 転送、upload 期限切れ時の再作成、peer 側で削除された完了 asset の再送方針も継続課題 |

README §1.1 の簡素化を優先し、旧 C05 の署名は実装しない。units.md の「保存 collection 未追加」は P3-C によって既に解消済みだった。旧 auto sync の独自 event は再導入せず、Job の共通進捗・完了通知へまとめる。

## 検証とオーケストレーター側の確認

21個のトップレベルテストとその subtest が、実 repository、固定時計、別 repository の実 syncprotocol.Service、実 uploadservice、fake Downloader、httptest の TLS サーバーで通った。最終の race テストは133.338秒で成功し、vet／build も exit 0。返却 DTO と主要な保存 DTO を OpenAPI schema で検証する。TDD のコマンド、実出力、変更ファイル、コミット案は [REPORT.md](REPORT.md)。

P3-16 合成後は全体 build/test、実 LAN の bearer／pin／失効、イベント配送、実 P3-13 の子 Job、実 FreeSpace とディスク不足、再起動 Recover、実媒体の offset 再開を確認する。Swift／Xcode／Simulator は本 unit の検証対象外。既知の server の赤テストと他 worker の編集中 package は実行していない。git commit、go.mod／go.sum の変更、指定範囲外の編集は行っていない。
